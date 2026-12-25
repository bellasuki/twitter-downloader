package gifconv

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
)

func makeMP4Box(boxType string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], boxType)
	copy(out[8:], payload)
	return out
}

func buildTwitterVorkSampleMP4(cttsHeader [4]byte, majorBrand string) []byte {
	ftypPayload := make([]byte, 16)
	copy(ftypPayload[0:4], majorBrand)
	binary.BigEndian.PutUint32(ftypPayload[4:8], 512)
	copy(ftypPayload[8:12], "iso6")
	copy(ftypPayload[12:16], "mp41")
	ftyp := makeMP4Box("ftyp", ftypPayload)

	sttsPayload := make([]byte, 16)
	binary.BigEndian.PutUint32(sttsPayload[4:8], 1)
	binary.BigEndian.PutUint32(sttsPayload[8:12], 22)
	binary.BigEndian.PutUint32(sttsPayload[12:16], 3)
	stts := makeMP4Box("stts", sttsPayload)

	cttsPayload := make([]byte, 16)
	copy(cttsPayload[0:4], cttsHeader[:])
	binary.BigEndian.PutUint32(cttsPayload[4:8], 1)
	binary.BigEndian.PutUint32(cttsPayload[8:12], 1)
	binary.BigEndian.PutUint32(cttsPayload[12:16], 6)
	ctts := makeMP4Box("ctts", cttsPayload)

	stcoPayload := make([]byte, 12)
	binary.BigEndian.PutUint32(stcoPayload[4:8], 1)
	binary.BigEndian.PutUint32(stcoPayload[8:12], 0x1234)
	stco := makeMP4Box("stco", stcoPayload)

	stbl := makeMP4Box("stbl", bytes.Join([][]byte{stts, ctts, stco}, nil))
	minf := makeMP4Box("minf", stbl)
	mdia := makeMP4Box("mdia", minf)
	trak := makeMP4Box("trak", mdia)
	moov := makeMP4Box("moov", trak)
	mdat := makeMP4Box("mdat", []byte("FAKE_H264_NAL_PAYLOAD_BYTES_1234567890"))

	return bytes.Join([][]byte{ftyp, moov, mdat}, nil)
}

func TestSanitizeMP4ForAndroidFixesTwitterVorkCTTSAndFtyp(t *testing.T) {
	raw := buildTwitterVorkSampleMP4([4]byte{0, 0, 0, 1}, "iso5")
	origLen := len(raw)

	tmp := filepath.Join(t.TempDir(), "twitter_gif.mp4")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		t.Fatalf("write sample mp4: %v", err)
	}

	patched, err := SanitizeMP4ForAndroid(tmp)
	if err != nil {
		t.Fatalf("SanitizeMP4ForAndroid failed: %v", err)
	}
	if patched != 2 {
		t.Fatalf("patched = %d, want 2 (ftyp iso5->isom + ctts flags=1->0)", patched)
	}

	got, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatalf("read sanitized mp4: %v", err)
	}
	if len(got) != origLen {
		t.Fatalf("file size changed: got %d, want %d", len(got), origLen)
	}
	if string(got[8:12]) != "isom" {
		t.Fatalf("ftyp major_brand = %q, want %q", string(got[8:12]), "isom")
	}

	cttsIdx := bytes.Index(got, []byte("ctts"))
	if cttsIdx < 4 {
		t.Fatalf("ctts box missing after sanitize")
	}
	if !bytes.Equal(got[cttsIdx+4:cttsIdx+8], []byte{0, 0, 0, 0}) {
		t.Fatalf("ctts version/flags = %x, want 00000000", got[cttsIdx+4:cttsIdx+8])
	}

	// Verify mdat payload and stco chunk offset were not shifted or modified.
	if !bytes.Contains(got, []byte("FAKE_H264_NAL_PAYLOAD_BYTES_1234567890")) {
		t.Fatalf("mdat payload corrupted")
	}
	stcoIdx := bytes.Index(got, []byte("stco"))
	if gotOff := binary.BigEndian.Uint32(got[stcoIdx+12 : stcoIdx+16]); gotOff != 0x1234 {
		t.Fatalf("stco chunk offset = 0x%x, want 0x1234", gotOff)
	}

	// Second pass must be a no-op (idempotent).
	patched2, err := SanitizeMP4ForAndroid(tmp)
	if err != nil {
		t.Fatalf("second SanitizeMP4ForAndroid failed: %v", err)
	}
	if patched2 != 0 {
		t.Fatalf("second pass patched = %d, want 0", patched2)
	}
}

func TestSanitizeMP4BytesPreservesVersion1CTTSAndSkipsCleanOrNonMP4(t *testing.T) {
	// ctts version=1 with non-zero flags=0x000001 -> preserve version=1, clear flags.
	v1 := buildTwitterVorkSampleMP4([4]byte{1, 0, 0, 1}, "isom")
	if n := SanitizeMP4Bytes(v1); n != 1 {
		t.Fatalf("v1 ctts patched = %d, want 1", n)
	}
	idx := bytes.Index(v1, []byte("ctts"))
	if !bytes.Equal(v1[idx+4:idx+8], []byte{1, 0, 0, 0}) {
		t.Fatalf("v1 ctts version/flags = %x, want 01000000", v1[idx+4:idx+8])
	}

	// Already clean MP4 -> 0 patches.
	clean := buildTwitterVorkSampleMP4([4]byte{0, 0, 0, 0}, "isom")
	if n := SanitizeMP4Bytes(clean); n != 0 {
		t.Fatalf("clean mp4 patched = %d, want 0", n)
	}

	// Non-MP4 formats (GIF89a, PNG, JPEG, tiny/corrupt) must remain untouched.
	for _, sample := range [][]byte{
		[]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff"),
		[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"),
		[]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01"),
		[]byte("short"),
	} {
		orig := append([]byte(nil), sample...)
		if n := SanitizeMP4Bytes(sample); n != 0 {
			t.Fatalf("non-mp4 sample patched = %d, want 0", n)
		}
		if !bytes.Equal(sample, orig) {
			t.Fatalf("non-mp4 sample modified")
		}
	}
}

func TestEncodeRGBAToGIFWithDelaysPreservesCadence(t *testing.T) {
	frames := make([]*image.RGBA, 3)
	cols := []color.RGBA{
		{255, 0, 0, 255},
		{0, 255, 0, 255},
		{0, 0, 255, 255},
	}
	for i, c := range cols {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		frames[i] = img
	}

	outPath := filepath.Join(t.TempDir(), "variable.gif")
	wantDelays := []int{7, 6, 12}
	if err := EncodeRGBAToGIFWithDelays(context.Background(), frames, wantDelays, outPath); err != nil {
		t.Fatalf("EncodeRGBAToGIFWithDelays failed: %v", err)
	}

	f, err := os.Open(outPath)
	if err != nil {
		t.Fatalf("open output gif: %v", err)
	}
	defer f.Close()

	decoded, err := gif.DecodeAll(f)
	if err != nil {
		t.Fatalf("decode output gif: %v", err)
	}
	if len(decoded.Delay) != len(wantDelays) {
		t.Fatalf("delay count = %d, want %d", len(decoded.Delay), len(wantDelays))
	}
	for i, want := range wantDelays {
		if decoded.Delay[i] != want {
			t.Errorf("frame %d delay = %d, want %d", i, decoded.Delay[i], want)
		}
	}
}
