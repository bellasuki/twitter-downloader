package gifconv

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

const (
	// maxGIFFrames bounds memory and encode time if a user converts a very long clip.
	maxGIFFrames = 300
	// transparentIdx reserves the final palette slot for unchanged-pixel delta compression.
	transparentIdx = 255
	maxPaletteCols = 255
)

// NativeAvailable reports whether the OS native video decoder (Windows Media Foundation,
// macOS AVFoundation, Linux GStreamer) can decode MP4 frames without ffmpeg.
func NativeAvailable() bool {
	return nativeDecoderSupported()
}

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

// YUVToRGBA converts a MyGo ui.YUVImage (NV12 or I420, BT.601/BT.709/BT.2020, video or full range)
// into an upright *image.RGBA.
func YUVToRGBA(src *ui.YUVImage) *image.RGBA {
	w, h := src.Width, src.Height
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 || len(src.Planes[0]) == 0 {
		return dst
	}

	yPlane := src.Planes[0]
	yStride := src.Strides[0]
	if yStride <= 0 {
		yStride = w
	}

	// Select YCbCr -> RGB matrix coefficients.
	var kr, kb float64
	switch src.Matrix {
	case ui.BT709:
		kr, kb = 0.2126, 0.0722
	case ui.BT2020:
		kr, kb = 0.2627, 0.0593
	default: // BT601
		kr, kb = 0.299, 0.114
	}
	kg := 1.0 - kr - kb

	// Fixed-point 16-bit scaling for fast per-pixel conversion.
	const shift = 16
	const scale = float64(1 << shift)

	var yOff, yMul, cMul float64
	if src.FullRange {
		yOff = 0
		yMul = 1.0
		cMul = 1.0
	} else {
		yOff = 16.0
		yMul = 255.0 / 219.0
		cMul = 255.0 / 224.0
	}

	crToR := int32(math.Round(2.0 * (1.0 - kr) * cMul * scale))
	cbToG := int32(math.Round(-2.0 * kb * (1.0 - kb) / kg * cMul * scale))
	crToG := int32(math.Round(-2.0 * kr * (1.0 - kr) / kg * cMul * scale))
	cbToB := int32(math.Round(2.0 * (1.0 - kb) * cMul * scale))
	yScale := int32(math.Round(yMul * scale))
	yOffset := int32(yOff)

	isNV12 := src.Format == ui.NV12
	uvPlane := src.Planes[1]
	uvStride := src.Strides[1]
	uPlane := src.Planes[1]
	vPlane := src.Planes[2]
	uStride := src.Strides[1]
	vStride := src.Strides[2]

	for y := 0; y < h; y++ {
		yRow := y * yStride
		cRow := (y >> 1)
		dstRow := y * dst.Stride

		for x := 0; x < w; x++ {
			yi := yRow + x
			if yi >= len(yPlane) {
				continue
			}
			yv := (int32(yPlane[yi]) - yOffset) * yScale

			var cb, cr int32
			cx := x >> 1
			if isNV12 {
				uvi := cRow*uvStride + cx*2
				if uvi+1 < len(uvPlane) {
					cb = int32(uvPlane[uvi]) - 128
					cr = int32(uvPlane[uvi+1]) - 128
				}
			} else {
				uiIdx := cRow*uStride + cx
				viIdx := cRow*vStride + cx
				if uiIdx < len(uPlane) && viIdx < len(vPlane) {
					cb = int32(uPlane[uiIdx]) - 128
					cr = int32(vPlane[viIdx]) - 128
				}
			}

			r := clampByte((yv + crToR*cr + (1 << (shift - 1))) >> shift)
			g := clampByte((yv + cbToG*cb + crToG*cr + (1 << (shift - 1))) >> shift)
			b := clampByte((yv + cbToB*cb + (1 << (shift - 1))) >> shift)

			di := dstRow + x*4
			dst.Pix[di+0] = r
			dst.Pix[di+1] = g
			dst.Pix[di+2] = b
			dst.Pix[di+3] = 255
		}
	}
	return dst
}

// EncodeRGBAToGIF builds a shared 255-color adaptive median-cut palette across all frames,
// applies Floyd-Steinberg dithering + delta-frame bounding-box cropping, and writes outputGIF atomically.
func EncodeRGBAToGIF(ctx context.Context, frames []*image.RGBA, delayCs int, outputGIF string) error {
	if len(frames) == 0 {
		return fmt.Errorf("没有可编码的画面帧")
	}
	if err := os.MkdirAll(filepath.Dir(outputGIF), 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	bounds := frames[0].Bounds()
	w, h := bounds.Dx(), bounds.Dy()

	// Build a global 255-color adaptive palette + 1 transparent slot (index 255).
	pal := buildMedianCutPalette(frames, maxPaletteCols)
	fullPal := make(color.Palette, 256)
	copy(fullPal, pal)
	for i := len(pal); i < transparentIdx; i++ {
		fullPal[i] = color.RGBA{0, 0, 0, 255}
	}
	fullPal[transparentIdx] = color.RGBA{0, 0, 0, 0}

	// Quantize frames with Floyd-Steinberg dithering onto the opaque palette.
	opaquePal := fullPal[:transparentIdx]
	quantized := make([]*image.Paletted, len(frames))
	for i, fr := range frames {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := image.NewPaletted(image.Rect(0, 0, w, h), opaquePal)
		draw.FloydSteinberg.Draw(p, p.Bounds(), fr, fr.Bounds().Min)
		quantized[i] = p
	}

	// Apply delta compression & bounding-box cropping for subsequent frames.
	out := &gif.GIF{
		Image:     make([]*image.Paletted, len(quantized)),
		Delay:     make([]int, len(quantized)),
		Disposal:  make([]byte, len(quantized)),
		LoopCount: 0,
		Config: image.Config{
			ColorModel: fullPal,
			Width:      w,
			Height:     h,
		},
	}

	// Frame 0 is always full-frame.
	f0 := image.NewPaletted(image.Rect(0, 0, w, h), fullPal)
	copy(f0.Pix, quantized[0].Pix)
	out.Image[0] = f0
	out.Delay[0] = delayCs
	out.Disposal[0] = gif.DisposalNone

	prevPix := quantized[0].Pix
	for i := 1; i < len(quantized); i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		curPix := quantized[i].Pix
		minX, minY := w, h
		maxX, maxY := -1, -1

		for y := 0; y < h; y++ {
			off := y * w
			for x := 0; x < w; x++ {
				if curPix[off+x] != prevPix[off+x] {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}

		if maxX < minX || maxY < minY {
			// Identical frame: emit a 1x1 transparent frame to preserve timing cheaply.
			tiny := image.NewPaletted(image.Rect(0, 0, 1, 1), fullPal)
			tiny.Pix[0] = transparentIdx
			out.Image[i] = tiny
			out.Delay[i] = delayCs
			out.Disposal[i] = gif.DisposalNone
			continue
		}

		cw, ch := maxX-minX+1, maxY-minY+1
		delta := image.NewPaletted(image.Rect(minX, minY, maxX+1, maxY+1), fullPal)
		for y := 0; y < ch; y++ {
			srcOff := (minY+y)*w + minX
			dstOff := y * delta.Stride
			for x := 0; x < cw; x++ {
				cIdx := curPix[srcOff+x]
				if cIdx == prevPix[srcOff+x] {
					delta.Pix[dstOff+x] = transparentIdx
				} else {
					delta.Pix[dstOff+x] = cIdx
				}
			}
		}
		out.Image[i] = delta
		out.Delay[i] = delayCs
		out.Disposal[i] = gif.DisposalNone
		prevPix = curPix
	}

	tmpOut := outputGIF + ".tmp.gif"
	_ = os.Remove(tmpOut)
	defer func() {
		if _, err := os.Stat(tmpOut); err == nil {
			_ = os.Remove(tmpOut)
		}
	}()

	f, err := os.Create(tmpOut)
	if err != nil {
		return fmt.Errorf("创建临时 GIF 文件失败: %w", err)
	}
	if err := gif.EncodeAll(f, out); err != nil {
		_ = f.Close()
		return fmt.Errorf("编码 GIF 失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("写入 GIF 文件失败: %w", err)
	}
	if err := os.Rename(tmpOut, outputGIF); err != nil {
		return fmt.Errorf("保存 GIF 文件失败: %w", err)
	}
	return nil
}

// rgbSample is a quantized 5-bit-per-channel color bucket used by median-cut.
type rgbBucket struct {
	r, g, b uint8
	count   uint32
}

type colorBox struct {
	items []rgbBucket
	total uint64
	rMin  uint8
	rMax  uint8
	gMin  uint8
	gMax  uint8
	bMin  uint8
	bMax  uint8
}

func newColorBox(items []rgbBucket) colorBox {
	box := colorBox{
		items: items,
		rMin:  255, gMin: 255, bMin: 255,
	}
	for _, it := range items {
		box.total += uint64(it.count)
		if it.r < box.rMin {
			box.rMin = it.r
		}
		if it.r > box.rMax {
			box.rMax = it.r
		}
		if it.g < box.gMin {
			box.gMin = it.g
		}
		if it.g > box.gMax {
			box.gMax = it.g
		}
		if it.b < box.bMin {
			box.bMin = it.b
		}
		if it.b > box.bMax {
			box.bMax = it.b
		}
	}
	return box
}

func (b colorBox) widestChannel() (axis int, span uint8) {
	dr := b.rMax - b.rMin
	dg := b.gMax - b.gMin
	db := b.bMax - b.bMin
	if dg >= dr && dg >= db {
		return 1, dg
	}
	if dr >= db {
		return 0, dr
	}
	return 2, db
}

func (b colorBox) averageColor() color.RGBA {
	if b.total == 0 {
		return color.RGBA{0, 0, 0, 255}
	}
	var sr, sg, sb uint64
	for _, it := range b.items {
		c := uint64(it.count)
		sr += uint64(it.r) * c
		sg += uint64(it.g) * c
		sb += uint64(it.b) * c
	}
	return color.RGBA{
		R: uint8(sr / b.total),
		G: uint8(sg / b.total),
		B: uint8(sb / b.total),
		A: 255,
	}
}

// buildMedianCutPalette builds an adaptive palette of up to maxColors colors from sampled frame pixels.
func buildMedianCutPalette(frames []*image.RGBA, maxColors int) color.Palette {
	// 5-bit RGB histogram (32x32x32 = 32768 buckets) — fast, compact, high color fidelity.
	var hist [32768]uint32
	frameStep := 1
	if len(frames) > 24 {
		frameStep = len(frames) / 24
	}

	for fi := 0; fi < len(frames); fi += frameStep {
		fr := frames[fi]
		b := fr.Bounds()
		w, h := b.Dx(), b.Dy()
		pxStep := 1
		if w*h > 160000 {
			pxStep = 2
		}
		for y := 0; y < h; y += pxStep {
			row := y * fr.Stride
			for x := 0; x < w; x += pxStep {
				di := row + x*4
				r := fr.Pix[di] >> 3
				g := fr.Pix[di+1] >> 3
				bl := fr.Pix[di+2] >> 3
				hist[(int(r)<<10)|(int(g)<<5)|int(bl)]++
			}
		}
	}

	buckets := make([]rgbBucket, 0, 1024)
	for idx, cnt := range hist {
		if cnt == 0 {
			continue
		}
		r5 := uint8((idx >> 10) & 31)
		g5 := uint8((idx >> 5) & 31)
		b5 := uint8(idx & 31)
		buckets = append(buckets, rgbBucket{
			r:     (r5 << 3) | (r5 >> 2),
			g:     (g5 << 3) | (g5 >> 2),
			b:     (b5 << 3) | (b5 >> 2),
			count: cnt,
		})
	}
	if len(buckets) == 0 {
		return color.Palette{color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}}
	}

	boxes := []colorBox{newColorBox(buckets)}
	for len(boxes) < maxColors {
		// Pick the splittable box with highest weighted spread (span * population).
		bestIdx := -1
		var bestScore uint64
		for i, bx := range boxes {
			if len(bx.items) < 2 {
				continue
			}
			_, span := bx.widestChannel()
			if span == 0 {
				continue
			}
			score := uint64(span) * bx.total
			if score > bestScore {
				bestScore = score
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}

		target := boxes[bestIdx]
		axis, _ := target.widestChannel()
		sort.Slice(target.items, func(i, j int) bool {
			switch axis {
			case 0:
				return target.items[i].r < target.items[j].r
			case 1:
				return target.items[i].g < target.items[j].g
			default:
				return target.items[i].b < target.items[j].b
			}
		})

		half := target.total / 2
		var acc uint64
		split := 1
		for i, it := range target.items {
			acc += uint64(it.count)
			if acc >= half && i > 0 {
				split = i
				break
			}
		}
		if split >= len(target.items) {
			split = len(target.items) - 1
		}

		left := newColorBox(target.items[:split])
		right := newColorBox(target.items[split:])
		boxes[bestIdx] = left
		boxes = append(boxes, right)
	}

	pal := make(color.Palette, 0, len(boxes))
	for _, bx := range boxes {
		pal = append(pal, bx.averageColor())
	}
	return pal
}

func clampByte(v int32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}
