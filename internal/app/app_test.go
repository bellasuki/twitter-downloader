package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"twitter-downloader/internal/config"
	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

type mockResolver struct {
	tweets map[string]*twitter.Tweet
	calls  atomic.Int64
}

func (m *mockResolver) ResolveRef(_ context.Context, ref twitter.TweetRef) (*twitter.Tweet, error) {
	m.calls.Add(1)
	if tw, ok := m.tweets[ref.TweetID]; ok {
		return tw, nil
	}
	return nil, errors.New("推文不存在或已被删除（HTTP 404）")
}

type mockAccountFetcher struct {
	pages map[string]*twitter.AccountMediaPage
	calls atomic.Int64
}

func (m *mockAccountFetcher) FetchAccountMedia(_ context.Context, handle, cursor string, _ int) (*twitter.AccountMediaPage, error) {
	m.calls.Add(1)
	key := strings.ToLower(handle) + "|" + cursor
	if page, ok := m.pages[key]; ok {
		return page, nil
	}
	return nil, errors.New("未找到账号或暂无公开媒体")
}

type noopGIFConverter struct{}

func (noopGIFConverter) Available() bool { return true }
func (noopGIFConverter) Convert(_ context.Context, inputMP4, outputGIF string, _ gifconv.Preset) error {
	if _, err := os.Stat(inputMP4); err != nil {
		return err
	}
	return os.WriteFile(outputGIF, []byte("GIF89a-test"), 0o644)
}

func makeTestThumbnail(t *testing.T, rBase, gBase, bBase uint8) ui.ImageSource {
	t.Helper()
	const w, h = 320, 180
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			rr := uint8(min(255, int(rBase)+(x*90)/w))
			gg := uint8(min(255, int(gBase)+(y*85)/h))
			bb := uint8(min(255, int(bBase)+((x+y)*60)/(w+h)))
			// Add a subtle horizon ring so the thumbnail looks cinematic in screenshots.
			dx := x - w/2
			dy := y - h/2
			if dx*dx+dy*dy < 1600 && dx*dx+dy*dy > 1100 {
				rr = uint8(min(255, int(rr)+50))
				gg = uint8(min(255, int(gg)+55))
				bb = uint8(min(255, int(bb)+70))
			}
			img.Set(x, y, color.RGBA{R: rr, G: gg, B: bb, A: 255})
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

	thumbSpace := makeTestThumbnail(t, 20, 52, 130)
	thumbSunset := makeTestThumbnail(t, 120, 48, 110)
	thumbOcean := makeTestThumbnail(t, 18, 95, 140)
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
		LoadThumbnail: func(_ context.Context, rawURL string) (ui.ImageSource, error) {
			switch {
			case strings.Contains(rawURL, "2.jpg"):
				return thumbSunset, nil
			case strings.Contains(rawURL, "3.jpg"):
				return thumbOcean, nil
			default:
				return thumbSpace, nil
			}
		},
		OpenVideo: func(string) (*ui.VideoPlayer, error) {
			return nil, video.ErrUnsupported
		},
		OutputDir: outDir,
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
			OpenPath:       func(string) error { return nil },
			ShowInFolder:   func(string) {},
			MinimizeWindow: func() {},
			ToggleMaximize: func() bool { return false },
			CloseWindow:    func() {},
			Notify: func(title, _ string) {
				notifiedTitle = title
			},
		},
	})
	application.GIFReady.Set(true)
	application.GIFEngineStatus.Set("原生免 ffmpeg")
	application.DefaultGIFMode.Set(GIFModeGIF)

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	if !tt.HasText("XFlow") || !tt.HasText("等待解析推文链接") || !tt.HasText("下载队列为空") {
		t.Fatalf("missing initial empty-state texts: %q", tt.Texts())
	}

	// Open settings dialog, verify zero-ffmpeg section, test proxy configuration & persistence.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("应用设置") || !tt.HasText("GIF 转码引擎（免 ffmpeg）") {
		t.Fatalf("settings dialog missing expected sections: %q", tt.Texts())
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
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-settings.png"))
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

	// Dump desktop dark and light screenshots for visual verification.
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-links-dark.png"))
		application.DarkMode.Set(1)
		tt.Frame()
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-links-light.png"))
		application.DarkMode.Set(2)
		tt.Frame()
	}

	// Verify mobile / Android compact viewport (390x844).
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("XFlow") || !tt.HasText("链接解析") || !tt.HasText("账号抓取") || !tt.HasText("下载队列") {
		t.Fatalf("mobile compact layout did not activate: texts=%q", tt.Texts())
	}

	// Switch back to desktop width and clear finished queue.
	tt.Resize(1180, 780)
	tt.Frame()
	if err := tt.Click("清除已完成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(application.QueueRows.Peek()) != 0 {
		t.Errorf("expected queue empty after ClearFinishedJobs, got %d", len(application.QueueRows.Peek()))
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings (untracked): %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestAccountExplorerFilterBatchAndPreview(t *testing.T) {
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(bytes.Repeat([]byte("M"), 3072))
	}))
	defer mediaSrv.Close()

	thumb1 := makeTestThumbnail(t, 28, 72, 165)
	thumb2 := makeTestThumbnail(t, 145, 58, 92)
	thumb3 := makeTestThumbnail(t, 24, 128, 124)
	thumb4 := makeTestThumbnail(t, 82, 54, 156)
	avatar := makeTestThumbnail(t, 29, 120, 220)

	profile := &twitter.AccountProfile{
		Name:        "SpaceX",
		ScreenName:  "SpaceX",
		Description: "SpaceX designs, manufactures and launches the world's most advanced rockets and spacecraft",
		AvatarURL:   "https://pbs.twimg.com/avatar/spacex.jpg",
		Followers:   41858000,
		MediaCount:  4820,
		Verified:    true,
	}

	fetcher := &mockAccountFetcher{
		pages: map[string]*twitter.AccountMediaPage{
			"spacex|": {
				Profile:    profile,
				NextCursor: "cursor-page-2",
				Tweets: []*twitter.Tweet{
					{
						ID:               "1001",
						Author:           twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
						Text:             "Starship Flight 9 booster catch in 1080p slow motion",
						CreatedTimestamp: 1765500000,
						Likes:            182400,
						Views:            9400000,
						Media: []twitter.MediaItem{
							{
								ID:           "acc-vid-1",
								TweetID:      "1001",
								AuthorHandle: "SpaceX",
								Index:        1,
								Type:         twitter.MediaVideo,
								ThumbnailURL: "https://pbs.twimg.com/acc/1.jpg",
								Width:        1920,
								Height:       1080,
								DurationSec:  68,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/starship1080.mp4", Container: "mp4", Width: 1920, Height: 1080, Bitrate: 9200000, Label: "1080p (1920×1080)"},
									{URL: mediaSrv.URL + "/starship720.mp4", Container: "mp4", Width: 1280, Height: 720, Bitrate: 2400000, Label: "720p (1280×720)"},
								},
							},
						},
					},
					{
						ID:               "1002",
						Author:           twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
						Text:             "Falcon 9 ignition loop GIF",
						CreatedTimestamp: 1765400000,
						Likes:            64500,
						Views:            2100000,
						Media: []twitter.MediaItem{
							{
								ID:           "acc-gif-1",
								TweetID:      "1002",
								AuthorHandle: "SpaceX",
								Index:        1,
								Type:         twitter.MediaGIF,
								ThumbnailURL: "https://pbs.twimg.com/acc/2.jpg",
								Width:        640,
								Height:       360,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/falcon-gif.mp4", Container: "mp4", Width: 640, Height: 360, Label: "原画 MP4 (640×360)"},
								},
							},
						},
					},
					{
						ID:               "1003",
						Author:           twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
						Text:             "Starbase sunrise launchpad view",
						CreatedTimestamp: 1765300000,
						Likes:            95200,
						Views:            3800000,
						Media: []twitter.MediaItem{
							{
								ID:           "acc-photo-1",
								TweetID:      "1003",
								AuthorHandle: "SpaceX",
								Index:        1,
								Type:         twitter.MediaPhoto,
								ThumbnailURL: "https://pbs.twimg.com/acc/3.jpg",
								Width:        2048,
								Height:       1365,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/starbase.jpg", Container: "jpg", Width: 2048, Height: 1365, Label: "原图 (2048×1365)"},
								},
							},
						},
					},
					{
						ID:               "1004",
						Author:           twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
						Text:             "Quick Dragon docking clip under 30 seconds",
						CreatedTimestamp: 1765200000,
						Likes:            42100,
						Views:            1650000,
						Media: []twitter.MediaItem{
							{
								ID:           "acc-vid-2",
								TweetID:      "1004",
								AuthorHandle: "SpaceX",
								Index:        1,
								Type:         twitter.MediaVideo,
								ThumbnailURL: "https://pbs.twimg.com/acc/4.jpg",
								Width:        1280,
								Height:       720,
								DurationSec:  18,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/dragon720.mp4", Container: "mp4", Width: 1280, Height: 720, Bitrate: 2800000, Label: "720p (1280×720)"},
								},
							},
						},
					},
				},
			},
			"spacex|cursor-page-2": {
				Profile:    profile,
				NextCursor: "",
				Tweets: []*twitter.Tweet{
					{
						ID:               "1005",
						Author:           twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
						Text:             "Full Starship webcast replay over 3 minutes",
						CreatedTimestamp: 1765100000,
						Likes:            240000,
						Views:            12500000,
						Media: []twitter.MediaItem{
							{
								ID:           "acc-vid-3",
								TweetID:      "1005",
								AuthorHandle: "SpaceX",
								Index:        1,
								Type:         twitter.MediaVideo,
								ThumbnailURL: "https://pbs.twimg.com/acc/1.jpg",
								Width:        1920,
								Height:       1080,
								DurationSec:  215,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/webcast1080.mp4", Container: "mp4", Width: 1920, Height: 1080, Bitrate: 8500000, Label: "1080p (1920×1080)"},
								},
							},
						},
					},
				},
			},
		},
	}

	outDir := t.TempDir()
	dlMgr := downloader.NewManager(
		downloader.WithAllowInsecureHTTP(true),
		downloader.WithGIFConverter(noopGIFConverter{}),
		downloader.WithConcurrency(2),
	)

	application := New(Options{
		AccountFetcher: fetcher,
		Downloader:     dlMgr,
		OutputDir:      outDir,
		LoadThumbnail: func(_ context.Context, rawURL string) (ui.ImageSource, error) {
			switch {
			case strings.Contains(rawURL, "avatar"):
				return avatar, nil
			case strings.Contains(rawURL, "/2.jpg"):
				return thumb2, nil
			case strings.Contains(rawURL, "/3.jpg"):
				return thumb3, nil
			case strings.Contains(rawURL, "/4.jpg"):
				return thumb4, nil
			default:
				return thumb1, nil
			}
		},
		OpenVideo: func(string) (*ui.VideoPlayer, error) {
			return nil, video.ErrUnsupported
		},
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
			MinimizeWindow: func() {},
			ToggleMaximize: func() bool { return false },
			CloseWindow:    func() {},
		},
	})
	application.GIFReady.Set(true)
	application.GIFEngineStatus.Set("原生免 ffmpeg")

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	// Switch to Account Explorer tab and fetch @SpaceX via quick chip.
	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("@SpaceX"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == 4 && application.AccountAvatar.Peek() != nil
	})
	// Wait briefly for thumbnails to land on the UI thread.
	pumpUntil(t, tt, 3*time.Second, func() bool {
		for _, r := range application.AccountRows.Peek() {
			if r.Thumb.Peek() == nil {
				return false
			}
		}
		return true
	})

	if !tt.HasText("SpaceX") || !tt.HasText("@SpaceX") || !tt.HasText("已认证") || !tt.HasText("加载更多") {
		t.Fatalf("missing profile or pagination UI: texts=%q", tt.Texts())
	}

	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-account-dark.png"))
		tt.Scroll(ui.Point{X: 590, Y: 550}, 0, 500)
		tt.Frame()
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-account-bottom.png"))
	}

	// Test cursor pagination ("加载更多").
	if err := tt.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.AccountMoreBusy.Peek() && len(application.AccountRows.Peek()) == 5
	})

	// Test multi-dimensional filtering: type = Video + resolution >= 1080p + keyword "Starship".
	application.AccountTypeFlt.Set(FilterVideo)
	application.AccountResFlt.Set(ResFilter1080)
	application.AccountKeyword.Set("Starship")
	application.AccountSort.Set(SortLikes)
	tt.Frame()

	gotFiltered := application.FilteredAccountRowsPeek()
	if len(gotFiltered) != 2 {
		t.Fatalf("expected 2 filtered 1080p Starship videos, got %d", len(gotFiltered))
	}
	if gotFiltered[0].Item.TweetID != "1005" {
		t.Errorf("expected SortLikes to rank tweet 1005 first, got %s", gotFiltered[0].Item.TweetID)
	}

	// Open in-app preview modal on the top card and capture screenshot.
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !application.PreviewOpen.Peek() || !tt.HasText("媒体预览") {
		t.Fatalf("preview dialog did not open: texts=%q", tt.Texts())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-desktop-preview.png"))
	}
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if application.PreviewOpen.Peek() {
		t.Fatalf("preview dialog did not close")
	}

	// Batch select filtered items and trigger batch download.
	if err := tt.Click("全选当前"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("批量下载已选"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		rows := application.QueueRows.Peek()
		if len(rows) != 2 {
			return false
		}
		for _, r := range rows {
			if r.Status.Peek() != downloader.StatusDone {
				return false
			}
		}
		return true
	})

	// Also capture compact Android / mobile account explorer screenshot.
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		application.AccountKeyword.Set("")
		application.AccountResFlt.Set(ResFilterAll)
		application.AccountTypeFlt.Set(FilterAll)
		tt.Resize(390, 844)
		tt.Frame()
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v2-mobile-account.png"))
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings (untracked): %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

type mockAuthService struct {
	available   bool
	loggedIn    bool
	screenName  string
	openCalls   int
	logoutCalls int
	openedURL   string
	mediaPage   *twitter.AccountMediaPage
	pages       map[string]*twitter.AccountMediaPage
	pageErrs    map[string]error
	authTweet   *twitter.Tweet
	tweetErr    error
}

func (m *mockAuthService) Available() bool { return m.available }
func (m *mockAuthService) CheckSession(context.Context) (AuthState, error) {
	return AuthState{LoggedIn: m.loggedIn, ScreenName: m.screenName}, nil
}
func (m *mockAuthService) OpenLogin(onUpdate func(AuthState)) error {
	m.openCalls++
	m.loggedIn = true
	if m.screenName == "" {
		m.screenName = "demo_user"
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		onUpdate(AuthState{LoggedIn: true, ScreenName: m.screenName})
	}()
	return nil
}
func (m *mockAuthService) OpenBrowserWindow() error {
	m.openedURL = "https://x.com/home"
	return nil
}
func (m *mockAuthService) OpenBrowserURL(targetURL string) error {
	m.openedURL = targetURL
	return nil
}
func (m *mockAuthService) ImportCookies(_ context.Context, _, _ string) (AuthState, error) {
	m.loggedIn = true
	return AuthState{LoggedIn: true, ScreenName: m.screenName}, nil
}
func (m *mockAuthService) Logout(context.Context) error {
	m.logoutCalls++
	m.loggedIn = false
	return nil
}
func (m *mockAuthService) SyncProxy() error { return nil }
func (m *mockAuthService) FetchAccountMedia(_ context.Context, _, cursor string, _ int) (*twitter.AccountMediaPage, error) {
	if !m.loggedIn {
		return nil, ErrAuthExpired
	}
	if m.pageErrs != nil {
		if err, ok := m.pageErrs[cursor]; ok && err != nil {
			return nil, err
		}
	}
	if m.pages != nil {
		if p, ok := m.pages[cursor]; ok {
			return p, nil
		}
	}
	return m.mediaPage, nil
}
func (m *mockAuthService) ResolveTweet(_ context.Context, _ twitter.TweetRef) (*twitter.Tweet, error) {
	if !m.loggedIn {
		return nil, ErrAuthExpired
	}
	if m.tweetErr != nil {
		return nil, m.tweetErr
	}
	return m.authTweet, nil
}
func (m *mockAuthService) Close() {}

func TestOneClickLoginModeFlow(t *testing.T) {
	thumb := makeTestThumbnail(t, 40, 88, 175)
	authSvc := &mockAuthService{
		available:  true,
		screenName: "bella_x",
		mediaPage: &twitter.AccountMediaPage{
			Profile: &twitter.AccountProfile{
				Name:       "Sensitive Creator",
				ScreenName: "yuumeilyn",
				Followers:  1190000,
				MediaCount: 391,
				Verified:   true,
			},
			NextCursor: "wv|yuumeilyn|1",
			Tweets: []*twitter.Tweet{
				{
					ID:     "7701",
					Source: "X 登录态",
					Author: twitter.Author{Name: "Sensitive Creator", ScreenName: "yuumeilyn"},
					Text:   "Age-restricted video unlocked via X login mode",
					Likes:  12400,
					Views:  580000,
					Media: []twitter.MediaItem{
						{
							ID:           "m7701",
							TweetID:      "7701",
							AuthorHandle: "yuumeilyn",
							Index:        1,
							Type:         twitter.MediaVideo,
							ThumbnailURL: "https://pbs.twimg.com/thumb/7701.jpg",
							Width:        1080,
							Height:       1920,
							DurationSec:  14,
							Variants: []twitter.Variant{
								{URL: "https://video.twimg.com/ext_tw_video/7701/pu/vid/avc1/720x1280/a.mp4", Container: "mp4", Width: 720, Height: 1280, Bitrate: 2176000, Label: "720p (720×1280) · 2.2 Mbps"},
							},
						},
					},
				},
			},
		},
		authTweet: &twitter.Tweet{
			ID:     "2132110005495316753",
			Source: "X 登录态",
			Author: twitter.Author{Name: "Private Author", ScreenName: "priv"},
			Text:   "Protected tweet video",
			Media: []twitter.MediaItem{
				{
					ID:           "m8801",
					TweetID:      "2132110005495316753",
					AuthorHandle: "priv",
					Index:        1,
					Type:         twitter.MediaVideo,
					Width:        1280,
					Height:       720,
					Variants: []twitter.Variant{
						{URL: "https://video.twimg.com/ext_tw_video/2132110005495316753/pu/vid/avc1/1280x720/a.mp4", Container: "mp4", Width: 1280, Height: 720, Bitrate: 2176000, Label: "720p (1280×720) · 2.2 Mbps"},
					},
				},
			},
		},
	}

	guestResolver := &mockResolver{tweets: map[string]*twitter.Tweet{}}
	guestFetcher := &mockAccountFetcher{pages: map[string]*twitter.AccountMediaPage{}}

	application := New(Options{
		Resolver:       guestResolver,
		AccountFetcher: guestFetcher,
		AuthService:    authSvc,
		OutputDir:      t.TempDir(),
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return thumb, nil
		},
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
			MinimizeWindow: func() {},
			ToggleMaximize: func() bool { return false },
			CloseWindow:    func() {},
		},
	})

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	// 1. Foolproof 1-click login: clicking top-bar "X 账号登录" immediately opens native login window.
	if !tt.HasText("登录 X") {
		t.Fatalf("expected 登录 X button before login, got %q", tt.Texts())
	}
	if err := tt.Click("X 账号登录"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return application.AuthLoggedIn.Peek() && application.AuthScreenName.Peek() == "bella_x"
	})
	if authSvc.openCalls != 1 || !tt.HasText("@bella_x") {
		t.Fatalf("expected 1-click login to complete and show @bella_x; openCalls=%d texts=%q", authSvc.openCalls, tt.Texts())
	}

	// 2. Link parser strictly routes through authenticated ResolveTweet (zero guest resolver calls).
	application.InputText.Set("https://x.com/priv/status/2132110005495316753")
	tt.Frame()
	if err := tt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.Parsing.Peek() && len(application.Tweets.Peek()) == 1
	})
	if !tt.HasText("X 登录态") {
		t.Fatalf("expected authenticated tweet source pill, got %q", tt.Texts())
	}
	if guestResolver.calls.Load() != 0 {
		t.Fatalf("logged-in link parsing must never call guest resolver; got %d calls", guestResolver.calls.Load())
	}

	// 3. Account Explorer strictly routes through AuthService (zero guest fetcher calls).
	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.AccountInput.Set("@yuumeilyn")
	tt.Frame()
	if err := tt.Click("抓取媒体"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == 1
	})
	if !tt.HasText("已强制使用登录态抓取") || !tt.HasText("Sensitive Creator") {
		t.Fatalf("expected logged-in account explorer results, got %q", tt.Texts())
	}
	if guestFetcher.calls.Load() != 0 {
		t.Fatalf("logged-in account scraping must never call guest fetcher; got %d calls", guestFetcher.calls.Load())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v21-desktop-account-logged-in.png"))
	}

	// 4. Clicking logged-in @bella_x button opens clean account management dialog; Logout resets state.
	if err := tt.Click("X 账号登录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !application.AuthDialogOpen.Peek() || !tt.HasText("当前已登录 @bella_x") {
		t.Fatalf("expected auth management dialog to open, got %q", tt.Texts())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v21-auth-dialog-logged-in.png"))
	}
	if err := tt.Click("退出登录"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AuthLoggedIn.Peek()
	})
	if authSvc.logoutCalls != 1 || !tt.HasText("登录 X") {
		t.Fatalf("expected clean logout back to 登录 X, logoutCalls=%d texts=%q", authSvc.logoutCalls, tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestThumbnailURLForCardAndScaledDecoding(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "https://pbs.twimg.com/media/GhXyZ1234.jpg?name=orig",
			want: "https://pbs.twimg.com/media/GhXyZ1234.jpg?name=small",
		},
		{
			in:   "https://pbs.twimg.com/media/GhXyZ1234?format=png&name=4096x4096",
			want: "https://pbs.twimg.com/media/GhXyZ1234?format=png&name=small",
		},
		{
			in:   "https://pbs.twimg.com/ext_tw_video_thumb/123456/pu/img/abc.jpg",
			want: "https://pbs.twimg.com/ext_tw_video_thumb/123456/pu/img/abc.jpg?name=small",
		},
		{
			in:   "https://example.com/media/photo.jpg?name=orig",
			want: "https://example.com/media/photo.jpg?name=orig",
		},
	}
	for _, tc := range cases {
		if got := thumbnailURLForCard(tc.in); got != tc.want {
			t.Errorf("thumbnailURLForCard(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Verify defaultThumbnailLoader scales a large 2400x1600 image down to maxSide=480 (480x320)
	// instead of holding an unscaled 15+ MB RGBA bitmap in RAM.
	big := image.NewRGBA(image.Rect(0, 0, 2400, 1600))
	for y := 0; y < 1600; y += 20 {
		for x := 0; x < 2400; x += 20 {
			big.Set(x, y, color.RGBA{R: 30, G: 140, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	loader := defaultThumbnailLoader(srv.Client(), 480)
	src, err := loader(context.Background(), srv.URL+"/huge.png")
	if err != nil {
		t.Fatalf("defaultThumbnailLoader failed: %v", err)
	}
	w, h := ui.ImageSize(src)
	if w > 480 || h > 480 || w == 0 || h == 0 {
		t.Fatalf("expected scaled bitmap <= 480px on both sides, got %.0fx%.0f", w, h)
	}
}

func TestAccountGridVirtualizationAnd500ItemMemoryBound(t *testing.T) {
	const totalItems = 500
	thumbA := makeTestThumbnail(t, 28, 72, 165)
	thumbB := makeTestThumbnail(t, 130, 52, 105)
	thumbC := makeTestThumbnail(t, 20, 122, 135)
	avatar := makeTestThumbnail(t, 29, 120, 220)

	tweets := make([]*twitter.Tweet, 0, totalItems)
	for i := 0; i < totalItems; i++ {
		id := fmt.Sprintf("%d", 2100000000000000000+int64(i))
		mType := twitter.MediaVideo
		variants := []twitter.Variant{
			{URL: fmt.Sprintf("https://video.twimg.com/v/%d/1080.mp4", i), Container: "mp4", Width: 1920, Height: 1080, Bitrate: 9200000, Label: "1080p (1920×1080) · 9.2 Mbps"},
			{URL: fmt.Sprintf("https://video.twimg.com/v/%d/720.mp4", i), Container: "mp4", Width: 1280, Height: 720, Bitrate: 2200000, Label: "720p (1280×720) · 2.2 Mbps"},
		}
		dur := float64(45 + (i % 90))
		switch i % 3 {
		case 1:
			mType = twitter.MediaGIF
			dur = 0
			variants = []twitter.Variant{
				{URL: fmt.Sprintf("https://video.twimg.com/g/%d.mp4", i), Container: "mp4", Width: 640, Height: 360, Label: "原画 MP4 (640×360)"},
			}
		case 2:
			mType = twitter.MediaPhoto
			dur = 0
			variants = []twitter.Variant{
				{URL: fmt.Sprintf("https://pbs.twimg.com/media/p%d.jpg?name=orig", i), Container: "jpg", Width: 4096, Height: 2730, Label: "原图 (4096×2730)"},
			}
		}
		tweets = append(tweets, &twitter.Tweet{
			ID:               id,
			Author:           twitter.Author{Name: "MegaCreator", ScreenName: "megacreator"},
			Text:             fmt.Sprintf("Media item #%03d — testing 500-item virtualized grid memory efficiency and smooth scrolling", i+1),
			CreatedTimestamp: 1765500000 - int64(i*60),
			Likes:            int64(1000 + i*17),
			Views:            int64(25000 + i*310),
			Media: []twitter.MediaItem{
				{
					ID:           fmt.Sprintf("m-%d", i),
					TweetID:      id,
					AuthorHandle: "megacreator",
					Index:        1,
					Type:         mType,
					ThumbnailURL: fmt.Sprintf("https://pbs.twimg.com/media/item%d.jpg?name=orig", i),
					Width:        variants[0].Width,
					Height:       variants[0].Height,
					DurationSec:  dur,
					Variants:     variants,
				},
			},
		})
	}

	fetcher := &mockAccountFetcher{
		pages: map[string]*twitter.AccountMediaPage{
			"megacreator|": {
				Profile: &twitter.AccountProfile{
					Name:        "MegaCreator",
					ScreenName:  "megacreator",
					Description: "High-volume creator with 500+ media items for virtualization benchmark",
					AvatarURL:   "https://pbs.twimg.com/avatar/mega.jpg",
					Followers:   285000,
					MediaCount:  1240,
					Verified:    true,
				},
				NextCursor: "cursor-next-500",
				Tweets:     tweets,
			},
		},
	}

	var thumbRequests atomic.Int64
	application := New(Options{
		AccountFetcher: fetcher,
		OutputDir:      t.TempDir(),
		LoadThumbnail: func(_ context.Context, rawURL string) (ui.ImageSource, error) {
			if strings.Contains(rawURL, "avatar") {
				return avatar, nil
			}
			n := thumbRequests.Add(1)
			switch n % 3 {
			case 1:
				return thumbA, nil
			case 2:
				return thumbB, nil
			default:
				return thumbC, nil
			}
		},
		OpenVideo: func(string) (*ui.VideoPlayer, error) {
			return nil, video.ErrUnsupported
		},
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
			MinimizeWindow: func() {},
			ToggleMaximize: func() bool { return false },
			CloseWindow:    func() {},
		},
	})

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.AccountInput.Set("@megacreator")
	tt.Frame()
	if err := tt.Click("抓取媒体"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == totalItems
	})
	// Let visible viewport thumbnails finish landing on the UI thread.
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return thumbRequests.Load() >= 3 && application.AccountRows.Peek()[0].Thumb.Peek() != nil
	})
	for i := 0; i < 6; i++ {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}

	beforeScroll := thumbRequests.Load()
	if beforeScroll == 0 || beforeScroll >= 40 {
		t.Fatalf("expected virtualized GridView to load only visible+overscan cells out of %d, got %d thumbnail requests", totalItems, beforeScroll)
	}

	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v211-account-500-dark.png"))
		application.DarkMode.Set(1)
		tt.Frame()
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v211-account-500-light.png"))
		application.DarkMode.Set(2)
		tt.Frame()
	}

	// Scroll down several rows and confirm new cells load lazily on demand.
	for i := 0; i < 5; i++ {
		tt.Scroll(ui.Point{X: 590, Y: 540}, 0, 420)
		tt.Frame()
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return thumbRequests.Load() > beforeScroll
	})
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "v211-account-500-scrolled.png"))
	}
	afterScroll := thumbRequests.Load()
	if afterScroll >= 100 {
		t.Fatalf("expected lazy scroll to keep thumbnail requests bounded far below %d, got %d", totalItems, afterScroll)
	}

	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	const maxHeapBytes = 64 << 20
	if ms.HeapAlloc > maxHeapBytes {
		t.Fatalf("500-item virtualized grid HeapAlloc = %d MB, exceeds %d MB budget", ms.HeapAlloc>>20, maxHeapBytes>>20)
	}
	t.Logf("500-item grid verified: initial thumb loads=%d, after scroll=%d, HeapAlloc=%d MB", beforeScroll, afterScroll, ms.HeapAlloc>>20)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestAccountGridNetImageProductionPath(t *testing.T) {
	// Serve real PNG thumbnails from a local httptest server with LoadThumbnail == nil
	// to test the production netimage.Image + ProxyRouter + lazy preview poster & cleanup path.
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	for y := 0; y < 450; y++ {
		for x := 0; x < 800; x++ {
			img.Set(x, y, color.RGBA{R: uint8(30 + x/8), G: uint8(70 + y/4), B: 185, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var httpHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	const nItems = 60
	tweets := make([]*twitter.Tweet, 0, nItems)
	for i := 0; i < nItems; i++ {
		id := fmt.Sprintf("%d", 2200000000000000000+int64(i))
		tweets = append(tweets, &twitter.Tweet{
			ID:     id,
			Author: twitter.Author{Name: "NetImageUser", ScreenName: "netimguser"},
			Text:   fmt.Sprintf("Production netimage item %d", i+1),
			Media: []twitter.MediaItem{
				{
					ID:           fmt.Sprintf("ni-%d", i),
					TweetID:      id,
					AuthorHandle: "netimguser",
					Index:        1,
					Type:         twitter.MediaVideo,
					ThumbnailURL: fmt.Sprintf("%s/thumb-%d.png", srv.URL, i),
					Width:        1920,
					Height:       1080,
					DurationSec:  30,
					Variants: []twitter.Variant{
						{URL: fmt.Sprintf("%s/v-%d.mp4", srv.URL, i), Container: "mp4", Width: 1920, Height: 1080, Label: "1080p (1920×1080)"},
					},
				},
			},
		})
	}

	fetcher := &mockAccountFetcher{
		pages: map[string]*twitter.AccountMediaPage{
			"netimguser|": {
				Profile: &twitter.AccountProfile{Name: "NetImageUser", ScreenName: "netimguser"},
				Tweets:  tweets,
			},
		},
	}

	application := New(Options{
		AccountFetcher: fetcher,
		ProxyRouter:    netutil.NewProxyRouter(netutil.ProxyDirect, ""),
		OutputDir:      t.TempDir(),
		OpenVideo: func(string) (*ui.VideoPlayer, error) {
			return nil, video.ErrUnsupported
		},
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
		},
	})

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.AccountInput.Set("@netimguser")
	tt.Frame()
	if err := tt.Click("抓取媒体"); err != nil {
		t.Fatal(err)
	}

	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == nItems
	})
	pumpUntil(t, tt, 5*time.Second, func() bool {
		return httpHits.Load() >= 3
	})
	for i := 0; i < 6; i++ {
		tt.Frame()
		time.Sleep(20 * time.Millisecond)
	}

	hits := httpHits.Load()
	if hits >= 35 {
		t.Fatalf("expected production netimage + GridView to fetch only visible cells out of %d, got %d HTTP hits", nItems, hits)
	}

	// OpenPreview on a video row whose row.Thumb is nil must lazily load PreviewPhoto
	// and release it back to nil when ClosePreview is called.
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 5*time.Second, func() bool {
		return application.PreviewOpen.Peek() && application.PreviewPhoto.Peek() != nil
	})
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if application.PreviewPhoto.Peek() != nil {
		t.Fatalf("expected PreviewPhoto to be released to nil after ClosePreview")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestLoggedInAccountPaginationEndAndRateLimit(t *testing.T) {
	thumb := makeTestThumbnail(t, 45, 95, 180)
	prof := &twitter.AccountProfile{
		Name:       "Creator",
		ScreenName: "linsivvi303",
		MediaCount: 1904,
		Verified:   true,
	}
	tw1 := &twitter.Tweet{
		ID:     "21001",
		Source: "X 登录态",
		Author: twitter.Author{Name: "Creator", ScreenName: "linsivvi303"},
		Text:   "First video item",
		Media: []twitter.MediaItem{
			{
				ID:           "m21001",
				TweetID:      "21001",
				AuthorHandle: "linsivvi303",
				Index:        1,
				Type:         twitter.MediaVideo,
				ThumbnailURL: "https://pbs.twimg.com/thumb/21001.jpg",
				Width:        1080,
				Height:       1920,
				DurationSec:  30,
				Variants: []twitter.Variant{
					{URL: "https://video.twimg.com/v/21001.mp4", Container: "mp4", Width: 1080, Height: 1920, Label: "1080p (1080×1920)"},
				},
			},
		},
	}
	tw2 := &twitter.Tweet{
		ID:     "21002",
		Source: "X 登录态",
		Author: twitter.Author{Name: "Creator", ScreenName: "linsivvi303"},
		Text:   "Final video item after duplicate page",
		Media: []twitter.MediaItem{
			{
				ID:           "m21002",
				TweetID:      "21002",
				AuthorHandle: "linsivvi303",
				Index:        1,
				Type:         twitter.MediaVideo,
				ThumbnailURL: "https://pbs.twimg.com/thumb/21002.jpg",
				Width:        1080,
				Height:       1920,
				DurationSec:  45,
				Variants: []twitter.Variant{
					{URL: "https://video.twimg.com/v/21002.mp4", Container: "mp4", Width: 1080, Height: 1920, Label: "1080p (1080×1920)"},
				},
			},
		},
	}

	tw3 := &twitter.Tweet{
		ID:     "21003",
		Source: "X 登录态",
		Author: twitter.Author{Name: "Creator", ScreenName: "linsivvi303"},
		Text:   "Third video item before timeline end",
		Media: []twitter.MediaItem{
			{
				ID:           "m21003",
				TweetID:      "21003",
				AuthorHandle: "linsivvi303",
				Index:        1,
				Type:         twitter.MediaVideo,
				ThumbnailURL: "https://pbs.twimg.com/thumb/21003.jpg",
				Width:        1080,
				Height:       1920,
				DurationSec:  52,
				Variants: []twitter.Variant{
					{URL: "https://video.twimg.com/v/21003.mp4", Container: "mp4", Width: 1080, Height: 1920, Label: "1080p (1080×1920)"},
				},
			},
		},
	}

	authSvc := &mockAuthService{
		available:  true,
		loggedIn:   true,
		screenName: "clearis",
		pages: map[string]*twitter.AccountMediaPage{
			"": {
				Profile:    prof,
				Tweets:     []*twitter.Tweet{tw1},
				NextCursor: "wv|linsivvi303|1",
			},
			// Duplicate-only page that still advances cursor to page 2.
			"wv|linsivvi303|1": {
				Profile:    prof,
				Tweets:     []*twitter.Tweet{tw1},
				NextCursor: "wv|linsivvi303|2",
			},
			"wv|linsivvi303|2": {
				Profile:    prof,
				Tweets:     []*twitter.Tweet{tw2},
				NextCursor: "wv|linsivvi303|3",
			},
			"wv|linsivvi303|3": {
				Profile:    prof,
				Tweets:     []*twitter.Tweet{tw3},
				NextCursor: "wv|linsivvi303|4",
			},
			// True end of timeline: empty tweets and empty cursor.
			"wv|linsivvi303|4": {
				Profile:    prof,
				Tweets:     nil,
				NextCursor: "",
			},
		},
		pageErrs: map[string]error{
			"wv|linsivvi303|1": errors.New("触发 X 接口频控（HTTP 429），请等待 1–2 分钟后点击「加载下一页」继续抓取"),
		},
	}

	application := New(Options{
		AccountFetcher: &mockAccountFetcher{pages: map[string]*twitter.AccountMediaPage{}},
		AuthService:    authSvc,
		OutputDir:      t.TempDir(),
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return thumb, nil
		},
		Platform: PlatformHooks{CustomChrome: true, SupportsFolder: true},
	})
	application.AuthLoggedIn.Set(true)
	application.AuthScreenName.Set("clearis")

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.AccountInput.Set("@linsivvi303")
	tt.Frame()
	if err := tt.Click("抓取媒体"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == 1 && application.AccountCursor.Peek() == "wv|linsivvi303|1"
	})

	// 1. Transient HTTP 429 must preserve AccountCursor and never display guest-mode text.
	if err := tt.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountMoreBusy.Peek() && tt.HasText("加载下一页暂未成功")
	})
	if got := application.AccountCursor.Peek(); got != "wv|linsivvi303|1" {
		t.Fatalf("expected AccountCursor preserved on HTTP 429, got %q", got)
	}
	if tt.HasText("免登录") {
		t.Fatalf("logged-in mode must never show guest-limit message on 429: texts=%q", tt.Texts())
	}

	// 2. Clear transient 429 error and click "多抓 3 页": must skip duplicate page 1 -> fetch tw2 & tw3.
	delete(authSvc.pageErrs, "wv|linsivvi303|1")
	if err := tt.Click("多抓 3 页"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountMoreBusy.Peek() && len(application.AccountRows.Peek()) == 3
	})
	if got := application.AccountCursor.Peek(); got != "wv|linsivvi303|4" {
		t.Fatalf("expected cursor to advance to wv|linsivvi303|4, got %q", got)
	}

	// 3. Final page returns empty cursor: must show logged-in end-of-history message (never "免登录").
	if err := tt.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountMoreBusy.Peek() && application.AccountCursor.Peek() == ""
	})
	if !tt.HasText("已到达 @linsivvi303 账号媒体历史末尾") || !tt.HasText("已加载全部可访问历史媒体") {
		t.Fatalf("expected logged-in end-of-history toast and footer, got texts=%q", tt.Texts())
	}
	if tt.HasText("已到达当前可免登录抓取的末尾") || tt.HasText("已到达免登录抓取末尾") {
		t.Fatalf("logged-in mode must never show guest-limit text at end of timeline: texts=%q", tt.Texts())
	}

	// 4. When an account error occurs while logged in, clicking "在内置 X 打开此页" opens that exact /media URL.
	application.AccountInput.Set("https://x.com/Anaimiya")
	application.AccountError.Set("该账号触发 X 敏感/年龄限制")
	tt.Frame()
	if err := tt.Click("在内置 X 打开此页"); err != nil {
		t.Fatal(err)
	}
	if authSvc.openedURL != "https://x.com/Anaimiya/media" {
		t.Fatalf("expected OpenBrowserURL to receive https://x.com/Anaimiya/media, got %q", authSvc.openedURL)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestLoggedInStrictModeNeverFallsBackToGuest(t *testing.T) {
	// Populate BOTH guest mocks with valid data so any accidental fallback would silently succeed!
	guestResolver := &mockResolver{
		tweets: map[string]*twitter.Tweet{
			"2132110005495316753": {
				ID:     "2132110005495316753",
				Source: "FxTwitter",
				Author: twitter.Author{Name: "Guest", ScreenName: "guest"},
				Media: []twitter.MediaItem{
					{
						ID:           "gm1",
						TweetID:      "2132110005495316753",
						AuthorHandle: "guest",
						Index:        1,
						Type:         twitter.MediaVideo,
						Variants:     []twitter.Variant{{URL: "https://video.twimg.com/guest.mp4", Container: "mp4", Label: "720p"}},
					},
				},
			},
		},
	}
	guestFetcher := &mockAccountFetcher{
		pages: map[string]*twitter.AccountMediaPage{
			"linsivvi303|": {
				Profile: &twitter.AccountProfile{Name: "GuestStub", ScreenName: "linsivvi303"},
				Tweets:  nil,
			},
		},
	}

	authSvc := &mockAuthService{
		available:  true,
		loggedIn:   true,
		screenName: "clearlo",
		pageErrs: map[string]error{
			"": errors.New("等待 X 返回 @linsivvi303 媒体超时（测试登录态直出错误）"),
		},
		tweetErr: errors.New("登录态解析推文超时（测试直出错误）"),
	}

	application := New(Options{
		Resolver:       guestResolver,
		AccountFetcher: guestFetcher,
		AuthService:    authSvc,
		OutputDir:      t.TempDir(),
		Platform:       PlatformHooks{CustomChrome: true, SupportsFolder: true},
	})
	application.AuthLoggedIn.Set(true)
	application.AuthScreenName.Set("clearlo")

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	// 1. Account Explorer error while logged in must surface the real auth error directly and NEVER fall back to guestFetcher.
	if err := tt.Click("账号抓取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.AccountInput.Set("https://x.com/linsivvi303")
	tt.Frame()
	if err := tt.Click("抓取媒体"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.AccountLoading.Peek() && application.AccountError.Peek() != ""
	})
	if guestFetcher.calls.Load() != 0 {
		t.Fatalf("expected 0 guest AccountFetcher calls while logged in, got %d", guestFetcher.calls.Load())
	}
	if !strings.Contains(application.AccountError.Peek(), "测试登录态直出错误") {
		t.Fatalf("expected real auth error surfaced directly, got %q", application.AccountError.Peek())
	}

	// 2. Link Parser while logged in must call AuthService.ResolveTweet strictly and NEVER call guestResolver.
	if err := tt.Click("链接解析"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	application.InputText.Set("https://x.com/servasyy_ai/status/2132110005495316753")
	tt.Frame()
	if err := tt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.Parsing.Peek() && len(application.ParseFailures.Peek()) == 1
	})
	if guestResolver.calls.Load() != 0 {
		t.Fatalf("expected 0 guest Resolver calls while logged in, got %d", guestResolver.calls.Load())
	}
	if !strings.Contains(application.ParseFailures.Peek()[0].Message, "测试直出错误") {
		t.Fatalf("expected real auth tweet error surfaced directly, got %q", application.ParseFailures.Peek()[0].Message)
	}

	// 3. ErrAuthExpired during link parsing must clear logged-in state cleanly.
	authSvc.tweetErr = ErrAuthExpired
	application.InputText.Set("https://x.com/servasyy_ai/status/2132110005495316753")
	tt.Frame()
	if err := tt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.Parsing.Peek() && !application.AuthLoggedIn.Peek()
	})
	if guestResolver.calls.Load() != 0 {
		t.Fatalf("expected 0 guest Resolver calls even on ErrAuthExpired, got %d", guestResolver.calls.Load())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestOutputDirPersistsAcrossRestart(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	store := config.NewStore(cfgPath)
	defaultDir := filepath.Join(t.TempDir(), "DefaultDownloads")
	customDir := filepath.Join(t.TempDir(), "CustomVideos")

	// Session 1: starts with defaultDir, user chooses customDir via Settings -> "更改目录".
	app1 := New(Options{
		ConfigStore: store,
		OutputDir:   defaultDir,
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
			PickDirectory: func(_ string) (string, error) {
				return customDir, nil
			},
		},
	})
	if got := app1.OutputDir.Peek(); got != defaultDir {
		t.Fatalf("initial OutputDir = %q, want %q", got, defaultDir)
	}

	tt1 := ui.NewTester(app1.View, 1180, 780)
	defer tt1.Close()

	if err := tt1.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt1.Frame()
	if err := tt1.Click("更改目录"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt1, 3*time.Second, func() bool {
		return app1.OutputDir.Peek() == customDir
	})

	saved, err := store.Load()
	if err != nil {
		t.Fatalf("store.Load failed after ChooseOutputDir: %v", err)
	}
	if saved.OutputDir != customDir {
		t.Fatalf("saved OutputDir = %q, want %q", saved.OutputDir, customDir)
	}

	if u := tt1.Untracked(); len(u) > 0 {
		t.Errorf("session 1 signals read outside bindings: %v", u)
	}
	if se := tt1.StaticEffects(); len(se) > 0 {
		t.Errorf("session 1 static effects detected: %v", se)
	}

	// Session 2: simulates app restart even when Options.OutputDir passes defaultDir as fallback.
	app2 := New(Options{
		ConfigStore: store,
		OutputDir:   defaultDir,
		Platform: PlatformHooks{
			CustomChrome:   true,
			SupportsFolder: true,
		},
	})
	if got := app2.OutputDir.Peek(); got != customDir {
		t.Fatalf("restarted OutputDir was reset to %q, want persisted %q", got, customDir)
	}

	// Saving settings again on quit must keep customDir intact on disk.
	app2.SaveConfig()
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("store.Load failed after restart SaveConfig: %v", err)
	}
	if reloaded.OutputDir != customDir {
		t.Fatalf("reloaded OutputDir = %q, want %q", reloaded.OutputDir, customDir)
	}
}

func saveScreenshot(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	for i := 0; i < 40 && tt.Animating(); i++ {
		tt.Advance(25 * time.Millisecond)
	}
	tt.Frame()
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

type mockMobileVideoHandle struct {
	played    atomic.Int32
	paused    atomic.Int32
	seeked    atomic.Int32
	muted     atomic.Bool
	destroyed atomic.Bool
	onState   func(MobilePlayerState)
}

func (m *mockMobileVideoHandle) NativeView() ui.NativeWebView { return nil }
func (m *mockMobileVideoHandle) Play() {
	m.played.Add(1)
	if m.onState != nil {
		m.onState(MobilePlayerState{Ready: true, Playing: true, Position: 5 * time.Second, Duration: 42 * time.Second})
	}
}
func (m *mockMobileVideoHandle) Pause() {
	m.paused.Add(1)
	if m.onState != nil {
		m.onState(MobilePlayerState{Ready: true, Playing: false, Position: 5 * time.Second, Duration: 42 * time.Second})
	}
}
func (m *mockMobileVideoHandle) Seek(to time.Duration) {
	m.seeked.Add(1)
	if m.onState != nil {
		m.onState(MobilePlayerState{Ready: true, Playing: true, Position: to, Duration: 42 * time.Second})
	}
}
func (m *mockMobileVideoHandle) SetMuted(v bool) { m.muted.Store(v) }
func (m *mockMobileVideoHandle) Destroy()        { m.destroyed.Store(true) }

func settleSheet(tt *ui.Tester) {
	for i := 0; i < 30; i++ {
		tt.Advance(20 * time.Millisecond)
	}
	tt.Frame()
}

func TestMobileMaterial3LayoutAndAndroidWorkflows(t *testing.T) {
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mobile_video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(bytes.Repeat([]byte("M"), 4096))
		case "/mobile_photo.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(bytes.Repeat([]byte("P"), 1024))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaSrv.Close()

	thumbA := makeTestThumbnail(t, 28, 86, 170)
	thumbB := makeTestThumbnail(t, 132, 58, 128)
	outDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "mobile-config.json")

	resolver := &mockResolver{
		tweets: map[string]*twitter.Tweet{
			"2121602376532742611": {
				ID:     "2121602376532742611",
				URL:    "https://x.com/SpaceX/status/2121602376532742611",
				Source: "FxTwitter",
				Author: twitter.Author{Name: "SpaceX", ScreenName: "SpaceX"},
				Text:   "Starship mobile launch test video",
				Likes:  128000,
				Media: []twitter.MediaItem{
					{
						ID:           "mvid1",
						TweetID:      "2121602376532742611",
						AuthorHandle: "SpaceX",
						Index:        1,
						Type:         twitter.MediaVideo,
						ThumbnailURL: "https://pbs.twimg.com/thumb/mobile_a.jpg",
						Width:        1920,
						Height:       1080,
						DurationSec:  42,
						Variants: []twitter.Variant{
							{
								URL:       mediaSrv.URL + "/mobile_video.mp4",
								Container: "mp4",
								Width:     1920,
								Height:    1080,
								Bitrate:   10368000,
								Label:     "1080p (1920×1080) · 10.4 Mbps",
							},
						},
					},
				},
			},
		},
	}

	accountFetcher := &mockAccountFetcher{
		pages: map[string]*twitter.AccountMediaPage{
			"nasa|": {
				Profile: &twitter.AccountProfile{
					Name:       "NASA",
					ScreenName: "NASA",
					Verified:   true,
					Followers:  82000000,
					MediaCount: 4200,
				},
				NextCursor: "cursor_page_2",
				Tweets: []*twitter.Tweet{
					{
						ID:     "3001",
						URL:    "https://x.com/NASA/status/3001",
						Author: twitter.Author{Name: "NASA", ScreenName: "NASA"},
						Text:   "Earthrise orbital timelapse",
						Likes:  92000,
						Views:  2100000,
						Media: []twitter.MediaItem{
							{
								ID:           "nasa_vid_1",
								TweetID:      "3001",
								AuthorHandle: "NASA",
								Index:        1,
								Type:         twitter.MediaVideo,
								ThumbnailURL: "https://pbs.twimg.com/thumb/mobile_a.jpg",
								Width:        1920,
								Height:       1080,
								DurationSec:  42,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/mobile_video.mp4", Container: "mp4", Width: 1920, Height: 1080, Label: "1080p"},
								},
							},
						},
					},
					{
						ID:     "3002",
						URL:    "https://x.com/NASA/status/3002",
						Author: twitter.Author{Name: "NASA", ScreenName: "NASA"},
						Text:   "Webb deep space image",
						Likes:  64000,
						Media: []twitter.MediaItem{
							{
								ID:           "nasa_photo_1",
								TweetID:      "3002",
								AuthorHandle: "NASA",
								Index:        1,
								Type:         twitter.MediaPhoto,
								ThumbnailURL: "https://pbs.twimg.com/thumb/mobile_b.jpg",
								Width:        2048,
								Height:       1365,
								Variants: []twitter.Variant{
									{URL: mediaSrv.URL + "/mobile_photo.jpg", Container: "jpg", Width: 2048, Height: 1365, Label: "原图"},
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

	var (
		hapticCount      atomic.Int32
		lastSystemBars   atomic.Int32
		keepAcquireCount atomic.Int32
		keepReleaseCount atomic.Int32
		exportedCount    atomic.Int32
		openedURI        atomic.Value
		sharedPath       atomic.Value
		lastVideoHandle  atomic.Pointer[mockMobileVideoHandle]
	)
	lastSystemBars.Store(-1)

	application := New(Options{
		Resolver:       resolver,
		AccountFetcher: accountFetcher,
		Downloader:     dlMgr,
		ConfigStore:    config.NewStore(cfgPath),
		OutputDir:      outDir,
		LoadThumbnail: func(_ context.Context, rawURL string) (ui.ImageSource, error) {
			if strings.Contains(rawURL, "mobile_b") {
				return thumbB, nil
			}
			return thumbA, nil
		},
		Platform: PlatformHooks{
			IsMobile:       true,
			SupportsFolder: false,
			Haptic: func(_ string) {
				hapticCount.Add(1)
			},
			SetSystemBars: func(themeMode int) {
				lastSystemBars.Store(int32(themeMode))
			},
			KeepRunning: func(_ string) func() {
				keepAcquireCount.Add(1)
				return func() {
					keepReleaseCount.Add(1)
				}
			},
			ExportMedia: func(_ context.Context, _ string, _ twitter.MediaType, filename string) (string, string, error) {
				exportedCount.Add(1)
				return "content://media/external/video/media/901", "Movies/XFlow/" + filename, nil
			},
			OpenMedia: func(uri, _ string, _ string) error {
				openedURI.Store(uri)
				return nil
			},
			ShareFile: func(path string) error {
				sharedPath.Store(path)
				return nil
			},
			OpenMobilePlayer: func(_ string, _ bool, onState func(MobilePlayerState)) (MobileVideoHandle, error) {
				h := &mockMobileVideoHandle{onState: onState}
				lastVideoHandle.Store(h)
				if onState != nil {
					onState(MobilePlayerState{Ready: true, Playing: true, Position: 5 * time.Second, Duration: 42 * time.Second})
				}
				return h, nil
			},
		},
	})
	application.GIFReady.Set(true)
	application.GIFEngineStatus.Set("Android 原生免 ffmpeg")

	// Simulate Android cold-launch Share Target intent BEFORE UI mounts.
	application.IngestExternalURLs("https://x.com/SpaceX/status/2121602376532742611")

	// Standard Android Pixel portrait viewport (412x915) with status bar + gesture nav bar insets.
	tt := ui.NewTester(application.View, 412, 915)
	defer tt.Close()
	tt.SetInsets(36, 0, 24, 0)
	tt.Frame()

	// Cold-launch shared tweet URL must auto-parse after mount.
	pumpUntil(t, tt, 5*time.Second, func() bool {
		return !application.Parsing.Peek() && len(application.Tweets.Peek()) == 1
	})
	if !tt.HasText("XFlow") || !tt.HasText("SpaceX") || !tt.HasText("链接解析") || !tt.HasText("账号抓取") || !tt.HasText("下载队列") {
		t.Fatalf("mobile M3 shell missing expected elements: %q", tt.Texts())
	}

	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "android-m3-links-dark.png"))
	}

	// Regression check (Photo 1): TopBar must start right below the 36dp status bar (no double SafeArea padding).
	topRect, ok := tt.Find("mobile-topbar")
	if !ok {
		t.Fatal("mobile-topbar not found")
	}
	if topRect.Y < 35 || topRect.Y > 37 || topRect.H > 58 {
		t.Fatalf("unexpected mobile-topbar bounds %+v (want Y==36, H<=58; double top inset regression)", topRect)
	}

	// Regression check (v2.3.1): Links composer dock must sit in the bottom thumb zone (Y > 700 on 412x915).
	linksDockRect, ok := tt.Find("mobile-links-dock")
	if !ok {
		t.Fatal("mobile-links-dock not found")
	}
	if linksDockRect.Y < 700 {
		t.Fatalf("expected mobile-links-dock in bottom thumb zone (Y >= 700), got %+v", linksDockRect)
	}

	// Verify link download options bottom sheet opens & closes cleanly from the bottom dock.
	if err := tt.Click("下载选项"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)
	if !tt.HasText("解析与下载偏好") || !tt.HasText("默认视频清晰度") {
		t.Fatalf("link options sheet missing expected controls: %q", tt.Texts())
	}
	if err := tt.Click("完成下载偏好"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)

	// Regression check (Photo 2): When Android soft keyboard opens (bottom=320dp), BottomBar hides and
	// mobile-body must fill 100% of space between topbar and keyboard (no double IME padding).
	tt.SetInsets(36, 0, 320, 0)
	tt.Frame()
	bodyRect, ok := tt.Find("mobile-body")
	if !ok {
		t.Fatal("mobile-body not found with keyboard open")
	}
	wantMinBodyH := float32(915-36-320) - topRect.H - 4
	if bodyRect.H < wantMinBodyH {
		t.Fatalf("mobile-body height with keyboard open = %.1f, want >= %.1f (double keyboard inset regression)", bodyRect.H, wantMinBodyH)
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "android-m3-keyboard-open.png"))
	}
	tt.SetInsets(36, 0, 24, 0)
	tt.Frame()

	// Open M3 Settings Bottom Sheet, verify Android Scoped Storage MediaStore & theme switching.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)
	if !tt.HasText("Android MediaStore 分区存储已启用") || !tt.HasText("XFlow v2.3.2 · Material Design 3") {
		t.Fatalf("mobile settings sheet missing Android standards sections: %q", tt.Texts())
	}
	if err := tt.Click("浅色模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := lastSystemBars.Load(); got != 1 {
		t.Errorf("SetSystemBars after light theme = %d, want 1", got)
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "android-m3-settings-light.png"))
	}
	if err := tt.Click("深色模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := lastSystemBars.Load(); got != 2 {
		t.Errorf("SetSystemBars after dark theme = %d, want 2", got)
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)

	// Enqueue video download and verify KeepRunning, MediaStore ExportMedia, Gallery badge, OpenMedia & ShareFile.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 5*time.Second, func() bool {
		rows := application.QueueRows.Peek()
		return len(rows) == 1 && rows[0].Status.Peek() == downloader.StatusDone && rows[0].GallerySaved.Peek()
	})
	if keepAcquireCount.Load() < 1 || keepReleaseCount.Load() < 1 {
		t.Errorf("KeepRunning lifecycle mismatch: acquire=%d release=%d", keepAcquireCount.Load(), keepReleaseCount.Load())
	}
	if exportedCount.Load() != 1 {
		t.Errorf("ExportMedia calls = %d, want 1", exportedCount.Load())
	}

	// Switch to M3 Queue tab and verify MediaStore badge + Open + Share actions.
	if err := tt.Click("下载队列"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已存入相册") {
		t.Fatalf("expected MediaStore '已存入相册' badge on mobile queue tab; texts=%q", tt.Texts())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "android-m3-queue-dark.png"))
	}
	if err := tt.Click("打开"); err != nil {
		t.Fatal(err)
	}
	if got, _ := openedURI.Load().(string); got != "content://media/external/video/media/901" {
		t.Errorf("OpenMedia URI = %q, want content://media/external/video/media/901", got)
	}
	if err := tt.Click("分享"); err != nil {
		t.Fatal(err)
	}
	if got, _ := sharedPath.Load().(string); got == "" {
		t.Errorf("expected ShareFile to be called with downloaded file path")
	}

	// Share an @account profile URL -> automatically switches to Account tab and loads 2-column M3 grid.
	application.IngestExternalURLs("https://x.com/NASA")
	pumpUntil(t, tt, 5*time.Second, func() bool {
		return application.ActiveTab.Peek() == TabAccount && !application.AccountLoading.Peek() && len(application.AccountRows.Peek()) == 2
	})
	tt.Frame()
	if !tt.HasText("NASA") || !tt.HasText("显示 2 / 共 2 项") {
		t.Fatalf("account share ingestion did not render M3 account grid: %q", tt.Texts())
	}

	// Regression check (v2.3.1): Account search dock must sit in the bottom thumb zone (Y >= 680 on 412x915).
	accDockRect, ok := tt.Find("mobile-account-dock")
	if !ok {
		t.Fatal("mobile-account-dock not found")
	}
	if accDockRect.Y < 680 {
		t.Fatalf("expected mobile-account-dock in bottom thumb zone (Y >= 680), got %+v", accDockRect)
	}

	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, tt, filepath.Join(dumpDir, "android-m3-account-dark.png"))
	}

	// Open Account Filter Bottom Sheet and verify filter controls.
	if err := tt.Click("筛选与排序"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)
	if !tt.HasText("按视频时长筛选") || !tt.HasText("排序方式") {
		t.Fatalf("account filter bottom sheet missing expected controls: %q", tt.Texts())
	}
	if err := tt.Click("完成筛选"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)

	// Open Media Preview Bottom Sheet on video via real button tap -> verify native Android MediaPlayer controls & cleanup.
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)
	vh := lastVideoHandle.Load()
	if vh == nil {
		t.Fatal("expected OpenMobilePlayer to be called for video preview")
	}
	if err := tt.Click("播放或暂停"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("静音"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if vh.paused.Load() < 1 || !vh.muted.Load() {
		t.Errorf("mobile video controls mismatch: paused=%d muted=%v", vh.paused.Load(), vh.muted.Load())
	}
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)
	if !vh.destroyed.Load() {
		t.Error("expected MobileVideoHandle.Destroy to be called when preview sheet closes")
	}

	// Filter to photos and open Media Preview Bottom Sheet on photo -> verify Zoomable stage renders cleanly.
	if err := tt.Click("账号类型:图片"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return application.PreviewPhoto.Peek() != nil
	})
	settleSheet(tt)
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	settleSheet(tt)

	if hapticCount.Load() == 0 {
		t.Error("expected mobile interactions to trigger haptic feedback")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("mobile signals read outside bindings (untracked): %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("mobile static effects detected: %v", se)
	}
}

func TestYuruiInkThemeAndMultiPhotoGallery(t *testing.T) {
	light := yuruiInkLightTheme()
	dark := yuruiInkDarkTheme()
	if light.Dark || !dark.Dark {
		t.Fatalf("unexpected theme polarity: light.Dark=%v dark.Dark=%v", light.Dark, dark.Dark)
	}
	if light.Radius != 10 || dark.Radius != 10 {
		t.Fatalf("expected Yurui Ink Radius=10, got light=%v dark=%v", light.Radius, dark.Radius)
	}
	if iconSparkles == nil || iconTrash == nil || iconRefresh == nil {
		t.Fatal("expected Fluent Sparkle24Filled and swipe action icons to be parsed")
	}

	// Render desktop Light & Dark views with parsed tweet to verify Yurui Ink contrast & decluttered top bar.
	sampleTweet := &twitter.Tweet{
		ID:     "2132110005495316753",
		Text:   "Multi-photo Yurui Ink test post",
		Source: "FxTwitter",
		Likes:  1240,
		Author: twitter.Author{Name: "Servasyy AI", ScreenName: "servasyy_ai"},
		Media: []twitter.MediaItem{
			{
				ID: "p1", TweetID: "2132110005495316753", AuthorHandle: "servasyy_ai",
				Type: twitter.MediaPhoto, Width: 1200, Height: 800,
				ThumbnailURL: "https://example.invalid/p1.jpg",
				Variants:     []twitter.Variant{{Label: "原图 (1200×800)", URL: "https://example.invalid/p1.jpg", Width: 1200, Height: 800}},
			},
			{
				ID: "p2", TweetID: "2132110005495316753", AuthorHandle: "servasyy_ai",
				Type: twitter.MediaPhoto, Width: 1600, Height: 900,
				ThumbnailURL: "https://example.invalid/p2.jpg",
				Variants:     []twitter.Variant{{Label: "原图 (1600×900)", URL: "https://example.invalid/p2.jpg", Width: 1600, Height: 900}},
			},
		},
	}

	deskApp := New(Options{
		OutputDir: t.TempDir(),
		Resolver:  &mockResolver{tweets: map[string]*twitter.Tweet{"2132110005495316753": sampleTweet}},
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return makeTestThumbnail(t, 92, 86, 78), nil
		},
		Platform: PlatformHooks{CustomChrome: true, SupportsFolder: true},
	})
	deskApp.InputText.Set("https://x.com/servasyy_ai/status/2132110005495316753")
	deskApp.DarkMode.Set(1) // Light Yurui Ink
	dtt := ui.NewTester(deskApp.View, 1180, 760)
	defer dtt.Close()

	// Decluttered desktop titlebar check: proxy/GIF/theme controls belong inside Settings, not cluttering the top bar.
	if dtt.HasText("系统代理") || dtt.HasText("GIF:") {
		t.Fatalf("expected decluttered desktop titlebar without proxy/GIF pills, got texts: %q", dtt.Texts())
	}
	if err := dtt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	dtt.Frame()
	if !dtt.HasText("外观与主题") || !dtt.HasText("深色模式") || !dtt.HasText("打开目录") {
		t.Fatalf("expected theme selector and open-dir button inside desktop Settings dialog, got texts: %q", dtt.Texts())
	}
	if err := dtt.Click("深色模式"); err != nil {
		t.Fatal(err)
	}
	dtt.Frame()
	if deskApp.DarkMode.Peek() != 2 {
		t.Fatalf("expected DarkMode=2 after clicking 深色模式 in Settings, got %d", deskApp.DarkMode.Peek())
	}
	if err := dtt.Click("浅色模式"); err != nil {
		t.Fatal(err)
	}
	dtt.Frame()
	if err := dtt.Click("完成"); err != nil {
		t.Fatal(err)
	}
	dtt.Frame()

	if err := dtt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, dtt, 3*time.Second, func() bool { return !deskApp.Parsing.Peek() && len(deskApp.Tweets.Peek()) == 1 })
	dtt.Frame()
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, dtt, filepath.Join(dumpDir, "desktop-yurui-ink-light.png"))
	}
	deskApp.DarkMode.Set(2) // Dark Yurui Ink
	dtt.Frame()
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, dtt, filepath.Join(dumpDir, "desktop-yurui-ink-dark.png"))
	}

	// Verify mobile light-mode empty states (bottom thumb-zone docks) and multi-photo swipe gallery.
	mobApp := New(Options{
		OutputDir: t.TempDir(),
		Resolver:  &mockResolver{tweets: map[string]*twitter.Tweet{"2132110005495316753": sampleTweet}},
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return makeTestThumbnail(t, 120, 110, 96), nil
		},
		Platform: PlatformHooks{IsMobile: true},
	})
	mobApp.DarkMode.Set(1)
	mtt := ui.NewTester(mobApp.View, 412, 915)
	defer mtt.Close()
	mtt.SetInsets(36, 0, 24, 0)
	mtt.Frame()

	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, mtt, filepath.Join(dumpDir, "android-m3-links-empty-light.png"))
		if err := mtt.Click("账号抓取"); err == nil {
			mtt.Frame()
			saveScreenshot(t, mtt, filepath.Join(dumpDir, "android-m3-account-empty-light.png"))
			_ = mtt.Click("链接解析")
			mtt.Frame()
		}
	}

	mobApp.InputText.Set("https://x.com/servasyy_ai/status/2132110005495316753")
	mtt.Frame()
	if err := mtt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, mtt, 3*time.Second, func() bool { return !mobApp.Parsing.Peek() && len(mobApp.Tweets.Peek()) == 1 })
	mtt.Frame()

	if err := mtt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	settleSheet(mtt)
	if got := len(mobApp.PreviewGallery.Peek()); got != 2 {
		t.Fatalf("expected PreviewGallery len=2 for 2-photo tweet, got %d", got)
	}
	if !mtt.HasText("1 / 2") || !mtt.HasText("左右滑动切换图片 · 双指缩放") {
		t.Fatalf("expected multi-photo gallery counter and swipe hint, got texts: %q", mtt.Texts())
	}
	if dumpDir := os.Getenv("MYGO_DUMP_SCREENSHOTS_DIR"); dumpDir != "" {
		saveScreenshot(t, mtt, filepath.Join(dumpDir, "android-m3-yurui-gallery-light.png"))
	}
	mobApp.PreviewPage.Set(1)
	mtt.Frame()
	if got := mobApp.PreviewRow.Peek(); got == nil || got.Item.ID != "p2" {
		t.Fatalf("expected PreviewRow to switch to photo p2 on page 1, got %+v", got)
	}
	if !mtt.HasText("2 / 2") {
		t.Fatalf("expected page indicator to update to 2 / 2, got texts: %q", mtt.Texts())
	}
	mobApp.ClosePreview()
	settleSheet(mtt)
	if len(mobApp.PreviewGallery.Peek()) != 0 {
		t.Error("expected PreviewGallery to clear when preview closes")
	}
}

func TestBroadcastReplayUIFlowAndPreviewProxy(t *testing.T) {
	thumb := makeTestThumbnail(t, 45, 70, 120)
	authSvc := &mockAuthService{
		available:  true,
		loggedIn:   true,
		screenName: "clearlo26108463",
		authTweet: &twitter.Tweet{
			ID:     "broadcast_2PORONnBBLPAPO",
			URL:    "https://x.com/i/broadcasts/2PORONnBBLPAPO",
			Source: "X 登录态 · 直播回放",
			Author: twitter.Author{Name: "Live Streamer", ScreenName: "livestreamer"},
			Text:   "Live Replay Session",
			Media: []twitter.MediaItem{
				{
					ID:           "28_2004512345678901234",
					TweetID:      "2PORONnBBLPAPO",
					AuthorHandle: "livestreamer",
					Index:        1,
					Type:         twitter.MediaVideo,
					ThumbnailURL: "https://pbs.twimg.com/media/bcover.jpg",
					Width:        1280,
					Height:       720,
					DurationSec:  4215,
					Variants: []twitter.Variant{
						{
							URL:         "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/playlist_720p.m3u8?type=replay",
							Container:   "m3u8",
							ContentType: "application/x-mpegURL",
							Width:       1280,
							Height:      720,
							Bitrate:     2600000,
							Label:       "720p (1280×720) · 2.6 Mbps · HLS",
						},
					},
				},
			},
		},
	}

	application := New(Options{
		AuthService: authSvc,
		OutputDir:   t.TempDir(),
		LoadThumbnail: func(_ context.Context, _ string) (ui.ImageSource, error) {
			return thumb, nil
		},
		Platform: PlatformHooks{CustomChrome: true, SupportsFolder: true},
	})
	application.AuthLoggedIn.Set(true)
	application.AuthScreenName.Set("clearlo26108463")

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	// Exact user scenario: paste https://x.com/i/broadcasts/2PORONnBBLPAPO and click 解析链接.
	application.InputText.Set("https://x.com/i/broadcasts/2PORONnBBLPAPO")
	tt.Frame()
	if err := tt.Click("解析链接"); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, tt, 3*time.Second, func() bool {
		return !application.Parsing.Peek() && len(application.Tweets.Peek()) == 1
	})
	if tt.HasText("未识别到有效链接") {
		t.Fatalf("broadcast URL must be recognized cleanly, got texts: %q", tt.Texts())
	}
	if !tt.HasText("Live Replay Session") || !tt.HasText("X 登录态 · 直播回放") || !tt.HasText("1:10:15") {
		t.Fatalf("expected broadcast replay card with H:MM:SS duration, got texts: %q", tt.Texts())
	}

	// Verify HLS preview playlist rewriting resolves relative child/segment and EXT-X-MAP URIs.
	rawPL := []byte("#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2.0,\nseg_001.ts?tok=1\n")
	rewritten := string(rewritePreviewHLSPlaylist(
		rawPL,
		"https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/playlist_720p.m3u8?type=replay",
		"http://127.0.0.1:9999/tok/proxy",
	))
	if !strings.Contains(rewritten, "http://127.0.0.1:9999/tok/proxy?u=https%3A%2F%2Fprod-fastly-p.video.pscp.tv%2FTranscoding%2Fv1%2Fhls%2Fabc%2Finit.mp4") {
		t.Fatalf("expected EXT-X-MAP URI rewritten through local proxy, got:\n%s", rewritten)
	}
	if !strings.Contains(rewritten, "http://127.0.0.1:9999/tok/proxy?u=https%3A%2F%2Fprod-fastly-p.video.pscp.tv%2FTranscoding%2Fv1%2Fhls%2Fabc%2Fseg_001.ts%3Ftok%3D1") {
		t.Fatalf("expected relative .ts segment URI rewritten through local proxy, got:\n%s", rewritten)
	}
}
