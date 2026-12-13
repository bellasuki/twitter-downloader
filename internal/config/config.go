package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Settings stores persistent user preferences across desktop (Windows) and mobile (Android) runs.
type Settings struct {
	OutputDir      string `json:"output_dir"`
	ProxyMode      string `json:"proxy_mode"`
	ProxyURL       string `json:"proxy_url"`
	GIFEngine      string `json:"gif_engine"`
	FFmpegPath     string `json:"ffmpeg_path"`
	DefaultQuality string `json:"default_quality"`
	DefaultGIFMode string `json:"default_gif_mode"`
	GIFPreset      string `json:"gif_preset"`
	IncludeQuote   bool   `json:"include_quote"`
	Concurrency    string `json:"concurrency"`
	ClipboardWatch bool   `json:"clipboard_watch"`
	ThemeMode      int    `json:"theme_mode"`
	AuthScreenName string `json:"auth_screen_name,omitempty"`
}

// Defaults returns fresh initial preferences.
func Defaults() Settings {
	return Settings{
		ProxyMode:      "system",
		GIFEngine:      "auto",
		DefaultQuality: "最高画质",
		DefaultGIFMode: "GIF → .gif",
		GIFPreset:      "均衡 (15fps · 480p)",
		IncludeQuote:   true,
		Concurrency:    "3 并发",
		ClipboardWatch: false,
		ThemeMode:      2, // Sleek Obsidian Dark default; user can switch to Light or System anytime.
	}
}

// Store persists Settings to a JSON file on disk atomically.
type Store struct {
	path string
}

// NewStore creates a Store backed by path. If path is empty, Load/Save become safe no-ops.
func NewStore(path string) *Store {
	return &Store{path: strings.TrimSpace(path)}
}

// DefaultPath resolves a fallback config.json path under os.UserConfigDir().
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "Twitter Downloader", "config.json")
}

// Path returns the configured file path.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads saved settings merged over Defaults. Missing or malformed files fall back cleanly.
func (s *Store) Load() (Settings, error) {
	cfg := Defaults()
	if s == nil || s.path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Defaults(), err
	}
	if cfg.ProxyMode == "" {
		cfg.ProxyMode = "system"
	}
	if cfg.DefaultQuality == "" {
		cfg.DefaultQuality = "最高画质"
	}
	if cfg.Concurrency == "" {
		cfg.Concurrency = "3 并发"
	}
	if cfg.ThemeMode < 0 || cfg.ThemeMode > 2 {
		cfg.ThemeMode = 0
	}
	return cfg, nil
}

// Save writes cfg to disk atomically via a temporary file rename.
func (s *Store) Save(cfg Settings) error {
	if s == nil || s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
