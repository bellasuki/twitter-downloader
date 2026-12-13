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

// ErrFFmpegNotFound is returned when ffmpeg cannot be located on the system.
var ErrFFmpegNotFound = errors.New("未找到 ffmpeg，请先安装 ffmpeg、在设置中指定 ffmpeg.exe 路径，或选择保存原始 MP4")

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
type Converter struct {
	mu         sync.RWMutex
	FFmpegPath string
}

// NewConverter creates a Converter using an auto-detected ffmpeg binary (if available).
func NewConverter() *Converter {
	return &Converter{
		FFmpegPath: FindFFmpeg(""),
	}
}

// SetCustomPath updates the preferred ffmpeg executable path (or clears it to re-run auto-detection)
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

// Available reports whether a usable ffmpeg binary is configured or found on the system.
func (c *Converter) Available() bool {
	return c.resolvePath() != ""
}

// Path returns the resolved ffmpeg executable path, or "" if unavailable.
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

// FindFFmpeg locates ffmpeg via customPath, beside the running executable (Windows portable mode),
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

	// Check beside the running executable first (ideal for Windows portable zip bundling).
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
			// Also scan WinGet Gyan.FFmpeg package directory if shim wasn't added to PATH yet.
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

// BuildArgs constructs the ffmpeg command arguments for high-quality palette-optimized GIF output.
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

// Convert transcodes inputMP4 into an animated GIF at outputGIF atomically via a temporary file.
func (c *Converter) Convert(ctx context.Context, inputMP4, outputGIF string, preset Preset) error {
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

// InstallHint returns a platform-appropriate hint for installing ffmpeg.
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
