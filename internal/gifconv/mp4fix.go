package gifconv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const (
	mp4MaxDepth    = 16
	mp4MaxBoxWalks = 4096
)

// SanitizeMP4ForAndroid repairs non-standard ISO BMFF / MP4 box headers in place so Android's
// Stagefright MPEG4Extractor, MediaMetadataRetriever, and stock Gallery players can demux them.
//
// In particular, X/Twitter's "Twitter-vork muxer" emits animated GIF MP4s with:
//   - ctts (Composition Time to Sample) FullBox flags = 0x000001 instead of 0x000000, which
//     AOSP SampleTable::setCompositionTimeToSampleParams strictly rejects with ERROR_MALFORMED
//     (causing MediaExtractor to report 0 video tracks).
//   - ftyp major_brand = "iso5" (with compatible brands "iso6"/"mp41"), which legacy Android
//     sniffers and several OEM Gallery apps reject unless major_brand is "isom".
//
// All repairs modify fixed-width header fields in place without shifting any byte offsets or
// altering file size, and never load mdat payloads into memory. Non-MP4 files are untouched.
func SanitizeMP4ForAndroid(path string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	size := info.Size()
	if size < 16 {
		return 0, nil
	}

	// Open read-only first to scan headers and collect any needed in-place byte patches.
	rf, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	patches, scanErr := scanMP4Patches(rf, size)
	_ = rf.Close()
	if scanErr != nil {
		return 0, scanErr
	}
	if len(patches) == 0 {
		return 0, nil
	}

	wf, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer wf.Close()

	for _, p := range patches {
		if _, err := wf.WriteAt(p.data, p.offset); err != nil {
			return 0, fmt.Errorf("写入 MP4 修复头失败: %w", err)
		}
	}
	return len(patches), nil
}

// SanitizeMP4Bytes applies the same in-place Android MP4 header repairs to an in-memory buffer.
func SanitizeMP4Bytes(data []byte) int {
	if len(data) < 16 {
		return 0
	}
	patches, err := scanMP4Patches(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(patches) == 0 {
		return 0
	}
	for _, p := range patches {
		copy(data[p.offset:p.offset+int64(len(p.data))], p.data)
	}
	return len(patches)
}

type bytePatch struct {
	offset int64
	data   []byte
}

func scanMP4Patches(r io.ReaderAt, fileSize int64) ([]bytePatch, error) {
	// Quick magic check: valid ISOBMFF files begin with an 'ftyp' box (or 'wide'/'free'/'moov').
	var firstHdr [8]byte
	if _, err := r.ReadAt(firstHdr[:], 0); err != nil {
		return nil, nil
	}
	firstType := string(firstHdr[4:8])
	if firstType != "ftyp" && firstType != "moov" && firstType != "free" && firstType != "wide" && firstType != "mdat" {
		return nil, nil
	}

	var patches []bytePatch
	walks := 0
	walkMP4Boxes(r, 0, fileSize, 0, &walks, &patches)
	return patches, nil
}

func walkMP4Boxes(r io.ReaderAt, start, end int64, depth int, walks *int, patches *[]bytePatch) {
	if depth > mp4MaxDepth || start < 0 || end <= start {
		return
	}

	var hdr [16]byte
	pos := start
	for pos+8 <= end && *walks < mp4MaxBoxWalks {
		*walks++
		n, err := r.ReadAt(hdr[:8], pos)
		if err != nil && n < 8 {
			return
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[0:4]))
		boxType := string(hdr[4:8])
		headerLen := int64(8)

		switch boxSize {
		case 0:
			boxSize = end - pos
		case 1:
			if pos+16 > end {
				return
			}
			n2, err2 := r.ReadAt(hdr[8:16], pos+8)
			if err2 != nil && n2 < 8 {
				return
			}
			large := binary.BigEndian.Uint64(hdr[8:16])
			if large < 16 || large > uint64(end-pos) {
				return
			}
			boxSize = int64(large)
			headerLen = 16
		default:
			if boxSize < 8 {
				return
			}
		}

		boxEnd := pos + boxSize
		if boxEnd > end {
			boxEnd = end
		}
		payloadStart := pos + headerLen
		payloadLen := boxEnd - payloadStart

		switch boxType {
		case "ftyp":
			if depth == 0 && payloadLen >= 8 {
				inspectFtypBox(r, payloadStart, payloadLen, patches)
			}
		case "moov", "trak", "mdia", "minf", "stbl":
			walkMP4Boxes(r, payloadStart, boxEnd, depth+1, walks, patches)
		case "ctts":
			if payloadLen >= 8 {
				inspectCTTSBox(r, payloadStart, patches)
			}
		case "stts", "stss", "stsc", "stsz", "stz2", "stco", "co64":
			if payloadLen >= 8 {
				inspectZeroFullBox(r, payloadStart, patches)
			}
		}

		if boxEnd <= pos {
			return
		}
		pos = boxEnd
	}
}

func inspectFtypBox(r io.ReaderAt, payloadStart, payloadLen int64, patches *[]bytePatch) {
	readLen := payloadLen
	if readLen > 64 {
		readLen = 64
	}
	buf := make([]byte, readLen)
	if n, err := r.ReadAt(buf, payloadStart); err != nil && n < 8 {
		return
	}
	major := string(buf[0:4])
	if major != "iso5" {
		return
	}
	// Replace Twitter-vork's "iso5" major brand with standard "isom" when compatible brands
	// already advertise MP4 / ISO BMFF playback (e.g. "iso6", "mp41", "mp42").
	hasMP4Compat := false
	for off := 8; off+4 <= len(buf); off += 4 {
		b := string(buf[off : off+4])
		if b == "mp41" || b == "mp42" || b == "iso6" || b == "isom" || b == "avc1" {
			hasMP4Compat = true
			break
		}
	}
	if hasMP4Compat {
		*patches = append(*patches, bytePatch{
			offset: payloadStart,
			data:   []byte("isom"),
		})
	}
}

func inspectCTTSBox(r io.ReaderAt, payloadStart int64, patches *[]bytePatch) {
	var vf [4]byte
	if n, err := r.ReadAt(vf[:], payloadStart); err != nil && n < 4 {
		return
	}
	version := vf[0]
	flagsNonZero := vf[1] != 0 || vf[2] != 0 || vf[3] != 0
	if version <= 1 && !flagsNonZero {
		return
	}
	fixed := []byte{version, 0, 0, 0}
	if fixed[0] > 1 {
		fixed[0] = 0
	}
	*patches = append(*patches, bytePatch{
		offset: payloadStart,
		data:   fixed,
	})
}

func inspectZeroFullBox(r io.ReaderAt, payloadStart int64, patches *[]bytePatch) {
	var vf [4]byte
	if n, err := r.ReadAt(vf[:], payloadStart); err != nil && n < 4 {
		return
	}
	if vf[0] == 0 && vf[1] == 0 && vf[2] == 0 && vf[3] == 0 {
		return
	}
	*patches = append(*patches, bytePatch{
		offset: payloadStart,
		data:   []byte{0, 0, 0, 0},
	})
}
