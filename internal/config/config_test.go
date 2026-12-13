package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreSaveAndLoadRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	store := NewStore(path)

	// Missing file returns clean defaults.
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing file failed: %v", err)
	}
	if cfg.ProxyMode != "system" || !cfg.IncludeQuote || cfg.GIFEngine != "auto" || cfg.ThemeMode != 2 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	want := Settings{
		OutputDir:      `C:\Users\Demo\Downloads\X-Downloads`,
		ProxyMode:      "custom",
		ProxyURL:       "socks5://127.0.0.1:10808",
		GIFEngine:      "native",
		FFmpegPath:     `C:\ffmpeg\bin\ffmpeg.exe`,
		DefaultQuality: "1080p",
		DefaultGIFMode: "GIF → .gif",
		GIFPreset:      "高画质 (20fps · 720p)",
		IncludeQuote:   false,
		Concurrency:    "5 并发",
		ClipboardWatch: true,
		ThemeMode:      1,
	}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load saved failed: %v", err)
	}
	if got != want {
		t.Fatalf("roundtrip mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestStoreCorruptedFileFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	cfg, err := store.Load()
	if err == nil {
		t.Fatal("expected error for corrupted JSON")
	}
	if cfg.ProxyMode != "system" {
		t.Fatalf("expected fallback defaults, got %+v", cfg)
	}
}
