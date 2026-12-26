package downloader

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// ErrUnsupportedTSCodec indicates the MPEG-TS stream does not contain H.264/AVC video
// or AAC-ADTS audio supported by the built-in pure-Go MP4 remuxer.
var ErrUnsupportedTSCodec = errors.New("ts stream uses unsupported codec for built-in mp4 remuxer")

const (
	tsPacketSize      = 188
	tsSyncByte        = 0x47
	tsStreamTypeH264  = 0x1B
	tsStreamTypeAAC   = 0x0F
	tsTimescale       = 90000
	tsPTSWrapMod      = int64(1) << 33
	tsPTSHalfWrap     = int64(1) << 32
	tsMaxDiscontTicks = 10 * tsTimescale // 10 seconds discontinuity guard
)

type mp4Sample struct {
	offset int64 // byte offset inside mdat payload
	size   uint32
	dts    int64 // in track timescale (90000 for video, sampleRate for audio)
	pts    int64 // in track timescale
	isSync bool
}

type tsTrackUnwrapper struct {
	initialized bool
	lastRaw     int64
	lastOut     int64
	offset      int64
}

func (u *tsTrackUnwrapper) unwrap(raw int64) int64 {
	raw &= (tsPTSWrapMod - 1)
	if !u.initialized {
		u.initialized = true
		u.lastRaw = raw
		u.lastOut = raw
		u.offset = 0
		return raw
	}
	diff := raw - u.lastRaw
	if diff < -tsPTSHalfWrap {
		u.offset += tsPTSWrapMod
	} else if diff > tsPTSHalfWrap {
		u.offset -= tsPTSWrapMod
	}
	u.lastRaw = raw
	out := raw + u.offset
	u.lastOut = out
	return out
}

// tsToMP4Remuxer demuxes MPEG-TS (H.264/AVC + AAC-ADTS) packets into a disk-backed mdat
// file and finalizes a standards-compliant faststart ISO BMFF MP4 (ftyp + moov + mdat).
type tsToMP4Remuxer struct {
	mdatFile *os.File
	mdatBuf  *bufio.Writer
	mdatPos  int64

	pmtPID   uint16
	videoPID uint16
	audioPID uint16

	videoPES bytes.Buffer
	audioPES bytes.Buffer

	videoUnwrap tsTrackUnwrapper
	audioUnwrap tsTrackUnwrapper

	sps          []byte
	pps          []byte
	videoW       int
	videoH       int
	videoSamples []mp4Sample

	audioASC        []byte
	audioSampleRate int
	audioChannels   int
	audioSamples    []mp4Sample
	audioNextTS     int64
	audioStart90k   int64
	hasAudioStart   bool
}

func newTSToMP4Remuxer(tempMdatPath string) (*tsToMP4Remuxer, error) {
	f, err := os.Create(tempMdatPath)
	if err != nil {
		return nil, err
	}
	return &tsToMP4Remuxer{
		mdatFile: f,
		mdatBuf:  bufio.NewWriterSize(f, 256*1024),
	}, nil
}

func (r *tsToMP4Remuxer) Close() {
	if r.mdatFile != nil {
		name := r.mdatFile.Name()
		_ = r.mdatFile.Close()
		r.mdatFile = nil
		_ = os.Remove(name)
	}
}

// FeedTS parses a slice of MPEG-TS bytes (typically one downloaded .ts segment).
func (r *tsToMP4Remuxer) FeedTS(data []byte) error {
	i := 0
	n := len(data)
	for i+tsPacketSize <= n {
		if data[i] != tsSyncByte {
			// Resync to the next 0x47 aligned to a 188-byte packet boundary.
			found := false
			for j := i + 1; j+tsPacketSize <= n; j++ {
				if data[j] == tsSyncByte && (j+tsPacketSize >= n || data[j+tsPacketSize] == tsSyncByte) {
					i = j
					found = true
					break
				}
			}
			if !found {
				break
			}
		}
		if err := r.feedPacket(data[i : i+tsPacketSize]); err != nil {
			return err
		}
		i += tsPacketSize
	}
	return nil
}

// FlushFinalPES flushes any buffered video/audio PES packets at end-of-stream.
func (r *tsToMP4Remuxer) FlushFinalPES() error {
	if r.videoPES.Len() > 0 {
		if err := r.processVideoPES(r.videoPES.Bytes()); err != nil {
			return err
		}
		r.videoPES.Reset()
	}
	if r.audioPES.Len() > 0 {
		if err := r.processAudioPES(r.audioPES.Bytes()); err != nil {
			return err
		}
		r.audioPES.Reset()
	}
	return nil
}

// FeedAudioTS feeds a separate audio-only MPEG-TS or raw ADTS segment (for split HLS audio renditions).
func (r *tsToMP4Remuxer) FeedAudioTS(data []byte) error {
	if len(data) >= tsPacketSize && data[0] == tsSyncByte {
		// Parse audio PID from this separate TS stream using a lightweight sub-parser.
		var pmtPID, audPID uint16
		var pes bytes.Buffer
		i := 0
		n := len(data)
		for i+tsPacketSize <= n {
			if data[i] != tsSyncByte {
				i++
				continue
			}
			pkt := data[i : i+tsPacketSize]
			i += tsPacketSize
			pusi := (pkt[1] & 0x40) != 0
			pid := (uint16(pkt[1]&0x1F) << 8) | uint16(pkt[2])
			afc := (pkt[3] >> 4) & 0x03
			if afc == 0 || afc == 2 {
				continue
			}
			off := 4
			if afc == 3 {
				afLen := int(pkt[4])
				off = 5 + afLen
			}
			if off >= tsPacketSize {
				continue
			}
			payload := pkt[off:]
			if pid == 0 {
				if p := parsePAT(payload, pusi); p != 0 {
					pmtPID = p
				}
				continue
			}
			if pmtPID != 0 && pid == pmtPID {
				_, aPID := parsePMT(payload, pusi)
				if aPID != 0 {
					audPID = aPID
				}
				continue
			}
			if audPID != 0 && pid == audPID {
				if pusi && pes.Len() > 0 {
					if err := r.processAudioPES(pes.Bytes()); err != nil {
						return err
					}
					pes.Reset()
				}
				pes.Write(payload)
			}
		}
		if pes.Len() > 0 {
			return r.processAudioPES(pes.Bytes())
		}
		return nil
	}
	// Raw ADTS AAC stream (some HLS audio-only playlists serve .aac directly).
	if len(data) >= 7 && data[0] == 0xFF && (data[1]&0xF0) == 0xF0 {
		return r.ingestADTS(data, -1)
	}
	return nil
}

func (r *tsToMP4Remuxer) feedPacket(pkt []byte) error {
	if (pkt[1] & 0x80) != 0 {
		// Transport Error Indicator set; skip corrupt packet.
		return nil
	}
	pusi := (pkt[1] & 0x40) != 0
	pid := (uint16(pkt[1]&0x1F) << 8) | uint16(pkt[2])
	afc := (pkt[3] >> 4) & 0x03
	if afc == 0 || afc == 2 {
		return nil // no payload
	}
	off := 4
	if afc == 3 {
		afLen := int(pkt[4])
		off = 5 + afLen
	}
	if off >= tsPacketSize {
		return nil
	}
	payload := pkt[off:]

	if pid == 0x0000 {
		if p := parsePAT(payload, pusi); p != 0 {
			r.pmtPID = p
		}
		return nil
	}
	if r.pmtPID != 0 && pid == r.pmtPID {
		vPID, aPID := parsePMT(payload, pusi)
		if vPID != 0 {
			r.videoPID = vPID
		}
		if aPID != 0 {
			r.audioPID = aPID
		}
		return nil
	}

	if r.videoPID != 0 && pid == r.videoPID {
		if pusi && r.videoPES.Len() > 0 {
			if err := r.processVideoPES(r.videoPES.Bytes()); err != nil {
				return err
			}
			r.videoPES.Reset()
		}
		if pusi || r.videoPES.Len() > 0 {
			r.videoPES.Write(payload)
		}
		return nil
	}

	if r.audioPID != 0 && pid == r.audioPID {
		if pusi && r.audioPES.Len() > 0 {
			if err := r.processAudioPES(r.audioPES.Bytes()); err != nil {
				return err
			}
			r.audioPES.Reset()
		}
		if pusi || r.audioPES.Len() > 0 {
			r.audioPES.Write(payload)
		}
		return nil
	}

	return nil
}

func parsePAT(payload []byte, pusi bool) uint16 {
	if !pusi || len(payload) < 1 {
		return 0
	}
	ptr := int(payload[0])
	sec := payload[1:]
	if ptr >= len(sec) {
		return 0
	}
	sec = sec[ptr:]
	if len(sec) < 12 || sec[0] != 0x00 {
		return 0
	}
	secLen := int(sec[1]&0x0F)<<8 | int(sec[2])
	end := 3 + secLen - 4 // exclude 4-byte CRC32
	if end > len(sec) {
		end = len(sec)
	}
	for pos := 8; pos+4 <= end; pos += 4 {
		progNum := binary.BigEndian.Uint16(sec[pos : pos+2])
		pid := binary.BigEndian.Uint16(sec[pos+2:pos+4]) & 0x1FFF
		if progNum != 0 && pid != 0 {
			return pid
		}
	}
	return 0
}

func parsePMT(payload []byte, pusi bool) (videoPID, audioPID uint16) {
	if !pusi || len(payload) < 1 {
		return 0, 0
	}
	ptr := int(payload[0])
	sec := payload[1:]
	if ptr >= len(sec) {
		return 0, 0
	}
	sec = sec[ptr:]
	if len(sec) < 12 || sec[0] != 0x02 {
		return 0, 0
	}
	secLen := int(sec[1]&0x0F)<<8 | int(sec[2])
	end := 3 + secLen - 4
	if end > len(sec) {
		end = len(sec)
	}
	progInfoLen := int(sec[10]&0x0F)<<8 | int(sec[11])
	pos := 12 + progInfoLen
	for pos+5 <= end {
		streamType := sec[pos]
		elemPID := binary.BigEndian.Uint16(sec[pos+1:pos+3]) & 0x1FFF
		esInfoLen := int(sec[pos+3]&0x0F)<<8 | int(sec[pos+4])
		switch streamType {
		case tsStreamTypeH264:
			if videoPID == 0 {
				videoPID = elemPID
			}
		case tsStreamTypeAAC:
			if audioPID == 0 {
				audioPID = elemPID
			}
		}
		pos += 5 + esInfoLen
	}
	return videoPID, audioPID
}

func parsePESHeader(pes []byte) (payload []byte, pts, dts int64, hasPTS, hasDTS bool) {
	if len(pes) < 9 || pes[0] != 0x00 || pes[1] != 0x00 || pes[2] != 0x01 {
		return nil, 0, 0, false, false
	}
	ptsDtsFlags := (pes[7] >> 6) & 0x03
	hdrDataLen := int(pes[8])
	payloadOff := 9 + hdrDataLen
	if payloadOff > len(pes) {
		return nil, 0, 0, false, false
	}
	if (ptsDtsFlags == 2 || ptsDtsFlags == 3) && len(pes) >= 14 {
		pts = decodeTS33(pes[9:14])
		hasPTS = true
		dts = pts
	}
	if ptsDtsFlags == 3 && len(pes) >= 19 {
		dts = decodeTS33(pes[14:19])
		hasDTS = true
	}
	return pes[payloadOff:], pts, dts, hasPTS, hasDTS
}

func decodeTS33(b []byte) int64 {
	return (int64(b[0]&0x0E) << 29) |
		(int64(b[1]) << 22) |
		(int64(b[2]&0xFE) << 14) |
		(int64(b[3]) << 7) |
		(int64(b[4]) >> 1)
}

func (r *tsToMP4Remuxer) processVideoPES(pes []byte) error {
	payload, rawPTS, rawDTS, hasPTS, hasDTS := parsePESHeader(pes)
	if len(payload) == 0 {
		return nil
	}

	var dts, pts int64
	if hasDTS {
		dts = r.videoUnwrap.unwrap(rawDTS)
		// Compute PTS relative to DTS to stay safe across 33-bit wrap boundaries.
		diff := (rawPTS - rawDTS) & (tsPTSWrapMod - 1)
		if diff >= tsPTSHalfWrap {
			diff -= tsPTSWrapMod
		}
		pts = dts + diff
	} else if hasPTS {
		pts = r.videoUnwrap.unwrap(rawPTS)
		dts = pts
	} else if len(r.videoSamples) > 0 {
		last := r.videoSamples[len(r.videoSamples)-1]
		dts = last.dts + 3000
		pts = dts
	}

	nals := splitAnnexBNALs(payload)
	if len(nals) == 0 {
		return nil
	}

	var (
		sampleStart = r.mdatPos
		sampleSize  uint32
		isSync      bool
		hasVCL      bool
	)
	var lenHdr [4]byte

	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		nalType := nal[0] & 0x1F
		switch nalType {
		case 7: // SPS
			if len(r.sps) == 0 {
				r.sps = append([]byte(nil), nal...)
				if w, h, ok := parseH264SPSDimensions(nal); ok {
					r.videoW, r.videoH = w, h
				}
			}
			continue
		case 8: // PPS
			if len(r.pps) == 0 {
				r.pps = append([]byte(nil), nal...)
			}
			continue
		case 9, 12: // Access Unit Delimiter / Filler
			continue
		case 5: // IDR slice
			isSync = true
			hasVCL = true
		case 1, 2, 3, 4: // Non-IDR coded slice
			hasVCL = true
		}
		binary.BigEndian.PutUint32(lenHdr[:], uint32(len(nal)))
		if _, err := r.mdatBuf.Write(lenHdr[:]); err != nil {
			return err
		}
		if _, err := r.mdatBuf.Write(nal); err != nil {
			return err
		}
		written := uint32(4 + len(nal))
		sampleSize += written
		r.mdatPos += int64(written)
	}

	if !hasVCL || sampleSize == 0 {
		return nil
	}

	r.videoSamples = append(r.videoSamples, mp4Sample{
		offset: sampleStart,
		size:   sampleSize,
		dts:    dts,
		pts:    pts,
		isSync: isSync,
	})
	return nil
}

func splitAnnexBNALs(data []byte) [][]byte {
	var nals [][]byte
	n := len(data)
	i := 0
	for i < n {
		// Find start code 0x000001 or 0x00000001.
		start := -1
		for i+2 < n {
			if data[i] == 0x00 && data[i+1] == 0x00 {
				if data[i+2] == 0x01 {
					start = i + 3
					i += 3
					break
				}
				if i+3 < n && data[i+2] == 0x00 && data[i+3] == 0x01 {
					start = i + 4
					i += 4
					break
				}
			}
			i++
		}
		if start < 0 || start >= n {
			break
		}
		// Find next start code.
		end := n
		for j := start; j+2 < n; j++ {
			if data[j] == 0x00 && data[j+1] == 0x00 && (data[j+2] == 0x01 || (j+3 < n && data[j+2] == 0x00 && data[j+3] == 0x01)) {
				end = j
				break
			}
		}
		// Trim trailing zero padding bytes before next start code.
		nalEnd := end
		for nalEnd > start && data[nalEnd-1] == 0x00 {
			nalEnd--
		}
		if nalEnd > start {
			nals = append(nals, data[start:nalEnd])
		}
		i = end
	}
	return nals
}

var aacSampleRates = [...]int{
	96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350,
}

func (r *tsToMP4Remuxer) processAudioPES(pes []byte) error {
	payload, rawPTS, _, hasPTS, _ := parsePESHeader(pes)
	if len(payload) == 0 {
		return nil
	}
	pts90k := int64(-1)
	if hasPTS {
		pts90k = r.audioUnwrap.unwrap(rawPTS)
	}
	return r.ingestADTS(payload, pts90k)
}

func (r *tsToMP4Remuxer) ingestADTS(payload []byte, pts90k int64) error {
	pos := 0
	n := len(payload)
	for pos+7 <= n {
		// Locate 12-bit ADTS syncword 0xFFF.
		if payload[pos] != 0xFF || (payload[pos+1]&0xF0) != 0xF0 {
			pos++
			continue
		}
		protectionAbsent := payload[pos+1] & 0x01
		hdrLen := 7
		if protectionAbsent == 0 {
			hdrLen = 9
		}
		if pos+hdrLen > n {
			break
		}
		profile := int((payload[pos+2]>>6)&0x03) + 1 // 2 = AAC-LC
		sfIdx := int((payload[pos+2] >> 2) & 0x0F)
		chanCfg := int(((payload[pos+2] & 0x01) << 2) | ((payload[pos+3] >> 6) & 0x03))
		frameLen := (int(payload[pos+3]&0x03) << 11) | (int(payload[pos+4]) << 3) | int(payload[pos+5]>>5)

		if sfIdx >= len(aacSampleRates) || frameLen < hdrLen || pos+frameLen > n {
			pos++
			continue
		}
		sr := aacSampleRates[sfIdx]
		if len(r.audioASC) == 0 {
			r.audioSampleRate = sr
			if chanCfg == 0 {
				r.audioChannels = 2
			} else {
				r.audioChannels = chanCfg
			}
			r.audioASC = []byte{
				byte((profile << 3) | (sfIdx >> 1)),
				byte(((sfIdx & 1) << 7) | (chanCfg << 3)),
			}
		}
		if !r.hasAudioStart && pts90k >= 0 {
			r.hasAudioStart = true
			r.audioStart90k = pts90k
		}

		rawAAC := payload[pos+hdrLen : pos+frameLen]
		if len(rawAAC) > 0 {
			sampleStart := r.mdatPos
			if _, err := r.mdatBuf.Write(rawAAC); err != nil {
				return err
			}
			r.mdatPos += int64(len(rawAAC))
			r.audioSamples = append(r.audioSamples, mp4Sample{
				offset: sampleStart,
				size:   uint32(len(rawAAC)),
				dts:    r.audioNextTS,
				pts:    r.audioNextTS,
				isSync: true,
			})
			r.audioNextTS += 1024
		}
		pos += frameLen
	}
	return nil
}

// Finalize writes the faststart MP4 file (ftyp + moov + mdat) to outPath.
// It checks ctx cancellation periodically while copying the mdat payload so large
// multi-GB remuxes abort promptly if the user cancels the job.
func (r *tsToMP4Remuxer) Finalize(ctx context.Context, outPath string) (int64, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err := r.FlushFinalPES(); err != nil {
		return 0, err
	}
	if err := r.mdatBuf.Flush(); err != nil {
		return 0, err
	}

	hasVideo := len(r.videoSamples) > 0 && len(r.sps) > 0 && len(r.pps) > 0
	hasAudio := len(r.audioSamples) > 0 && len(r.audioASC) > 0 && r.audioSampleRate > 0
	if !hasVideo && !hasAudio {
		return 0, ErrUnsupportedTSCodec
	}
	if r.videoW <= 0 || r.videoH <= 0 {
		r.videoW, r.videoH = 1280, 720
	}

	// Normalize video timestamps and smooth out any segment discontinuities.
	var (
		vidDurations []uint32
		vidCTOs      []int32
		vidHasCTTS   bool
		vidCTTSNeg   bool
		vidDur90k    uint64
		vidDelay90k  int64
		audDelay90k  int64
	)

	if hasVideo {
		vidDurations, vidCTOs, vidHasCTTS, vidCTTSNeg, vidDur90k = normalizeVideoTimings(r.videoSamples)
	}
	var audDurSamples uint64
	var audDur90k uint64
	if hasAudio {
		audDurSamples = uint64(len(r.audioSamples)) * 1024
		audDur90k = (audDurSamples * tsTimescale) / uint64(r.audioSampleRate)
	}

	// Preserve relative A/V start offset (if both tracks have PTS/DTS and differ by < 5 seconds).
	if hasVideo && hasAudio && r.hasAudioStart {
		v0 := r.videoSamples[0].pts
		a0 := r.audioStart90k
		delta := v0 - a0
		if delta > 0 && delta < 5*tsTimescale {
			vidDelay90k = delta
		} else if delta < 0 && -delta < 5*tsTimescale {
			audDelay90k = -delta
		}
	}

	movieDur90k := vidDur90k + uint64(vidDelay90k)
	if aTotal := audDur90k + uint64(audDelay90k); aTotal > movieDur90k {
		movieDur90k = aTotal
	}
	if movieDur90k == 0 {
		movieDur90k = tsTimescale
	}

	ftyp := buildFtypBox()

	// Determine whether 64-bit mdat header and co64 chunk offsets are needed.
	// Use a two-pass moov build: pass 1 computes exact moov size, pass 2 patches real mdat payload base offset.
	mdatHdrLen := int64(8)
	if r.mdatPos+8 > 0xFFFFFFFF {
		mdatHdrLen = 16
	}
	useCO64 := (int64(len(ftyp)) + 16*1024*1024 + mdatHdrLen + r.mdatPos) > 0xFFFFFFFF

	buildMoov := func(mdatDataOffset int64) []byte {
		var tracks [][]byte
		nextTrackID := uint32(1)
		if hasVideo {
			tracks = append(tracks, r.buildVideoTrak(
				nextTrackID, movieDur90k, vidDur90k, vidDelay90k,
				vidDurations, vidCTOs, vidHasCTTS, vidCTTSNeg,
				mdatDataOffset, useCO64,
			))
			nextTrackID++
		}
		if hasAudio {
			tracks = append(tracks, r.buildAudioTrak(
				nextTrackID, movieDur90k, audDurSamples, audDelay90k,
				mdatDataOffset, useCO64,
			))
			nextTrackID++
		}
		var moovBody bytes.Buffer
		moovBody.Write(buildMvhdBox(tsTimescale, movieDur90k, nextTrackID))
		for _, tr := range tracks {
			moovBody.Write(tr)
		}
		return wrapBox("moov", moovBody.Bytes())
	}

	moovPass1 := buildMoov(0)
	mdatPayloadOffset := int64(len(ftyp)) + int64(len(moovPass1)) + mdatHdrLen
	moovFinal := buildMoov(mdatPayloadOffset)
	if len(moovFinal) != len(moovPass1) {
		mdatPayloadOffset = int64(len(ftyp)) + int64(len(moovFinal)) + mdatHdrLen
		moovFinal = buildMoov(mdatPayloadOffset)
	}

	// Write final faststart MP4 atomically via .part file.
	partPath := outPath + ".part"
	outFile, err := os.Create(partPath)
	if err != nil {
		return 0, fmt.Errorf("创建 MP4 输出文件失败: %w", err)
	}
	cleaned := false
	defer func() {
		if !cleaned {
			_ = outFile.Close()
			_ = os.Remove(partPath)
		}
	}()

	bw := bufio.NewWriterSize(outFile, 256*1024)
	if _, err := bw.Write(ftyp); err != nil {
		return 0, err
	}
	if _, err := bw.Write(moovFinal); err != nil {
		return 0, err
	}
	if mdatHdrLen == 16 {
		var hdr [16]byte
		binary.BigEndian.PutUint32(hdr[0:4], 1)
		copy(hdr[4:8], "mdat")
		binary.BigEndian.PutUint64(hdr[8:16], uint64(16+r.mdatPos))
		if _, err := bw.Write(hdr[:]); err != nil {
			return 0, err
		}
	} else {
		var hdr [8]byte
		binary.BigEndian.PutUint32(hdr[0:4], uint32(8+r.mdatPos))
		copy(hdr[4:8], "mdat")
		if _, err := bw.Write(hdr[:]); err != nil {
			return 0, err
		}
	}

	if _, err := r.mdatFile.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if err := copyWithContext(ctx, bw, r.mdatFile); err != nil {
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		return 0, err
	}
	if err := outFile.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(partPath, outPath); err != nil {
		return 0, fmt.Errorf("重命名 MP4 文件失败: %w", err)
	}
	cleaned = true
	return int64(len(ftyp)) + int64(len(moovFinal)) + mdatHdrLen + r.mdatPos, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) error {
	buf := make([]byte, 256*1024)
	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
	}
}

func normalizeVideoTimings(samples []mp4Sample) (durs []uint32, ctos []int32, hasCTTS, hasNegCTO bool, totalDur uint64) {
	n := len(samples)
	if n == 0 {
		return nil, nil, false, false, 0
	}

	// Estimate nominal frame duration from median positive DTS delta.
	var positiveDeltas []int64
	for i := 0; i+1 < n; i++ {
		d := samples[i+1].dts - samples[i].dts
		if d > 0 && d < tsMaxDiscontTicks {
			positiveDeltas = append(positiveDeltas, d)
		}
	}
	nominal := int64(3000) // 30 fps fallback at 90kHz
	if len(positiveDeltas) > 0 {
		sort.Slice(positiveDeltas, func(i, j int) bool { return positiveDeltas[i] < positiveDeltas[j] })
		nominal = positiveDeltas[len(positiveDeltas)/2]
		if nominal < 500 {
			nominal = 3000
		}
	}

	durs = make([]uint32, n)
	ctos = make([]int32, n)
	for i := 0; i < n; i++ {
		var d int64
		if i+1 < n {
			d = samples[i+1].dts - samples[i].dts
		} else {
			d = nominal
		}
		if d <= 0 || d >= tsMaxDiscontTicks {
			d = nominal
		}
		durs[i] = uint32(d)
		totalDur += uint64(d)

		cto := samples[i].pts - samples[i].dts
		if cto < -5*tsTimescale || cto > 5*tsTimescale {
			cto = 0
		}
		ctos[i] = int32(cto)
		if cto != 0 {
			hasCTTS = true
			if cto < 0 {
				hasNegCTO = true
			}
		}
	}
	return durs, ctos, hasCTTS, hasNegCTO, totalDur
}

func (r *tsToMP4Remuxer) buildVideoTrak(
	trackID uint32,
	movieDur90k, trackDur90k uint64,
	delay90k int64,
	durs []uint32,
	ctos []int32,
	hasCTTS, hasNegCTO bool,
	mdatDataOffset int64,
	useCO64 bool,
) []byte {
	var trakBody bytes.Buffer
	trakBody.Write(buildTkhdBox(trackID, trackDur90k+uint64(delay90k), r.videoW, r.videoH, false))
	if delay90k > 0 {
		trakBody.Write(buildEdtsBox(delay90k, trackDur90k))
	}

	var stblBody bytes.Buffer
	stblBody.Write(buildStsdVideoBox(r.videoW, r.videoH, r.sps, r.pps))
	stblBody.Write(buildSttsBox(durs))
	if hasCTTS {
		stblBody.Write(buildCttsBox(ctos, hasNegCTO))
	}
	stblBody.Write(buildStssBox(r.videoSamples))
	stscBox, chunkOffsetsBox := buildChunkBoxes(r.videoSamples, mdatDataOffset, useCO64)
	stblBody.Write(stscBox)
	stblBody.Write(buildStszBox(r.videoSamples))
	stblBody.Write(chunkOffsetsBox)

	var minfBody bytes.Buffer
	minfBody.Write(buildVmhdBox())
	minfBody.Write(buildDinfBox())
	minfBody.Write(wrapBox("stbl", stblBody.Bytes()))

	var mdiaBody bytes.Buffer
	mdiaBody.Write(buildMdhdBox(tsTimescale, trackDur90k))
	mdiaBody.Write(buildHdlrBox("vide", "VideoHandler"))
	mdiaBody.Write(wrapBox("minf", minfBody.Bytes()))

	trakBody.Write(wrapBox("mdia", mdiaBody.Bytes()))
	_ = movieDur90k
	return wrapBox("trak", trakBody.Bytes())
}

func (r *tsToMP4Remuxer) buildAudioTrak(
	trackID uint32,
	movieDur90k, trackDurSamples uint64,
	delay90k int64,
	mdatDataOffset int64,
	useCO64 bool,
) []byte {
	trackDur90k := (trackDurSamples * tsTimescale) / uint64(r.audioSampleRate)
	var trakBody bytes.Buffer
	trakBody.Write(buildTkhdBox(trackID, trackDur90k+uint64(delay90k), 0, 0, true))
	if delay90k > 0 {
		trakBody.Write(buildEdtsBox(delay90k, trackDur90k))
	}

	durs := make([]uint32, len(r.audioSamples))
	for i := range durs {
		durs[i] = 1024
	}

	var stblBody bytes.Buffer
	stblBody.Write(buildStsdAudioBox(r.audioSampleRate, r.audioChannels, r.audioASC))
	stblBody.Write(buildSttsBox(durs))
	stscBox, chunkOffsetsBox := buildChunkBoxes(r.audioSamples, mdatDataOffset, useCO64)
	stblBody.Write(stscBox)
	stblBody.Write(buildStszBox(r.audioSamples))
	stblBody.Write(chunkOffsetsBox)

	var minfBody bytes.Buffer
	minfBody.Write(buildSmhdBox())
	minfBody.Write(buildDinfBox())
	minfBody.Write(wrapBox("stbl", stblBody.Bytes()))

	var mdiaBody bytes.Buffer
	mdiaBody.Write(buildMdhdBox(uint32(r.audioSampleRate), trackDurSamples))
	mdiaBody.Write(buildHdlrBox("soun", "SoundHandler"))
	mdiaBody.Write(wrapBox("minf", minfBody.Bytes()))

	trakBody.Write(wrapBox("mdia", mdiaBody.Bytes()))
	_ = movieDur90k
	return wrapBox("trak", trakBody.Bytes())
}

// --- ISO BMFF / MP4 Box Builders ---

func wrapBox(boxType string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], boxType)
	copy(out[8:], payload)
	return out
}

func wrapFullBox(boxType string, version byte, flags uint32, payload []byte) []byte {
	out := make([]byte, 12+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], boxType)
	out[8] = version
	out[9] = byte((flags >> 16) & 0xFF)
	out[10] = byte((flags >> 8) & 0xFF)
	out[11] = byte(flags & 0xFF)
	copy(out[12:], payload)
	return out
}

func buildFtypBox() []byte {
	var b bytes.Buffer
	b.WriteString("isom")
	_ = binary.Write(&b, binary.BigEndian, uint32(512))
	b.WriteString("isom")
	b.WriteString("iso2")
	b.WriteString("avc1")
	b.WriteString("mp41")
	return wrapBox("ftyp", b.Bytes())
}

func buildMvhdBox(timescale uint32, duration uint64, nextTrackID uint32) []byte {
	var b bytes.Buffer
	useV1 := duration > 0xFFFFFFFF
	if useV1 {
		_ = binary.Write(&b, binary.BigEndian, uint64(0)) // creation_time
		_ = binary.Write(&b, binary.BigEndian, uint64(0)) // modification_time
		_ = binary.Write(&b, binary.BigEndian, timescale)
		_ = binary.Write(&b, binary.BigEndian, duration)
	} else {
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, timescale)
		_ = binary.Write(&b, binary.BigEndian, uint32(duration))
	}
	_ = binary.Write(&b, binary.BigEndian, uint32(0x00010000)) // rate 1.0
	_ = binary.Write(&b, binary.BigEndian, uint16(0x0100))     // volume 1.0
	b.Write(make([]byte, 10))                                  // reserved
	writeUnityMatrix(&b)
	b.Write(make([]byte, 24)) // pre_defined
	_ = binary.Write(&b, binary.BigEndian, nextTrackID)
	if useV1 {
		return wrapFullBox("mvhd", 1, 0, b.Bytes())
	}
	return wrapFullBox("mvhd", 0, 0, b.Bytes())
}

func buildTkhdBox(trackID uint32, duration uint64, width, height int, isAudio bool) []byte {
	var b bytes.Buffer
	useV1 := duration > 0xFFFFFFFF
	if useV1 {
		_ = binary.Write(&b, binary.BigEndian, uint64(0))
		_ = binary.Write(&b, binary.BigEndian, uint64(0))
		_ = binary.Write(&b, binary.BigEndian, trackID)
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, duration)
	} else {
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, trackID)
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, uint32(duration))
	}
	b.Write(make([]byte, 8))                          // reserved
	_ = binary.Write(&b, binary.BigEndian, uint16(0)) // layer
	if isAudio {
		_ = binary.Write(&b, binary.BigEndian, uint16(1))      // alternate_group
		_ = binary.Write(&b, binary.BigEndian, uint16(0x0100)) // volume 1.0
	} else {
		_ = binary.Write(&b, binary.BigEndian, uint16(0))
		_ = binary.Write(&b, binary.BigEndian, uint16(0))
	}
	_ = binary.Write(&b, binary.BigEndian, uint16(0)) // reserved
	writeUnityMatrix(&b)
	_ = binary.Write(&b, binary.BigEndian, uint32(width)<<16)
	_ = binary.Write(&b, binary.BigEndian, uint32(height)<<16)
	if useV1 {
		return wrapFullBox("tkhd", 1, 0x000003, b.Bytes())
	}
	return wrapFullBox("tkhd", 0, 0x000003, b.Bytes())
}

func buildEdtsBox(delay90k int64, mediaDur90k uint64) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(2)) // 2 entries: empty delay + media playback
	useV1 := delay90k > 0xFFFFFFFF || mediaDur90k > 0xFFFFFFFF
	if useV1 {
		// Entry 1: empty edit of delay90k
		_ = binary.Write(&b, binary.BigEndian, uint64(delay90k))
		_ = binary.Write(&b, binary.BigEndian, int64(-1))
		_ = binary.Write(&b, binary.BigEndian, uint16(1))
		_ = binary.Write(&b, binary.BigEndian, uint16(0))
		// Entry 2: play full track from media_time=0
		_ = binary.Write(&b, binary.BigEndian, mediaDur90k)
		_ = binary.Write(&b, binary.BigEndian, int64(0))
		_ = binary.Write(&b, binary.BigEndian, uint16(1))
		_ = binary.Write(&b, binary.BigEndian, uint16(0))
		return wrapBox("edts", wrapFullBox("elst", 1, 0, b.Bytes()))
	}
	// Entry 1: empty edit of delay90k
	_ = binary.Write(&b, binary.BigEndian, uint32(delay90k))
	_ = binary.Write(&b, binary.BigEndian, int32(-1))
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	// Entry 2: play full track from media_time=0
	_ = binary.Write(&b, binary.BigEndian, uint32(mediaDur90k))
	_ = binary.Write(&b, binary.BigEndian, int32(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	return wrapBox("edts", wrapFullBox("elst", 0, 0, b.Bytes()))
}

func buildMdhdBox(timescale uint32, duration uint64) []byte {
	var b bytes.Buffer
	useV1 := duration > 0xFFFFFFFF
	if useV1 {
		_ = binary.Write(&b, binary.BigEndian, uint64(0))
		_ = binary.Write(&b, binary.BigEndian, uint64(0))
		_ = binary.Write(&b, binary.BigEndian, timescale)
		_ = binary.Write(&b, binary.BigEndian, duration)
	} else {
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, uint32(0))
		_ = binary.Write(&b, binary.BigEndian, timescale)
		_ = binary.Write(&b, binary.BigEndian, uint32(duration))
	}
	_ = binary.Write(&b, binary.BigEndian, uint16(0x55C4)) // language = "und"
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	if useV1 {
		return wrapFullBox("mdhd", 1, 0, b.Bytes())
	}
	return wrapFullBox("mdhd", 0, 0, b.Bytes())
}

func buildHdlrBox(handlerType, name string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(0)) // pre_defined
	b.WriteString(handlerType)
	b.Write(make([]byte, 12)) // reserved
	b.WriteString(name)
	b.WriteByte(0)
	return wrapFullBox("hdlr", 0, 0, b.Bytes())
}

func buildVmhdBox() []byte {
	return wrapFullBox("vmhd", 0, 1, make([]byte, 8))
}

func buildSmhdBox() []byte {
	return wrapFullBox("smhd", 0, 0, make([]byte, 4))
}

func buildDinfBox() []byte {
	urlBox := wrapFullBox("url ", 0, 1, nil)
	var drefBody bytes.Buffer
	_ = binary.Write(&drefBody, binary.BigEndian, uint32(1))
	drefBody.Write(urlBox)
	return wrapBox("dinf", wrapFullBox("dref", 0, 0, drefBody.Bytes()))
}

func buildStsdVideoBox(width, height int, sps, pps []byte) []byte {
	var avcC bytes.Buffer
	avcC.WriteByte(1) // configurationVersion
	if len(sps) >= 4 {
		avcC.WriteByte(sps[1]) // AVCProfileIndication
		avcC.WriteByte(sps[2]) // profile_compatibility
		avcC.WriteByte(sps[3]) // AVCLevelIndication
	} else {
		avcC.Write([]byte{0x64, 0x00, 0x28})
	}
	avcC.WriteByte(0xFF) // lengthSizeMinusOne = 3 (4-byte NAL length)
	avcC.WriteByte(0xE1) // numOfSequenceParameterSets = 1
	_ = binary.Write(&avcC, binary.BigEndian, uint16(len(sps)))
	avcC.Write(sps)
	avcC.WriteByte(1) // numOfPictureParameterSets = 1
	_ = binary.Write(&avcC, binary.BigEndian, uint16(len(pps)))
	avcC.Write(pps)

	var avc1 bytes.Buffer
	avc1.Write(make([]byte, 6))                                 // reserved
	_ = binary.Write(&avc1, binary.BigEndian, uint16(1))        // data_reference_index
	avc1.Write(make([]byte, 16))                                // pre_defined + reserved
	_ = binary.Write(&avc1, binary.BigEndian, uint16(width))    // width
	_ = binary.Write(&avc1, binary.BigEndian, uint16(height))   // height
	_ = binary.Write(&avc1, binary.BigEndian, uint32(0x480000)) // horizresolution 72dpi
	_ = binary.Write(&avc1, binary.BigEndian, uint32(0x480000)) // vertresolution 72dpi
	_ = binary.Write(&avc1, binary.BigEndian, uint32(0))        // reserved
	_ = binary.Write(&avc1, binary.BigEndian, uint16(1))        // frame_count
	avc1.Write(make([]byte, 32))                                // compressorname
	_ = binary.Write(&avc1, binary.BigEndian, uint16(0x0018))   // depth
	_ = binary.Write(&avc1, binary.BigEndian, int16(-1))        // pre_defined
	avc1.Write(wrapBox("avcC", avcC.Bytes()))

	var stsd bytes.Buffer
	_ = binary.Write(&stsd, binary.BigEndian, uint32(1))
	stsd.Write(wrapBox("avc1", avc1.Bytes()))
	return wrapFullBox("stsd", 0, 0, stsd.Bytes())
}

func buildStsdAudioBox(sampleRate, channels int, asc []byte) []byte {
	if channels <= 0 {
		channels = 2
	}
	esdsPayload := buildESDSPayload(asc)
	var mp4a bytes.Buffer
	mp4a.Write(make([]byte, 6))                                 // reserved
	_ = binary.Write(&mp4a, binary.BigEndian, uint16(1))        // data_reference_index
	mp4a.Write(make([]byte, 8))                                 // reserved
	_ = binary.Write(&mp4a, binary.BigEndian, uint16(channels)) // channelcount
	_ = binary.Write(&mp4a, binary.BigEndian, uint16(16))       // samplesize
	_ = binary.Write(&mp4a, binary.BigEndian, uint16(0))        // pre_defined
	_ = binary.Write(&mp4a, binary.BigEndian, uint16(0))        // reserved
	_ = binary.Write(&mp4a, binary.BigEndian, uint32(sampleRate)<<16)
	mp4a.Write(wrapFullBox("esds", 0, 0, esdsPayload))

	var stsd bytes.Buffer
	_ = binary.Write(&stsd, binary.BigEndian, uint32(1))
	stsd.Write(wrapBox("mp4a", mp4a.Bytes()))
	return wrapFullBox("stsd", 0, 0, stsd.Bytes())
}

func buildESDSPayload(asc []byte) []byte {
	// DecoderSpecificInfo (tag 0x05)
	dsi := make([]byte, 0, 2+len(asc))
	dsi = append(dsi, 0x05, byte(len(asc)))
	dsi = append(dsi, asc...)

	// DecoderConfigDescriptor (tag 0x04): objectType=0x40 (AAC), streamType=0x15 (audio)
	dcdBody := make([]byte, 0, 13+len(dsi))
	dcdBody = append(dcdBody, 0x40, 0x15, 0x00, 0x00, 0x00)
	dcdBody = append(dcdBody, 0x00, 0x02, 0x00, 0x00) // maxBitrate 131072
	dcdBody = append(dcdBody, 0x00, 0x02, 0x00, 0x00) // avgBitrate 131072
	dcdBody = append(dcdBody, dsi...)
	dcd := append([]byte{0x04, byte(len(dcdBody))}, dcdBody...)

	// SLConfigDescriptor (tag 0x06)
	slc := []byte{0x06, 0x01, 0x02}

	// ES_Descriptor (tag 0x03)
	esBody := make([]byte, 0, 3+len(dcd)+len(slc))
	esBody = append(esBody, 0x00, 0x02, 0x00) // ES_ID=2, flags=0
	esBody = append(esBody, dcd...)
	esBody = append(esBody, slc...)
	return append([]byte{0x03, byte(len(esBody))}, esBody...)
}

func buildSttsBox(durs []uint32) []byte {
	type run struct {
		count uint32
		delta uint32
	}
	var runs []run
	for _, d := range durs {
		if len(runs) > 0 && runs[len(runs)-1].delta == d {
			runs[len(runs)-1].count++
		} else {
			runs = append(runs, run{count: 1, delta: d})
		}
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(len(runs)))
	for _, r := range runs {
		_ = binary.Write(&b, binary.BigEndian, r.count)
		_ = binary.Write(&b, binary.BigEndian, r.delta)
	}
	return wrapFullBox("stts", 0, 0, b.Bytes())
}

func buildCttsBox(ctos []int32, useSignedVersion1 bool) []byte {
	type run struct {
		count  uint32
		offset int32
	}
	var runs []run
	for _, o := range ctos {
		if len(runs) > 0 && runs[len(runs)-1].offset == o {
			runs[len(runs)-1].count++
		} else {
			runs = append(runs, run{count: 1, offset: o})
		}
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(len(runs)))
	for _, r := range runs {
		_ = binary.Write(&b, binary.BigEndian, r.count)
		_ = binary.Write(&b, binary.BigEndian, r.offset)
	}
	version := byte(0)
	if useSignedVersion1 {
		version = 1
	}
	// Always emit flags = 0x000000 for strict AOSP MPEG4Extractor compatibility.
	return wrapFullBox("ctts", version, 0, b.Bytes())
}

func buildStssBox(samples []mp4Sample) []byte {
	var syncs []uint32
	for i, s := range samples {
		if s.isSync {
			syncs = append(syncs, uint32(i+1))
		}
	}
	if len(syncs) == 0 && len(samples) > 0 {
		syncs = []uint32{1}
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(len(syncs)))
	for _, idx := range syncs {
		_ = binary.Write(&b, binary.BigEndian, idx)
	}
	return wrapFullBox("stss", 0, 0, b.Bytes())
}

func buildStszBox(samples []mp4Sample) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(0)) // variable sample sizes
	_ = binary.Write(&b, binary.BigEndian, uint32(len(samples)))
	for _, s := range samples {
		_ = binary.Write(&b, binary.BigEndian, s.size)
	}
	return wrapFullBox("stsz", 0, 0, b.Bytes())
}

// buildChunkBoxes coalesces contiguous samples of the same track into chunks and builds stsc + stco/co64.
func buildChunkBoxes(samples []mp4Sample, mdatDataOffset int64, useCO64 bool) (stscBox, offsetBox []byte) {
	type chunk struct {
		offset int64
		count  uint32
	}
	var chunks []chunk
	var expectedNext int64 = -1
	for _, s := range samples {
		if len(chunks) > 0 && s.offset == expectedNext {
			chunks[len(chunks)-1].count++
		} else {
			chunks = append(chunks, chunk{offset: s.offset, count: 1})
		}
		expectedNext = s.offset + int64(s.size)
	}

	// Build run-length encoded stsc.
	type stscEntry struct {
		firstChunk uint32
		spc        uint32
	}
	var entries []stscEntry
	for i, ch := range chunks {
		if len(entries) == 0 || entries[len(entries)-1].spc != ch.count {
			entries = append(entries, stscEntry{firstChunk: uint32(i + 1), spc: ch.count})
		}
	}
	var stsc bytes.Buffer
	_ = binary.Write(&stsc, binary.BigEndian, uint32(len(entries)))
	for _, e := range entries {
		_ = binary.Write(&stsc, binary.BigEndian, e.firstChunk)
		_ = binary.Write(&stsc, binary.BigEndian, e.spc)
		_ = binary.Write(&stsc, binary.BigEndian, uint32(1)) // sample_description_index
	}
	stscBox = wrapFullBox("stsc", 0, 0, stsc.Bytes())

	var off bytes.Buffer
	_ = binary.Write(&off, binary.BigEndian, uint32(len(chunks)))
	if useCO64 {
		for _, ch := range chunks {
			_ = binary.Write(&off, binary.BigEndian, uint64(mdatDataOffset+ch.offset))
		}
		offsetBox = wrapFullBox("co64", 0, 0, off.Bytes())
	} else {
		for _, ch := range chunks {
			_ = binary.Write(&off, binary.BigEndian, uint32(mdatDataOffset+ch.offset))
		}
		offsetBox = wrapFullBox("stco", 0, 0, off.Bytes())
	}
	return stscBox, offsetBox
}

func writeUnityMatrix(b *bytes.Buffer) {
	vals := []uint32{
		0x00010000, 0, 0,
		0, 0x00010000, 0,
		0, 0, 0x40000000,
	}
	for _, v := range vals {
		_ = binary.Write(b, binary.BigEndian, v)
	}
}

// --- H.264 SPS Dimension Parser (RBSP + Exponential-Golomb) ---

type bitReader struct {
	data []byte
	pos  int // bit position
}

func (br *bitReader) readBits(n int) (uint32, bool) {
	var val uint32
	for i := 0; i < n; i++ {
		if br.pos >= len(br.data)*8 {
			return 0, false
		}
		bit := (br.data[br.pos>>3] >> uint(7-(br.pos&7))) & 1
		val = (val << 1) | uint32(bit)
		br.pos++
	}
	return val, true
}

func (br *bitReader) readUE() (uint32, bool) {
	zeros := 0
	for {
		b, ok := br.readBits(1)
		if !ok {
			return 0, false
		}
		if b == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, false
		}
	}
	if zeros == 0 {
		return 0, true
	}
	rem, ok := br.readBits(zeros)
	if !ok {
		return 0, false
	}
	return ((1 << uint(zeros)) - 1) + rem, true
}

func (br *bitReader) readSE() (int32, bool) {
	u, ok := br.readUE()
	if !ok {
		return 0, false
	}
	if u%2 == 0 {
		return -int32(u / 2), true
	}
	return int32((u + 1) / 2), true
}

func removeEmulationPrevention(nal []byte) []byte {
	out := make([]byte, 0, len(nal))
	zeros := 0
	for _, b := range nal {
		if zeros == 2 && b == 0x03 {
			zeros = 0
			continue
		}
		out = append(out, b)
		if b == 0x00 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

func parseH264SPSDimensions(spsNAL []byte) (int, int, bool) {
	if len(spsNAL) < 5 {
		return 0, 0, false
	}
	rbsp := removeEmulationPrevention(spsNAL[1:])
	br := &bitReader{data: rbsp}

	profileIDC, ok := br.readBits(8)
	if !ok {
		return 0, 0, false
	}
	if _, ok := br.readBits(16); !ok { // constraint flags + level_idc
		return 0, 0, false
	}
	if _, ok := br.readUE(); !ok { // seq_parameter_set_id
		return 0, 0, false
	}

	chromaFormatIDC := uint32(1)
	separateColourPlane := uint32(0)
	switch profileIDC {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		chromaFormatIDC, ok = br.readUE()
		if !ok {
			return 0, 0, false
		}
		if chromaFormatIDC == 3 {
			separateColourPlane, ok = br.readBits(1)
			if !ok {
				return 0, 0, false
			}
		}
		if _, ok := br.readUE(); !ok { // bit_depth_luma_minus8
			return 0, 0, false
		}
		if _, ok := br.readUE(); !ok { // bit_depth_chroma_minus8
			return 0, 0, false
		}
		if _, ok := br.readBits(1); !ok { // qpprime_y_zero_transform_bypass_flag
			return 0, 0, false
		}
		scalingPresent, ok := br.readBits(1)
		if !ok {
			return 0, 0, false
		}
		if scalingPresent == 1 {
			count := 8
			if chromaFormatIDC == 3 {
				count = 12
			}
			for i := 0; i < count; i++ {
				listPresent, ok := br.readBits(1)
				if !ok {
					return 0, 0, false
				}
				if listPresent == 1 {
					size := 16
					if i >= 6 {
						size = 64
					}
					lastScale, nextScale := int32(8), int32(8)
					for j := 0; j < size; j++ {
						if nextScale != 0 {
							delta, ok := br.readSE()
							if !ok {
								return 0, 0, false
							}
							nextScale = (lastScale + delta + 256) % 256
						}
						if nextScale != 0 {
							lastScale = nextScale
						}
					}
				}
			}
		}
	}

	if _, ok := br.readUE(); !ok { // log2_max_frame_num_minus4
		return 0, 0, false
	}
	pocType, ok := br.readUE()
	if !ok {
		return 0, 0, false
	}
	switch pocType {
	case 0:
		if _, ok := br.readUE(); !ok {
			return 0, 0, false
		}
	case 1:
		if _, ok := br.readBits(1); !ok {
			return 0, 0, false
		}
		if _, ok := br.readSE(); !ok {
			return 0, 0, false
		}
		if _, ok := br.readSE(); !ok {
			return 0, 0, false
		}
		nRef, ok := br.readUE()
		if !ok || nRef > 256 {
			return 0, 0, false
		}
		for i := uint32(0); i < nRef; i++ {
			if _, ok := br.readSE(); !ok {
				return 0, 0, false
			}
		}
	}

	if _, ok := br.readUE(); !ok { // max_num_ref_frames
		return 0, 0, false
	}
	if _, ok := br.readBits(1); !ok { // gaps_in_frame_num_value_allowed_flag
		return 0, 0, false
	}
	picWInMbs, ok := br.readUE()
	if !ok {
		return 0, 0, false
	}
	picHInMapUnits, ok := br.readUE()
	if !ok {
		return 0, 0, false
	}
	frameMbsOnly, ok := br.readBits(1)
	if !ok {
		return 0, 0, false
	}
	if frameMbsOnly == 0 {
		if _, ok := br.readBits(1); !ok { // mb_adaptive_frame_field_flag
			return 0, 0, false
		}
	}
	if _, ok := br.readBits(1); !ok { // direct_8x8_inference_flag
		return 0, 0, false
	}

	cropFlag, ok := br.readBits(1)
	if !ok {
		return 0, 0, false
	}
	var cropL, cropR, cropT, cropB uint32
	if cropFlag == 1 {
		cropL, ok = br.readUE()
		if !ok {
			return 0, 0, false
		}
		cropR, ok = br.readUE()
		if !ok {
			return 0, 0, false
		}
		cropT, ok = br.readUE()
		if !ok {
			return 0, 0, false
		}
		cropB, ok = br.readUE()
		if !ok {
			return 0, 0, false
		}
	}

	width := int(picWInMbs+1) * 16
	height := int(2-frameMbsOnly) * int(picHInMapUnits+1) * 16

	if cropFlag == 1 {
		cropUnitX := 1
		cropUnitY := int(2 - frameMbsOnly)
		if separateColourPlane == 0 {
			switch chromaFormatIDC {
			case 1: // 4:2:0
				cropUnitX = 2
				cropUnitY = 2 * int(2-frameMbsOnly)
			case 2: // 4:2:2
				cropUnitX = 2
			}
		}
		width -= int(cropL+cropR) * cropUnitX
		height -= int(cropT+cropB) * cropUnitY
	}
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		return 0, 0, false
	}
	return width, height, true
}
