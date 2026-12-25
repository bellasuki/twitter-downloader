//go:build android

package gifconv

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"

	"twitter-downloader/internal/androidbridge"
)

// Android uses MediaCodec / MediaMetadataRetriever (hardware + software H.264/HEVC decoding)
// + pure-Go adaptive GIF encoding.
func nativeDecoderSupported() bool { return androidbridge.Available() }

// ConvertNative decodes inputMP4 on Android via MediaCodec / MediaMetadataRetriever (zero FFmpeg binary required)
// and encodes a palette-optimized animated .gif in pure Go.
func ConvertNative(ctx context.Context, inputMP4, outputGIF string, preset Preset) error {
	// If the source file is already a valid GIF (GIF87a / GIF89a), copy it directly without re-encoding.
	if isRawGIFFile(inputMP4) {
		return copyFileAtomic(inputMP4, outputGIF)
	}

	fps, maxW := preset.params()
	if fps <= 0 {
		fps = 15
	}
	if maxW <= 0 {
		maxW = 480
	}

	tmpDir, err := os.MkdirTemp("", "xflow-gif-*")
	if err != nil {
		return fmt.Errorf("创建临时帧目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	res, err := androidbridge.ExtractFrames(ctx, inputMP4, tmpDir, fps, maxW, maxGIFFrames)
	if err != nil {
		return fmt.Errorf("Android 原生解码 MP4 失败: %w", err)
	}
	if len(res.Frames) == 0 {
		return fmt.Errorf("未能从视频中解码出任何画面帧")
	}

	delayCs := int(math.Round(100.0 / float64(fps)))
	if delayCs < 2 {
		delayCs = 2
	}

	rgbaFrames := make([]*image.RGBA, 0, len(res.Frames))
	for _, fp := range res.Frames {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, oerr := os.Open(fp)
		if oerr != nil {
			continue
		}
		img, derr := png.Decode(f)
		_ = f.Close()
		_ = os.Remove(fp)
		if derr != nil || img == nil {
			continue
		}
		if rgba, ok := img.(*image.RGBA); ok {
			rgbaFrames = append(rgbaFrames, rgba)
		} else {
			b := img.Bounds()
			dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
			rgbaFrames = append(rgbaFrames, dst)
		}
	}

	if len(rgbaFrames) == 0 {
		return fmt.Errorf("读取 Android 解码帧失败")
	}
	return EncodeRGBAToGIF(ctx, rgbaFrames, delayCs, outputGIF)
}

func isRawGIFFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [6]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil || n < 6 {
		return false
	}
	return bytes.Equal(hdr[:], []byte("GIF89a")) || bytes.Equal(hdr[:], []byte("GIF87a"))
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
