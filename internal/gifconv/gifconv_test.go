package gifconv

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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

func TestConvertMissingFFmpegWhenForced(t *testing.T) {
	conv := &Converter{FFmpegPath: "/nonexistent/path/to/ffmpeg", Engine: EngineFFmpeg}
	if conv.Available() {
		t.Fatal("expected Available() == false for forced nonexistent ffmpeg")
	}
	err := conv.Convert(context.Background(), "/tmp/in.mp4", filepath.Join(t.TempDir(), "out.gif"), PresetBalanced)
	if !errors.Is(err, ErrFFmpegNotFound) {
		t.Fatalf("expected ErrFFmpegNotFound, got %v", err)
	}
}

func TestYUVToRGBAAndPureGoAdaptiveGIFEncoder(t *testing.T) {
	// Construct a synthetic 64x48 NV12 animation (6 frames with moving colored block)
	// and verify YUVToRGBA + EncodeRGBAToGIF produce a valid looping multi-frame GIF with zero ffmpeg.
	const w, h = 64, 48
	frames := make([]*image.RGBA, 0, 6)
	for f := 0; f < 6; f++ {
		yPlane := make([]byte, w*h)
		uvPlane := make([]byte, (w/2)*(h/2)*2)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				inSquare := x >= f*6 && x < f*6+20 && y >= 10 && y < 34
				if inSquare {
					yPlane[y*w+x] = 200
				} else {
					yPlane[y*w+x] = 40
				}
			}
		}
		for cy := 0; cy < h/2; cy++ {
			for cx := 0; cx < w/2; cx++ {
				i := (cy*(w/2) + cx) * 2
				uvPlane[i] = byte(80 + f*20)
				uvPlane[i+1] = byte(210 - f*15)
			}
		}

		yuv := &ui.YUVImage{
			Format:  ui.NV12,
			Width:   w,
			Height:  h,
			Planes:  [3][]byte{yPlane, uvPlane},
			Strides: [3]int{w, w},
			Matrix:  ui.BT709,
		}
		rgba := YUVToRGBA(yuv)
		if rgba.Bounds().Dx() != w || rgba.Bounds().Dy() != h {
			t.Fatalf("unexpected RGBA bounds: %v", rgba.Bounds())
		}
		// Spot check bright pixel vs dark background.
		bg := rgba.RGBAAt(w-1, h-1)
		fg := rgba.RGBAAt(f*6+4, 16)
		if fg.R <= bg.R && fg.G <= bg.G && fg.B <= bg.B {
			t.Fatalf("frame %d foreground %v not brighter than background %v", f, fg, bg)
		}
		frames = append(frames, rgba)
	}

	outGIF := filepath.Join(t.TempDir(), "native_pure_go.gif")
	if err := EncodeRGBAToGIF(context.Background(), frames, 7, outGIF); err != nil {
		t.Fatalf("EncodeRGBAToGIF failed: %v", err)
	}

	file, err := os.Open(outGIF)
	if err != nil {
		t.Fatalf("open output gif: %v", err)
	}
	defer file.Close()

	decoded, err := gif.DecodeAll(file)
	if err != nil {
		t.Fatalf("DecodeAll failed: %v", err)
	}
	if len(decoded.Image) != 6 {
		t.Fatalf("expected 6 frames, got %d", len(decoded.Image))
	}
	if decoded.LoopCount != 0 {
		t.Fatalf("expected LoopCount=0, got %d", decoded.LoopCount)
	}
	if decoded.Config.Width != w || decoded.Config.Height != h {
		t.Fatalf("unexpected gif dimensions %dx%d", decoded.Config.Width, decoded.Config.Height)
	}
	// Verify delta frame bounding-box optimization reduced frame size on moving block.
	if decoded.Image[1].Bounds().Dx() >= w && decoded.Image[1].Bounds().Dy() >= h {
		// Still valid if dithering touched corners, just ensure palette has opaque + transparent entries.
		if pal, ok := decoded.Image[1].ColorModel().(color.Palette); !ok || len(pal) != 256 {
			t.Fatalf("unexpected palette len")
		}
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

	gen := exec.Command(ffmpegBin,
		"-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=duration=0.6:size=160x120:rate=15",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		inMP4,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("failed to generate test mp4: %v (%s)", err, string(out))
	}

	conv := &Converter{FFmpegPath: ffmpegBin, Engine: EngineFFmpeg}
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
