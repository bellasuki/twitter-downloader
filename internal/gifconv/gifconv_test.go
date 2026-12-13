package gifconv

import (
	"context"
	"errors"
	"image/gif"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildArgs(t *testing.T) {
	args := BuildArgs("/tmp/in.mp4", "/tmp/out.gif", PresetBalanced)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "palettegen") || !strings.Contains(joined, "paletteuse") {
		t.Fatalf("expected palettegen/paletteuse in ffmpeg args, got: %s", joined)
	}
	if !strings.Contains(joined, "-loop 0") {
		t.Fatalf("expected -loop 0 in args, got: %s", joined)
	}
	if !strings.Contains(joined, "fps=15") || !strings.Contains(joined, "min(480,iw)") {
		t.Fatalf("expected balanced preset parameters, got: %s", joined)
	}
}

func TestConvertMissingFFmpeg(t *testing.T) {
	conv := &Converter{FFmpegPath: "/nonexistent/path/to/ffmpeg"}
	if conv.Available() {
		t.Fatal("expected Available() == false for nonexistent ffmpeg")
	}
	err := conv.Convert(context.Background(), "/tmp/in.mp4", filepath.Join(t.TempDir(), "out.gif"), PresetBalanced)
	if !errors.Is(err, ErrFFmpegNotFound) {
		t.Fatalf("expected ErrFFmpegNotFound, got %v", err)
	}
}

func TestConvertRealMP4ToGIF(t *testing.T) {
	ffmpegBin := FindFFmpeg("")
	if ffmpegBin == "" {
		t.Skip("ffmpeg not installed on this machine")
	}

	dir := t.TempDir()
	inMP4 := filepath.Join(dir, "sample.mp4")
	outGIF := filepath.Join(dir, "sample.gif")

	// Generate a tiny 0.6s synthetic H.264 MP4 clip with ffmpeg.
	gen := exec.Command(ffmpegBin,
		"-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=duration=0.6:size=160x120:rate=15",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		inMP4,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("failed to generate test mp4: %v (%s)", err, string(out))
	}

	conv := &Converter{FFmpegPath: ffmpegBin}
	if err := conv.Convert(context.Background(), inMP4, outGIF, PresetCompact); err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	f, err := os.Open(outGIF)
	if err != nil {
		t.Fatalf("output gif missing: %v", err)
	}
	defer f.Close()

	decoded, err := gif.DecodeAll(f)
	if err != nil {
		t.Fatalf("output is not a valid animated GIF: %v", err)
	}
	if len(decoded.Image) < 3 {
		t.Fatalf("expected multiple animation frames, got %d", len(decoded.Image))
	}
	if decoded.LoopCount != 0 {
		t.Errorf("expected infinite loop (LoopCount=0), got %d", decoded.LoopCount)
	}
}
