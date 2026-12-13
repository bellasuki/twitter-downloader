package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/config"
	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

type mockResolver struct {
	tweets map[string]*twitter.Tweet
}

func (m *mockResolver) ResolveRef(_ context.Context, ref twitter.TweetRef) (*twitter.Tweet, error) {
	if tw, ok := m.tweets[ref.TweetID]; ok {
		return tw, nil
	}
	return nil, errors.New("推文不存在或已被删除（HTTP 404）")
}

type noopGIFConverter struct{}

func (noopGIFConverter) Available() bool { return true }
func (noopGIFConverter) Convert(_ context.Context, inputMP4, outputGIF string, _ gifconv.Preset) error {
	if _, err := os.Stat(inputMP4); err != nil {
		return err
	}
	return os.WriteFile(outputGIF, []byte("GIF89a-test"), 0o644)
}

func makeTestThumbnail(t *testing.T) ui.ImageSource {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 62))
	for y := 0; y < 62; y++ {
		for x := 0; x < 96; x++ {
			img.Set(x, y, color.RGBA{R: uint8(30 + x*2), G: uint8(80 + y*2), B: 185, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func pumpUntil(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition not satisfied within %s; texts=%q", timeout, tt.Texts())
}

func TestNativeUIEndToEndFlow(t *testing.T) {
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video1080.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(bytes.Repeat([]byte("V"), 4096))
		case "/clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(bytes.Repeat([]byte("G"), 2048))
		case "/photo.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(bytes.Repeat([]byte("P"), 1024))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaSrv.Close()

	sampleThumb := makeTestThumbnail(t)
	outDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	resolver := &mockResolver{
		tweets: map[string]*twitter.Tweet{
			"2121602376532742611": {
				ID:     "2121602376532742611",
				URL:    "https://x.com/SpaceX/status/2121602376532742611",
				Source: "FxTwitter",
				Author: twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
				Text:   "Starship orbital flight view with reaction GIF",
				Media: []twitter.MediaItem{
					{
						ID:           "vid1",
						TweetID:      "2121602376532742611",
						AuthorHandle: "SpaceX",
						Index:        1,
						Type:         twitter.MediaVideo,
						ThumbnailURL: "https://pbs.twimg.com/thumb/1.jpg",
						Width:        1920,
						Height:       1080,
						DurationSec:  42,
						Variants: []twitter.Variant{
							{
								URL:       mediaSrv.URL + "/video1080.mp4",
								Container: "mp4",
								Width:     1920,
								Height:    1080,
								Bitrate:   10368000,
								Label:     "1080p (1920×1080) · 10.4 Mbps",
							},
							{
								URL:       mediaSrv.URL + "/video720.mp4",
								Container: "mp4",
								Width:     1280,
								Height:    720,
								Bitrate:   2176000,
								Label:     "720p (1280×720) · 2.2 Mbps",
							},
						},
					},
					{
						ID:           "gif1",
						TweetID:      "2121602376532742611",
						AuthorHandle: "SpaceX",
						Index:        2,
						Type:         twitter.MediaGIF,
						ThumbnailURL: "https://pbs.twimg.com/thumb/2.jpg",
						Width:        480,
						Height:       270,
						Variants: []twitter.Variant{
							{
								URL:       mediaSrv.URL + "/clip.mp4",
								Container: "mp4",
								Width:     480,
								Height:    270,
								Label:     "原画 MP4 (480×270)",
							},
						},
					},
				},
				QuotedTweet: &twitter.Tweet{
					ID:     "2105698284354367897",
					Author: twitter.Author{Name: "NASA", ScreenName: "NASA"},
					Media: []twitter.MediaItem{
						{
							ID:           "ph1",
							TweetID:      "2105698284354367897",
							AuthorHandle: "NASA",
							Index:        1,
							Type:         twitter.MediaPhoto,
							ThumbnailURL: "https://pbs.twimg.com/thumb/3.jpg",
							Width:        2048,
							Height:       1152,
							Variants: []twitter.Variant{
								{
									URL:       mediaSrv.URL + "/photo.jpg",
									Container: "jpg",
									Width:     2048,
									Height:    1152,
									Label:     "原图 (2048×1152)",
								},
							},
						},
					},
				},
			},
		},
	}

	dlMgr := downloader.NewManager(
		downloader.WithAllowInsecureHTTP(true),
		downloader.WithGIFConverter(noopGIFConverter{}),
		downloader.WithConcurrency(2),
	)

	var notifiedTitle string
	application := New(Options{
		Resolver:    resolver,
		Downloader:  dlMgr,
		ConfigStore: config.NewStore(cfgPath),
		GIFConverter: &gifconv.Converter{
			FFmpegPath: gifconv.FindFFmpeg(""),
		},
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return sampleThumb, nil
		},
		OutputDir: outDir,
		Platform: PlatformHooks{
			SupportsFolder: true,
			OpenPath:       func(string) error { return nil },
			ShowInFolder:   func(string) {},
			Notify: func(title, _ string) {
				notifiedTitle = title
			},
		},
	})
	application.FFmpegAvailable.Set(true)
	application.DefaultGIFMode.Set(GIFModeGIF)

	tt := ui.NewTester(application.View, 1120, 760)
	defer tt.Close()

	if !tt.HasText("等待解析推文链接") || !tt.HasText("下载队列为空") {
		t.Fatalf("missing initial empty-state texts: %q", tt.Texts())
	}

	// Open settings dialog, test proxy configuration & persistence, then close.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("应用设置（Windows / 网络 / 转码）") {
		t.Fatalf("settings dialog did not open: %q", tt.Texts())
	}
	application.ProxyModeLabel.Set(netutil.ProxyCustom.DisplayLabel())
	application.ProxyCustomURL.Set("http://127.0.0.1:7890")
	tt.Frame()
	if err := tt.Click("应用代理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if mode, raw := application.proxyRouter.Settings(); mode != netutil.ProxyCustom || raw != "http://127.0.0.1:7890" {
		t.Fatalf("proxy router not updated: mode=%s raw=%q", mode, raw)
	}
	// Dump settings screenshot if requested.
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "desktop-settings.png"))
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Verify config persisted to disk.
	savedCfg, err := config.NewStore(cfgPath).Load()
	if err != nil || savedCfg.ProxyMode != "custom" || savedCfg.ProxyURL != "http://127.0.0.1:7890" {
		t.Fatalf("persisted config mismatch: cfg=%+v err=%v", savedCfg, err)
	}

	// Paste a valid link and an invalid/404 link via clipboard.
	tt.SetClipboard("https://x.com/SpaceX/status/2121602376532742611\nhttps://x.com/missing/status/9999999999999999999")
	if err := tt.Click("剪贴板粘贴"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.Parsing.Peek() && len(application.Tweets.Peek()) == 1 && len(application.ParseFailures.Peek()) == 1
	})

	if !tt.HasText("SpaceX") || !tt.HasText("引用 @NASA") || !tt.HasText("解析失败") {
		t.Fatalf("expected parsed tweet, quote badge, and failure banner; texts=%q", tt.Texts())
	}

	// Copy first direct URL to clipboard.
	if err := tt.Click("复制直链"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(tt.Clipboard(), "/video1080.mp4") {
		t.Errorf("clipboard after copy = %q, want suffix /video1080.mp4", tt.Clipboard())
	}

	// Dismiss the error banner and enqueue all visible media.
	if err := tt.Click("忽略"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.Click("全部下载"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		rows := application.QueueRows.Peek()
		if len(rows) != 3 {
			return false
		}
		for _, r := range rows {
			if r.Status.Peek() != downloader.StatusDone {
				return false
			}
		}
		return true
	})

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 downloaded files in %s, got %d", outDir, len(entries))
	}
	if notifiedTitle != "下载完成" {
		t.Errorf("expected completion notification, got %q", notifiedTitle)
	}

	// Test Android / mobile compact viewport responsiveness (390x844).
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "desktop-main.png"))
	}

	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("X 视频/GIF 下载器") || !tt.HasText("已解析媒体") || !tt.HasText("下载队列") {
		t.Fatalf("mobile compact layout did not activate: texts=%q", tt.Texts())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "mobile-parsed.png"))
	}
	if err := tt.Click("下载队列"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "mobile-queue.png"))
	}

	// Switch back to desktop width and clear finished queue.
	tt.Resize(1120, 760)
	tt.Frame()
	if err := tt.Click("清除已完成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(application.QueueRows.Peek()) != 0 {
		t.Errorf("expected queue empty after ClearFinishedJobs, got %d", len(application.QueueRows.Peek()))
	}

	// Verify MyGo reactive hygiene: zero untracked signal reads and zero static effects.
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings (untracked): %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func saveScreenshot(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
