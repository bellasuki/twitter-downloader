package config

import (
	"os"
	"path/filepath"
	"sync"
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

func TestStoreConcurrentSaveAndOutputDirTrim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "concurrent", "config.json")
	store := NewStore(path)
	wantDir := filepath.Join(t.TempDir(), "CustomSaveDir")

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			s := Defaults()
			s.OutputDir = "  " + wantDir + "  "
			if err := store.Save(s); err != nil {
				errs <- err
				return
			}
			got, err := store.Load()
			if err != nil {
				errs <- err
				return
			}
			if got.OutputDir != wantDir {
				errs <- os.ErrInvalid
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Save/Load failed: %v", err)
	}

	final, err := store.Load()
	if err != nil {
		t.Fatalf("final Load failed: %v", err)
	}
	if final.OutputDir != wantDir {
		t.Fatalf("final OutputDir = %q, want %q", final.OutputDir, wantDir)
	}
}
