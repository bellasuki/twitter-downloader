//go:build !android

package gifconv

import (
	"context"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/egoist/mygo/ui/video"
)

// ConvertNative decodes inputMP4 using MyGo's OS-native video.Reader (Windows Media Foundation
// on Windows — zero ffmpeg, zero cgo) and encodes a palette-optimized animated .gif in pure Go.
func ConvertNative(ctx context.Context, inputMP4, outputGIF string, preset Preset) error {
	fps, maxW := preset.params()
	if fps <= 0 {
		fps = 15
	}

	reader, err := video.NewReader(inputMP4, video.ReaderOptions{
		MaxWidth: maxW,
	})
	if err != nil {
		return fmt.Errorf("内置解码器打开 MP4 失败: %w", err)
	}
	defer reader.Close()

	dur := reader.Duration()
	if dur <= 0 {
		// Fallback for short clips whose container duration header is missing: probe up to 10s.
		dur = 10 * time.Second
	}

	step := time.Second / time.Duration(fps)
	delayCs := int(math.Round(100.0 / float64(fps)))
	if delayCs < 2 {
		delayCs = 2
	}

	var rgbaFrames []*image.RGBA
	var lastPTS time.Duration = -1

	for t := time.Duration(0); t < dur && len(rgbaFrames) < maxGIFFrames; t += step {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		yuv, pts, ferr := reader.Frame(t)
		if ferr != nil {
			if len(rgbaFrames) > 0 {
				break
			}
			return fmt.Errorf("解码视频帧失败: %w", ferr)
		}
		if yuv == nil || yuv.Width <= 0 || yuv.Height <= 0 {
			continue
		}
		// Skip duplicate trailing frames after end of short clip.
		if lastPTS >= 0 && pts == lastPTS && len(rgbaFrames) > 0 {
			if t > pts+step*2 {
				break
			}
			continue
		}
		lastPTS = pts
		rgbaFrames = append(rgbaFrames, YUVToRGBA(yuv))
	}

	if len(rgbaFrames) == 0 {
		return fmt.Errorf("未能从视频中解码出任何画面帧")
	}

	return EncodeRGBAToGIF(ctx, rgbaFrames, delayCs, outputGIF)
}
