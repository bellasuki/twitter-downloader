package downloader

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"twitter-downloader/internal/twitter"
)

func TestBuildFilenameForHLS(t *testing.T) {
	name := BuildFilename(Request{
		TweetID:      "2PORONnBBLPAPO",
		AuthorHandle: "SpaceX",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/playlist_720p.m3u8?type=replay",
		Container:    "m3u8",
		QualityTag:   "720p",
	})
	if name != "SpaceX_2PORONnBBLPAPO_1_720p.mp4" {
		t.Fatalf("BuildFilename for HLS = %q, want SpaceX_2PORONnBBLPAPO_1_720p.mp4", name)
	}
}

// TestHLSMPEGTSDownloadAndPureGoRemuxWithFFprobe synthesizes a real multi-segment H.264 (with B-frames) + AAC
// MPEG-TS HLS stream, downloads and remuxes it via our 100% pure-Go remuxer (zero ffmpeg calls in downloader),
// and validates the resulting faststart MP4 with ffprobe + full ffmpeg decode verification.
func TestHLSMPEGTSDownloadAndPureGoRemuxWithFFprobe(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment for generating TS fixtures")
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed in test environment")
	}

	hlsDir := t.TempDir()
	childPlaylist := filepath.Join(hlsDir, "playlist_360p.m3u8")

	// Generate a 3-second 640x360 H.264 High Profile video WITH B-frames (-bf 2 -> PTS != DTS -> exercises ctts!)
	// plus 48 kHz stereo AAC audio, segmented into 3 MPEG-TS chunks.
	genCmd := exec.Command(ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=640x360:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3",
		"-c:v", "libx264", "-profile:v", "high", "-pix_fmt", "yuv420p", "-bf", "2", "-g", "30",
		"-c:a", "aac", "-ac", "2", "-ar", "48000", "-b:a", "128k",
		"-f", "hls",
		"-hls_time", "1",
		"-hls_playlist_type", "vod",
		"-hls_segment_filename", filepath.Join(hlsDir, "seg_%03d.ts"),
		childPlaylist,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to generate TS HLS fixture: %v\n%s", err, string(out))
	}

	// Write a master.m3u8 pointing to playlist_360p.m3u8 to exercise master->child expansion during download too.
	masterContent := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=640x360\nplaylist_360p.m3u8?type=replay\n"
	if err := os.WriteFile(filepath.Join(hlsDir, "master.m3u8"), []byte(masterContent), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.FileServer(http.Dir(hlsDir)))
	defer srv.Close()

	outDir := t.TempDir()
	doneCh := make(chan Snapshot, 8)
	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithConcurrency(2),
		WithOnUpdate(func(s Snapshot) {
			if s.Status == StatusDone || s.Status == StatusFailed || s.Status == StatusCanceled {
				doneCh <- s
			}
		}),
	)
	defer mgr.Close()

	snap := mgr.Enqueue(Request{
		TweetID:      "2PORONnBBLPAPO",
		AuthorHandle: "Broadcaster",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/master.m3u8?type=replay",
		Container:    "m3u8",
		QualityTag:   "360p",
		OutputDir:    outDir,
	})

	var final Snapshot
	select {
	case final = <-doneCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for HLS download %s", snap.ID)
	}
	if final.Status != StatusDone {
		t.Fatalf("HLS download failed: status=%s err=%s", final.Status, final.Error)
	}
	if !strings.HasSuffix(final.FilePath, ".mp4") {
		t.Fatalf("expected .mp4 output, got %q", final.FilePath)
	}

	// Verify faststart layout: ftyp -> moov -> mdat (moov appears before mdat).
	mp4Bytes, err := os.ReadFile(final.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(mp4Bytes) < 1024 || string(mp4Bytes[4:8]) != "ftyp" {
		t.Fatalf("invalid MP4 header: len=%d magic=%q", len(mp4Bytes), string(mp4Bytes[4:8]))
	}
	moovIdx := bytes.Index(mp4Bytes, []byte("moov"))
	mdatIdx := bytes.Index(mp4Bytes, []byte("mdat"))
	if moovIdx < 0 || mdatIdx < 0 || moovIdx > mdatIdx {
		t.Fatalf("expected faststart MP4 with moov before mdat (moov=%d mdat=%d)", moovIdx, mdatIdx)
	}

	// Validate streams, resolution, codec, sample rate, and duration via ffprobe.
	probeOut, err := exec.Command(ffprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		final.FilePath,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe rejected pure-Go MP4: %v\n%s", err, string(probeOut))
	}

	var probe struct {
		Streams []struct {
			CodecType  string `json:"codec_type"`
			CodecName  string `json:"codec_name"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
			SampleRate string `json:"sample_rate"`
			Channels   int    `json:"channels"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(probeOut, &probe); err != nil {
		t.Fatalf("failed to decode ffprobe json: %v\n%s", err, string(probeOut))
	}

	var sawVideo, sawAudio bool
	for _, st := range probe.Streams {
		switch st.CodecType {
		case "video":
			sawVideo = true
			if st.CodecName != "h264" || st.Width != 640 || st.Height != 360 {
				t.Fatalf("unexpected video stream: %+v", st)
			}
		case "audio":
			sawAudio = true
			if st.CodecName != "aac" || st.SampleRate != "48000" || st.Channels != 2 {
				t.Fatalf("unexpected audio stream: %+v", st)
			}
		}
	}
	if !sawVideo || !sawAudio {
		t.Fatalf("expected both video and audio streams in remuxed MP4, got: %+v", probe.Streams)
	}
	dur, _ := strconv.ParseFloat(probe.Format.Duration, 64)
	if dur < 2.5 || dur > 3.6 {
		t.Fatalf("unexpected MP4 duration: %.2fs (want ~3.0s)", dur)
	}

	// Full decode check via ffmpeg -v error -i out.mp4 -f null - (must report zero decode errors!).
	decOut, err := exec.Command(ffmpegPath, "-v", "error", "-i", final.FilePath, "-f", "null", "-").CombinedOutput()
	if err != nil || len(bytes.TrimSpace(decOut)) > 0 {
		t.Fatalf("ffmpeg full decode check reported errors: err=%v output=%q", err, string(decOut))
	}
}

func TestHLSAES128EncryptionAndFMP4Stream(t *testing.T) {
	// 1. Test AES-128 CBC decryption with sequence-derived IV and PKCS#7 padding.
	key := []byte("0123456789abcdef")
	plain := []byte("fake-mp4-segment-payload-for-hls-aes128-test")
	padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(padLen)}, padLen)...)
	iv := make([]byte, aes.BlockSize)
	binary.BigEndian.PutUint64(iv[8:], 42)
	blk, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(ciphertext, padded)

	gotPlain, err := decryptHLSAES128(ciphertext, key, nil, 42)
	if err != nil {
		t.Fatalf("decryptHLSAES128 failed: %v", err)
	}
	if !bytes.Equal(gotPlain, plain) {
		t.Fatalf("decrypted mismatch: got %q want %q", string(gotPlain), string(plain))
	}

	// 2. Test fMP4 (#EXT-X-MAP + AES-128 segments) end-to-end download via Manager.
	initChunk := append([]byte{0x00, 0x00, 0x00, 0x10}, []byte("ftypisom0000")...)
	seg0Plain := append([]byte{0x00, 0x00, 0x00, 0x10}, []byte("moof11112222")...)
	seg1Plain := append([]byte{0x00, 0x00, 0x00, 0x10}, []byte("moof33334444")...)

	encrypt := func(src []byte, seq uint64) []byte {
		p := aes.BlockSize - (len(src) % aes.BlockSize)
		in := append(append([]byte(nil), src...), bytes.Repeat([]byte{byte(p)}, p)...)
		segIV := make([]byte, aes.BlockSize)
		binary.BigEndian.PutUint64(segIV[8:], seq)
		out := make([]byte, len(in))
		cipher.NewCBCEncrypter(blk, segIV).CryptBlocks(out, in)
		return out
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = fmt.Fprint(w, `#EXTM3U
#EXT-X-VERSION:7
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-MAP:URI="init.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="key.bin"
#EXTINF:2.0,
seg0.m4s
#EXTINF:2.0,
seg1.m4s
#EXT-X-ENDLIST
`)
		case "/key.bin":
			_, _ = w.Write(key)
		case "/init.mp4":
			_, _ = w.Write(initChunk)
		case "/seg0.m4s":
			_, _ = w.Write(encrypt(seg0Plain, 10))
		case "/seg1.m4s":
			_, _ = w.Write(encrypt(seg1Plain, 11))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	outDir := t.TempDir()
	doneCh := make(chan Snapshot, 4)
	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithOnUpdate(func(s Snapshot) {
			if s.Status == StatusDone || s.Status == StatusFailed {
				doneCh <- s
			}
		}),
	)
	defer mgr.Close()

	mgr.Enqueue(Request{
		TweetID:      "fmp4live",
		AuthorHandle: "host",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/live.m3u8",
		Container:    "m3u8",
		OutputDir:    outDir,
	})

	final := <-doneCh
	if final.Status != StatusDone {
		t.Fatalf("fMP4 HLS download failed: status=%s err=%s", final.Status, final.Error)
	}
	got, err := os.ReadFile(final.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Join([][]byte{initChunk, seg0Plain, seg1Plain}, nil)
	if !bytes.Equal(got, want) {
		t.Fatalf("concatenated decrypted fMP4 mismatch: len=%d want=%d", len(got), len(want))
	}
}

// TestHLSStallWatchdogRecoveryAndFreshRetry simulates the exact real-world Fastly/proxy failure
// mode where a segment streams partial bytes and then stalls forever on a half-dead connection.
// Verifies the stall watchdog aborts the stalled read, rolls back discarded partial bytes,
// retries on a fresh connection with browser headers, and produces a byte-exact output file.
func TestHLSStallWatchdogRecoveryAndFreshRetry(t *testing.T) {
	initChunk := append([]byte{0x00, 0x00, 0x00, 0x10}, []byte("ftypisom0000")...)
	makeSeg := func(tag byte) []byte {
		b := bytes.Repeat([]byte{tag}, 64*1024)
		copy(b[:8], []byte{0x00, 0x00, 0x00, 0x10, 'm', 'o', 'o', 'f'})
		return b
	}
	segData := [][]byte{makeSeg('A'), makeSeg('B'), makeSeg('C'), makeSeg('D')}

	var seg1Attempts atomic.Int32
	var sawOriginHeader atomic.Bool
	var sawRetryClose atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") == "https://x.com" && r.Header.Get("Referer") == "https://x.com/" {
			sawOriginHeader.Store(true)
		}
		switch r.URL.Path {
		case "/playlist.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MAP:URI=\"init.mp4\"\n"+
				"#EXTINF:4.0,\nseg0.m4s\n#EXTINF:4.0,\nseg1.m4s\n#EXTINF:4.0,\nseg2.m4s\n#EXTINF:4.0,\nseg3.m4s\n#EXT-X-ENDLIST\n")
		case "/init.mp4":
			_, _ = w.Write(initChunk)
		case "/seg0.m4s":
			_, _ = w.Write(segData[0])
		case "/seg1.m4s":
			attempt := seg1Attempts.Add(1)
			if attempt == 1 {
				// Stream partial bytes and then stall indefinitely until watchdog aborts us.
				w.Header().Set("Content-Length", strconv.Itoa(len(segData[1])))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(segData[1][:8192])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-r.Context().Done()
				return
			}
			if strings.EqualFold(r.Header.Get("Connection"), "close") {
				sawRetryClose.Store(true)
			}
			_, _ = w.Write(segData[1])
		case "/seg2.m4s":
			_, _ = w.Write(segData[2])
		case "/seg3.m4s":
			_, _ = w.Write(segData[3])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	outDir := t.TempDir()
	doneCh := make(chan Snapshot, 4)
	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithHLSConcurrency(4),
		WithHLSStallTimeout(220*time.Millisecond),
		WithOnUpdate(func(s Snapshot) {
			if s.Status == StatusDone || s.Status == StatusFailed || s.Status == StatusCanceled {
				doneCh <- s
			}
		}),
	)
	defer mgr.Close()

	mgr.Enqueue(Request{
		TweetID:      "2PORONnBBLPAPO",
		AuthorHandle: "rute_la_belle",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/playlist.m3u8",
		Container:    "m3u8",
		OutputDir:    outDir,
	})

	var final Snapshot
	select {
	case final = <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("HLS download deadlocked on stalled segment instead of recovering via watchdog")
	}
	if final.Status != StatusDone {
		t.Fatalf("expected StatusDone after stall recovery, got status=%s err=%s", final.Status, final.Error)
	}
	if seg1Attempts.Load() < 2 {
		t.Fatalf("expected seg1 to be retried after stall, attempts=%d", seg1Attempts.Load())
	}
	if !sawOriginHeader.Load() {
		t.Fatal("expected browser Origin/Referer headers on HLS segment requests")
	}
	if !sawRetryClose.Load() {
		t.Fatal("expected Connection: close on retry attempt to dodge poisoned keep-alive sockets")
	}

	got, err := os.ReadFile(final.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Join([][]byte{initChunk, segData[0], segData[1], segData[2], segData[3]}, nil)
	if !bytes.Equal(got, want) {
		t.Fatalf("recovered output mismatch: len=%d want=%d", len(got), len(want))
	}
}

// TestHLSInstantCancelDuringStalledSegments verifies canceling a stalled HLS download
// aborts all active workers and transitions to StatusCanceled within 500ms.
func TestHLSInstantCancelDuringStalledSegments(t *testing.T) {
	var inFlight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/playlist.m3u8" {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			var b strings.Builder
			b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
			for i := 0; i < 8; i++ {
				fmt.Fprintf(&b, "#EXTINF:4.0,\nseg%d.ts\n", i)
			}
			b.WriteString("#EXT-X-ENDLIST\n")
			_, _ = w.Write([]byte(b.String()))
			return
		}
		// Send response headers + 1 KB then stall until client cancels.
		inFlight.Add(1)
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte{'X'}, 1024))
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	outDir := t.TempDir()
	doneCh := make(chan Snapshot, 4)
	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithHLSConcurrency(6),
		WithHLSStallTimeout(10*time.Second),
		WithOnUpdate(func(s Snapshot) {
			if s.Status == StatusDone || s.Status == StatusFailed || s.Status == StatusCanceled {
				doneCh <- s
			}
		}),
	)
	defer mgr.Close()

	snap := mgr.Enqueue(Request{
		TweetID:      "cancel_test",
		AuthorHandle: "host",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/playlist.m3u8",
		Container:    "m3u8",
		OutputDir:    outDir,
	})

	// Wait until workers are actively blocked inside segment reads.
	deadline := time.Now().Add(2 * time.Second)
	for inFlight.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if inFlight.Load() == 0 {
		t.Fatal("workers never reached segment handlers")
	}

	cancelStart := time.Now()
	mgr.Cancel(snap.ID)

	select {
	case final := <-doneCh:
		if final.Status != StatusCanceled {
			t.Fatalf("expected StatusCanceled, got %s (err=%s)", final.Status, final.Error)
		}
		if elapsed := time.Since(cancelStart); elapsed > 600*time.Millisecond {
			t.Fatalf("cancel took too long: %v (want < 600ms)", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled HLS job to terminate")
	}
}

func TestTSToMP4FinalizeRespectsContextCancel(t *testing.T) {
	tmpDir := t.TempDir()
	rm, err := newTSToMP4Remuxer(filepath.Join(tmpDir, "test.mdat.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	defer rm.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	outPath := filepath.Join(tmpDir, "out.mp4")
	if _, err := rm.Finalize(ctx, outPath); err != context.Canceled {
		t.Fatalf("expected context.Canceled from Finalize with canceled ctx, got %v", err)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected no output file on canceled Finalize, statErr=%v", statErr)
	}
}
