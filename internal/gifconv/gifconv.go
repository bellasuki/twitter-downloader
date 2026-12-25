package gifconv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// ErrFFmpegNotFound is returned when neither the built-in native decoder nor ffmpeg is available.
var ErrFFmpegNotFound = errors.New("当前系统无可用 GIF 转码引擎（请安装 ffmpeg 或选择保存原始 MP4）")

// Engine selects which MP4 -> GIF backend Converter uses.
type Engine string

const (
	// EngineAuto uses the built-in OS-native decoder (Windows Media Foundation / AVFoundation)
	// with pure-Go adaptive palette GIF encoding (zero ffmpeg required), falling back to ffmpeg if needed.
	EngineAuto Engine = "auto"
	// EngineNative forces the built-in zero-ffmpeg native decoder + pure-Go GIF encoder.
	EngineNative Engine = "native"
	// EngineFFmpeg forces external ffmpeg CLI transcoding.
	EngineFFmpeg Engine = "ffmpeg"
)

// Preset configures frame rate and maximum output width for MP4 -> GIF transcoding.
type Preset string

const (
	PresetBalanced Preset = "balanced" // 15 FPS, max width 480px
	PresetHigh     Preset = "high"     // 20 FPS, max width 720px (or original if smaller)
	PresetCompact  Preset = "compact"  // 12 FPS, max width 320px
)

// DisplayLabel returns the Chinese UI label for a GIF preset.
func (p Preset) DisplayLabel() string {
	switch p {
	case PresetHigh:
		return "高画质 (20fps · 720p)"
	case PresetCompact:
		return "轻量 (12fps · 320p)"
	default:
		return "均衡 (15fps · 480p)"
	}
}

// PresetFromLabel converts a UI dropdown label back to a Preset.
func PresetFromLabel(label string) Preset {
	switch {
	case strings.Contains(label, "高画质"):
		return PresetHigh
	case strings.Contains(label, "轻量"):
		return PresetCompact
	default:
		return PresetBalanced
	}
}

func (p Preset) params() (fps int, maxWidth int) {
	switch p {
	case PresetHigh:
		return 20, 720
	case PresetCompact:
		return 12, 320
	default:
		return 15, 480
	}
}

// Converter converts Twitter's looping H.264 MP4 clips into palette-optimized animated .gif files.
// On Windows it works completely out-of-the-box without ffmpeg via Windows Media Foundation + pure-Go GIF encoding.
type Converter struct {
	mu         sync.RWMutex
	FFmpegPath string
	Engine     Engine
}

// NewConverter creates a Converter defaulting to EngineAuto (built-in native decoder first, zero ffmpeg needed on Windows).
func NewConverter() *Converter {
	return &Converter{
		FFmpegPath: FindFFmpeg(""),
		Engine:     EngineAuto,
	}
}

// SetEngine selects the preferred conversion engine.
func (c *Converter) SetEngine(e Engine) {
	if e != EngineNative && e != EngineFFmpeg {
		e = EngineAuto
	}
	c.mu.Lock()
	c.Engine = e
	c.mu.Unlock()
}

// SetCustomPath updates the optional ffmpeg executable path (or clears it to re-run auto-detection)
// and returns the newly resolved binary path.
func (c *Converter) SetCustomPath(customPath string) string {
	resolved := FindFFmpeg(customPath)
	c.mu.Lock()
	if strings.TrimSpace(customPath) != "" {
		c.FFmpegPath = strings.TrimSpace(customPath)
	} else {
		c.FFmpegPath = resolved
	}
	c.mu.Unlock()
	return resolved
}

// Available reports whether GIF transcoding can run (either built-in native engine or ffmpeg).
func (c *Converter) Available() bool {
	c.mu.RLock()
	eng := c.Engine
	c.mu.RUnlock()

	switch eng {
	case EngineNative:
		return NativeAvailable()
	case EngineFFmpeg:
		return c.resolvePath() != ""
	default:
		return NativeAvailable() || c.resolvePath() != ""
	}
}

// UsingNative reports whether the built-in zero-ffmpeg native engine will be used.
func (c *Converter) UsingNative() bool {
	c.mu.RLock()
	eng := c.Engine
	c.mu.RUnlock()
	if eng == EngineFFmpeg {
		return false
	}
	return NativeAvailable()
}

// EngineSummary returns a compact status label describing the active GIF engine.
func (c *Converter) EngineSummary() string {
	if c.UsingNative() {
		if runtime.GOOS == "android" {
			return "Android 原生免 ffmpeg"
		}
		return "内置免 ffmpeg"
	}
	if c.resolvePath() != "" {
		return "ffmpeg"
	}
	return "未就绪"
}

// Path returns the resolved optional ffmpeg executable path, or "" if unavailable.
func (c *Converter) Path() string {
	return c.resolvePath()
}

func (c *Converter) resolvePath() string {
	if c != nil {
		c.mu.RLock()
		configured := strings.TrimSpace(c.FFmpegPath)
		c.mu.RUnlock()
		if configured != "" {
			return FindFFmpeg(configured)
		}
	}
	return FindFFmpeg("")
}

// FindFFmpeg locates optional ffmpeg via customPath, beside the running executable,
// PATH, or common Windows/macOS/Linux package manager install locations.
func FindFFmpeg(customPath string) string {
	if p := strings.TrimSpace(customPath); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		if found, err := exec.LookPath(p); err == nil {
			return found
		}
		return ""
	}

	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		name := "ffmpeg"
		if runtime.GOOS == "windows" {
			name = "ffmpeg.exe"
		}
		for _, rel := range []string{name, filepath.Join("bin", name)} {
			cand := filepath.Join(exeDir, rel)
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
				return cand
			}
		}
	}

	if found, err := exec.LookPath("ffmpeg"); err == nil {
		return found
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		localAppData := os.Getenv("LOCALAPPDATA")
		userProfile := os.Getenv("USERPROFILE")
		if localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "Microsoft", "WinGet", "Links", "ffmpeg.exe"))
			wingetGlob := filepath.Join(localAppData, "Microsoft", "WinGet", "Packages", "*FFmpeg*", "*", "bin", "ffmpeg.exe")
			if matches, _ := filepath.Glob(wingetGlob); len(matches) > 0 {
				candidates = append(candidates, matches...)
			}
		}
		if userProfile != "" {
			candidates = append(candidates, filepath.Join(userProfile, "scoop", "shims", "ffmpeg.exe"))
		}
		candidates = append(candidates,
			`C:\ProgramData\chocolatey\bin\ffmpeg.exe`,
			`C:\ffmpeg\bin\ffmpeg.exe`,
			`C:\Program Files\ffmpeg\bin\ffmpeg.exe`,
		)
	case "darwin":
		candidates = []string{
			"/opt/homebrew/bin/ffmpeg",
			"/usr/local/bin/ffmpeg",
			"/opt/local/bin/ffmpeg",
		}
	default:
		candidates = []string{
			"/usr/bin/ffmpeg",
			"/usr/local/bin/ffmpeg",
			"/snap/bin/ffmpeg",
		}
	}

	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

// BuildArgs constructs the optional ffmpeg command arguments for palette-optimized GIF output.
func BuildArgs(inputPath, outputPath string, preset Preset) []string {
	fps, maxW := preset.params()
	filter := fmt.Sprintf(
		"fps=%d,scale='min(%d,iw)':-1:flags=lanczos,split[s0][s1];[s0]palettegen=stats_mode=diff[p];[s1][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle",
		fps, maxW,
	)
	return []string{
		"-y",
		"-v", "error",
		"-i", inputPath,
		"-vf", filter,
		"-loop", "0",
		outputPath,
	}
}

// Convert transcodes inputMP4 into an animated GIF at outputGIF atomically.
// In EngineAuto mode, it uses the zero-ffmpeg OS-native decoder first (Windows Media Foundation on Windows)
// and falls back to ffmpeg only if native decoding is unavailable or returns an error.
func (c *Converter) Convert(ctx context.Context, inputMP4, outputGIF string, preset Preset) error {
	c.mu.RLock()
	eng := c.Engine
	c.mu.RUnlock()

	if eng == EngineNative {
		return ConvertNative(ctx, inputMP4, outputGIF, preset)
	}

	if eng == EngineAuto && NativeAvailable() {
		err := ConvertNative(ctx, inputMP4, outputGIF, preset)
		if err == nil || ctx.Err() != nil {
			return err
		}
		// Fall back to ffmpeg if available.
		if c.resolvePath() != "" {
			return c.convertFFmpeg(ctx, inputMP4, outputGIF, preset)
		}
		return err
	}

	return c.convertFFmpeg(ctx, inputMP4, outputGIF, preset)
}

func (c *Converter) convertFFmpeg(ctx context.Context, inputMP4, outputGIF string, preset Preset) error {
	ffmpegBin := c.resolvePath()
	if ffmpegBin == "" {
		return ErrFFmpegNotFound
	}
	if err := os.MkdirAll(filepath.Dir(outputGIF), 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	tmpOut := outputGIF + ".tmp.gif"
	_ = os.Remove(tmpOut)
	defer func() {
		if _, err := os.Stat(tmpOut); err == nil {
			_ = os.Remove(tmpOut)
		}
	}()

	args := BuildArgs(inputMP4, tmpOut, preset)
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	configureCmd(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return fmt.Errorf("ffmpeg 转码 GIF 失败: %s", detail)
		}
		return fmt.Errorf("ffmpeg 转码 GIF 失败: %w", err)
	}

	if err := os.Rename(tmpOut, outputGIF); err != nil {
		return fmt.Errorf("保存 GIF 文件失败: %w", err)
	}
	return nil
}

// InstallHint returns a platform-appropriate hint for installing optional ffmpeg.
func InstallHint() string {
	switch runtime.GOOS {
	case "windows":
		return "winget install Gyan.FFmpeg"
	case "darwin":
		return "brew install ffmpeg"
	default:
		return "sudo apt install ffmpeg"
	}
}
