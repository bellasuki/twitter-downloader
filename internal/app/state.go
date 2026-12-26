package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"twitter-downloader/internal/config"
	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

// TweetResolver abstracts tweet metadata and account timeline resolution for testability.
type TweetResolver interface {
	ResolveRef(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error)
}

// AccountMediaFetcher abstracts paginated account media scraping for testability.
type AccountMediaFetcher interface {
	FetchAccountMedia(ctx context.Context, rawHandle, cursor string, count int) (*twitter.AccountMediaPage, error)
}

// ThumbnailLoader fetches and decodes an image (thumbnail/avatar/photo) off the main thread.
type ThumbnailLoader func(ctx context.Context, rawURL string) (ui.ImageSource, error)

// VideoOpener opens a stream URL into a MyGo VideoPlayer (injectable for headless tests).
type VideoOpener func(rawURL string) (*ui.VideoPlayer, error)

// MobilePlayerState reports live playback progress from a platform-native mobile video view (Android MediaPlayer / iOS AVPlayer).
type MobilePlayerState struct {
	Ready    bool
	Playing  bool
	Ended    bool
	Position time.Duration
	Duration time.Duration
	Width    int
	Height   int
	Error    string
}

// MobileVideoHandle wraps a platform-native embedded video view for mobile preview sheets.
type MobileVideoHandle interface {
	NativeView() ui.NativeWebView
	Play()
	Pause()
	Seek(to time.Duration)
	SetMuted(muted bool)
	Destroy()
}

// PlatformHooks holds OS-level desktop/mobile actions (frameless window chrome, file pickers,
// shell integration, MediaStore gallery export, haptics, system bars, and notifications).
type PlatformHooks struct {
	IsMobile         bool
	PickDirectory    func(current string) (string, error)
	PickFFmpegFile   func(current string) (string, error)
	OpenPath         func(path string) error
	OpenMedia        func(uri, path, mimeType string) error
	ShareFile        func(path string) error
	ShowInFolder     func(path string)
	ExportMedia      func(ctx context.Context, localPath string, mediaType twitter.MediaType, filename string) (uri string, displayPath string, err error)
	KeepRunning      func(reason string) func()
	Haptic           func(kind string)
	SetSystemBars    func(themeMode int)
	OpenMobilePlayer func(streamURL string, isGIF bool, onState func(MobilePlayerState)) (MobileVideoHandle, error)
	Notify           func(title, body string)
	SupportsFolder   bool

	// Custom frameless desktop window controls (nil on mobile/headless).
	CustomChrome   bool
	MinimizeWindow func()
	ToggleMaximize func() bool
	CloseWindow    func()
	IsMaximized    func() bool
}

// Options configures a new App instance.
type Options struct {
	Resolver       TweetResolver
	AccountFetcher AccountMediaFetcher
	Downloader     *downloader.Manager
	GIFConverter   *gifconv.Converter
	ProxyRouter    *netutil.ProxyRouter
	ConfigStore    *config.Store
	AuthService    AuthService
	LoadThumbnail  ThumbnailLoader
	OpenVideo      VideoOpener
	Platform       PlatformHooks
	OutputDir      string
}

// QualityPreference labels for the default video quality dropdown.
const (
	QualityBest  = "最高画质"
	Quality1080p = "1080p"
	Quality720p  = "720p"
	Quality480p  = "480p"
)

// GIFMode labels for the default GIF export dropdown.
const (
	GIFModeGIF = "GIF → .gif"
	GIFModeMP4 = "GIF → .mp4"
)

// GIFEngine labels for the settings dropdown.
const (
	GIFEngineAutoLabel   = "内置免 ffmpeg（推荐，自动兜底）"
	GIFEngineNativeLabel = "仅使用内置免 ffmpeg 引擎"
	GIFEngineFFmpegLabel = "仅使用外部 ffmpeg"
)

// Concurrency labels for the concurrency dropdown.
const (
	Conc1 = "1 并发"
	Conc2 = "2 并发"
	Conc3 = "3 并发"
	Conc5 = "5 并发"
)

// MediaFilter indices for the parsed media filter segmented control.
const (
	FilterAll = iota
	FilterVideo
	FilterGIF
	FilterPhoto
)

// Main navigation tabs.
const (
	TabLinks   = 0
	TabAccount = 1
	TabQueue   = 2
)

// MediaRow represents one parsed media item with its own reactive per-row signals.
type MediaRow struct {
	Key             string
	TweetText       string
	TweetURL        string
	Likes           int64
	Views           int64
	CreatedAt       string
	CreatedTS       int64
	Item            twitter.MediaItem
	VariantLabels   []string
	SelectedVariant *ui.Signal[string]
	GIFModeIdx      *ui.Signal[int] // 0 = .gif, 1 = .mp4
	Selected        *ui.Signal[bool]
	Thumb           *ui.Signal[ui.ImageSource]
	ThumbLoaded     atomic.Bool
}

// SelectedVariantValue returns the twitter.Variant matching the currently chosen label.
func (r *MediaRow) SelectedVariantValue() twitter.Variant {
	chosen := r.SelectedVariant.Peek()
	for _, v := range r.Item.Variants {
		if v.Label == chosen {
			return v
		}
	}
	return r.Item.BestVariant()
}

// ParsedTweetEntry groups one resolved tweet and its extracted media rows.
type ParsedTweetEntry struct {
	Key   string
	Tweet *twitter.Tweet
	Rows  []*MediaRow
}

// ParseFailure records a failed URL parse so the user can inspect or retry it.
type ParseFailure struct {
	ID       string
	RawInput string
	Ref      twitter.TweetRef
	Message  string
}

// QueueRow represents one download job with granular per-field signals so progress updates
// only repaint the affected bar and label without rebuilding the row.
type QueueRow struct {
	ID           string
	MediaType    twitter.MediaType
	AsGIF        bool
	Filename     *ui.Signal[string]
	FilePath     *ui.Signal[string]
	MediaURI     *ui.Signal[string]
	GallerySaved *ui.Signal[bool]
	Status       *ui.Signal[downloader.Status]
	Progress     *ui.Signal[float64]
	DetailText   *ui.Signal[string]
	ErrorText    *ui.Signal[string]
}

// App owns the application state, services, and reactive signals for the MyGo Native UI.
type App struct {
	resolver          TweetResolver
	accountFetcher    AccountMediaFetcher
	authService       AuthService
	dlManager         *downloader.Manager
	gifConv           *gifconv.Converter
	proxyRouter       *netutil.ProxyRouter
	hlsClient         *http.Client
	previewClient     *http.Client
	cfgStore          *config.Store
	loadThumb         ThumbnailLoader
	loadPreviewImg    ThumbnailLoader
	customThumbLoader bool
	openVideo         VideoOpener
	platform          PlatformHooks

	// Top-level navigation & frameless window state.
	ActiveTab   *ui.Signal[int] // 0 = 链接解析, 1 = 账号抓取, 2 = 下载队列
	IsMaximized *ui.Signal[bool]

	// One-click X Login Mode state (managed in auth.go).
	AuthLoggedIn    *ui.Signal[bool]
	AuthScreenName  *ui.Signal[string]
	AuthBusy        *ui.Signal[bool]
	AuthDialogOpen  *ui.Signal[bool]
	AuthManualOpen  *ui.Signal[bool]
	AuthCookieInput *ui.Signal[string]
	AuthErrorText   *ui.Signal[string]

	// Input and link-parsing state.
	InputText     *ui.Signal[string]
	Parsing       *ui.Signal[bool]
	ParseProgress *ui.Signal[string]
	Tweets        *ui.Signal[[]*ParsedTweetEntry]
	ParseFailures *ui.Signal[[]ParseFailure]

	// Account scraper state (managed in account_state.go).
	AccountInput      *ui.Signal[string]
	AccountLoading    *ui.Signal[bool]
	AccountMoreBusy   *ui.Signal[bool]
	AccountError      *ui.Signal[string]
	AccountProfile    *ui.Signal[*twitter.AccountProfile]
	AccountAvatar     *ui.Signal[ui.ImageSource]
	AccountCursor     *ui.Signal[string]
	AccountRows       *ui.Signal[[]*MediaRow]
	AccountTypeFlt    *ui.Signal[int]    // FilterAll / FilterVideo / FilterGIF / FilterPhoto
	AccountDurFlt     *ui.Signal[string] // 全部时长 / 短视频 / 中等 / 长视频
	AccountResFlt     *ui.Signal[string] // 全部分辨率 / ≥ 720p / ≥ 1080p
	AccountSort       *ui.Signal[string] // 最新发布 / 最多点赞 / 最多播放 / 最长时长
	AccountKeyword    *ui.Signal[string]
	AccountSelRev     *ui.Signal[int]
	AccountFilterOpen *ui.Signal[bool] // Mobile Material 3 filter bottom sheet
	LinkOptionsOpen   *ui.Signal[bool] // Mobile Material 3 link download preferences bottom sheet

	// In-app preview modal/sheet state (managed in preview_state.go).
	PreviewOpen        *ui.Signal[bool]
	PreviewRow         *ui.Signal[*MediaRow]
	PreviewPlayer      *ui.Signal[*ui.VideoPlayer]
	PreviewMobileView  *ui.Signal[MobileVideoHandle]
	PreviewMobileState *ui.Signal[MobilePlayerState]
	PreviewMobileMuted *ui.Signal[bool]
	PreviewPhoto       *ui.Signal[ui.ImageSource]
	PreviewGallery     *ui.Signal[[]*MediaRow]
	PreviewPage        *ui.Signal[int]
	PreviewLoading     *ui.Signal[bool]
	PreviewFallback    *ui.Signal[string]
	PreviewVariant     *ui.Signal[string]

	// User settings signals.
	OutputDir      *ui.Signal[string]
	DefaultQuality *ui.Signal[string]
	DefaultGIFMode *ui.Signal[string]
	GIFPresetLabel *ui.Signal[string]
	IncludeQuote   *ui.Signal[bool]
	Concurrency    *ui.Signal[string]
	MediaFilter    *ui.Signal[int]
	SplitRatio     *ui.Signal[float32]
	DarkMode       *ui.Signal[int] // 0 = 跟随系统, 1 = 浅色, 2 = 深色

	// Settings dialog/sheet & Network/GIF engine options.
	SettingsOpen    *ui.Signal[bool]
	ProxyModeLabel  *ui.Signal[string]
	ProxyCustomURL  *ui.Signal[string]
	ProxyStatusText *ui.Signal[string]
	ProxyErrorText  *ui.Signal[string]
	GIFEngineLabel  *ui.Signal[string]
	GIFEngineStatus *ui.Signal[string]
	GIFReady        *ui.Signal[bool]
	FFmpegInputPath *ui.Signal[string]
	FFmpegPath      *ui.Signal[string]
	ClipboardWatch  *ui.Signal[bool]

	// Download queue state.
	QueueRows     *ui.Signal[[]*QueueRow]
	QueueRevision *ui.Signal[int]

	// Internal synchronization for UI context & goroutines.
	mu                 sync.Mutex
	uiCtx              *ui.Context
	queueByID          map[string]*QueueRow
	lastSniffed        string
	lastCopiedURL      string
	pendingExternalRaw string
	keepRunningStop    func()
	parseSeq           atomic.Uint64
	failSeq            atomic.Uint64
	accountSeq         atomic.Uint64
	previewSeq         atomic.Uint64
	parseMu            sync.Mutex
	parseStop          context.CancelFunc
	accountMu          sync.Mutex
	accountStop        context.CancelFunc
	thumbMu            sync.Mutex
	thumbStop          context.CancelFunc
	thumbCtx           context.Context
	previewProxyStop   func()
	supportsFolder     bool
}

// New constructs an App ready to attach to a MyGo window (Windows/Desktop/Android) or ui.NewTester.
func New(opts Options) *App {
	cfgStore := opts.ConfigStore
	saved := config.Defaults()
	if cfgStore != nil {
		if loaded, err := cfgStore.Load(); err == nil {
			saved = loaded
		}
	}

	proxyRouter := opts.ProxyRouter
	if proxyRouter == nil {
		proxyRouter = netutil.NewProxyRouter(netutil.ProxyMode(saved.ProxyMode), saved.ProxyURL)
	}

	gifConverter := opts.GIFConverter
	if gifConverter == nil {
		gifConverter = gifconv.NewConverter()
		if saved.FFmpegPath != "" {
			gifConverter.SetCustomPath(saved.FFmpegPath)
		}
		if saved.GIFEngine != "" {
			gifConverter.SetEngine(gifconv.Engine(saved.GIFEngine))
		}
	}

	var defaultRes *twitter.Resolver
	resolver := opts.Resolver
	if resolver == nil {
		defaultRes = twitter.NewResolver(
			twitter.WithHTTPClient(proxyRouter.NewHTTPClient(20 * time.Second)),
		)
		resolver = defaultRes
	}

	accountFetcher := opts.AccountFetcher
	if accountFetcher == nil {
		if defaultRes != nil {
			accountFetcher = defaultRes
		} else if af, ok := resolver.(AccountMediaFetcher); ok {
			accountFetcher = af
		} else {
			accountFetcher = twitter.NewResolver(
				twitter.WithHTTPClient(proxyRouter.NewHTTPClient(20 * time.Second)),
			)
		}
	}

	hlsClient := proxyRouter.NewHLSHTTPClient()
	previewClient := proxyRouter.NewHTTPClient(0)

	dlManager := opts.Downloader
	if dlManager == nil {
		hlsWorkers := 12
		if opts.Platform.IsMobile {
			hlsWorkers = 6
		}
		dlManager = downloader.NewManager(
			downloader.WithHTTPClient(proxyRouter.NewHTTPClient(0)),
			downloader.WithHLSHTTPClient(hlsClient),
			downloader.WithHLSConcurrency(hlsWorkers),
			downloader.WithGIFConverter(gifConverter),
			downloader.WithConcurrency(parseConcurrency(saved.Concurrency)),
		)
	}

	thumbClient := proxyRouter.NewHTTPClient(20 * time.Second)
	if tr, ok := thumbClient.Transport.(http.RoundTripper); ok && tr != nil {
		thumbClient.Transport = userAgentRoundTripper{
			base: tr,
			ua:   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) XFlow/2.3.3",
		}
	}

	customThumbLoader := opts.LoadThumbnail != nil
	loadThumb := opts.LoadThumbnail
	loadPreviewImg := opts.LoadThumbnail
	if !customThumbLoader {
		netimage.SetClient(thumbClient)
		loadThumb = defaultThumbnailLoader(thumbClient, 480)
		loadPreviewImg = defaultThumbnailLoader(thumbClient, 1920)
	}

	openVid := opts.OpenVideo
	if openVid == nil {
		openVid = defaultVideoOpener
	}

	outDir := strings.TrimSpace(saved.OutputDir)
	if outDir == "" {
		outDir = strings.TrimSpace(opts.OutputDir)
	}
	if outDir == "" {
		outDir = DefaultOutputDir()
	}

	gifReady := gifConverter.Available()
	defaultGIFMode := saved.DefaultGIFMode
	if defaultGIFMode != GIFModeGIF && defaultGIFMode != GIFModeMP4 {
		defaultGIFMode = GIFModeGIF
	}
	if !gifReady {
		defaultGIFMode = GIFModeMP4
	}

	gifPreset := saved.GIFPreset
	if gifPreset == "" {
		gifPreset = gifconv.PresetBalanced.DisplayLabel()
	}

	activeMode, activeCustom := proxyRouter.Settings()
	thumbCtx, thumbStop := context.WithCancel(context.Background())

	a := &App{
		resolver:          resolver,
		accountFetcher:    accountFetcher,
		authService:       opts.AuthService,
		dlManager:         dlManager,
		gifConv:           gifConverter,
		proxyRouter:       proxyRouter,
		hlsClient:         hlsClient,
		previewClient:     previewClient,
		cfgStore:          cfgStore,
		loadThumb:         loadThumb,
		loadPreviewImg:    loadPreviewImg,
		customThumbLoader: customThumbLoader,
		openVideo:         openVid,
		platform:          opts.Platform,
		supportsFolder:    opts.Platform.SupportsFolder || opts.Platform.PickDirectory != nil,

		ActiveTab:   ui.NewSignal(TabLinks),
		IsMaximized: ui.NewSignal(false),

		AuthLoggedIn:    ui.NewSignal(false),
		AuthScreenName:  ui.NewSignal(saved.AuthScreenName),
		AuthBusy:        ui.NewSignal(false),
		AuthDialogOpen:  ui.NewSignal(false),
		AuthManualOpen:  ui.NewSignal(false),
		AuthCookieInput: ui.NewSignal(""),
		AuthErrorText:   ui.NewSignal(""),

		InputText:     ui.NewSignal(""),
		Parsing:       ui.NewSignal(false),
		ParseProgress: ui.NewSignal(""),
		Tweets:        ui.NewSignalFunc([]*ParsedTweetEntry(nil), slices.Equal),
		ParseFailures: ui.NewSignalFunc([]ParseFailure(nil), func(x, y []ParseFailure) bool {
			return slices.Equal(x, y)
		}),

		AccountInput:      ui.NewSignal(""),
		AccountLoading:    ui.NewSignal(false),
		AccountMoreBusy:   ui.NewSignal(false),
		AccountError:      ui.NewSignal(""),
		AccountProfile:    ui.NewSignal[*twitter.AccountProfile](nil),
		AccountAvatar:     ui.NewSignal[ui.ImageSource](nil),
		AccountCursor:     ui.NewSignal(""),
		AccountRows:       ui.NewSignalFunc([]*MediaRow(nil), slices.Equal),
		AccountTypeFlt:    ui.NewSignal(FilterAll),
		AccountDurFlt:     ui.NewSignal(DurFilterAll),
		AccountResFlt:     ui.NewSignal(ResFilterAll),
		AccountSort:       ui.NewSignal(SortNewest),
		AccountKeyword:    ui.NewSignal(""),
		AccountSelRev:     ui.NewSignal(0),
		AccountFilterOpen: ui.NewSignal(false),
		LinkOptionsOpen:   ui.NewSignal(false),

		PreviewOpen:        ui.NewSignal(false),
		PreviewRow:         ui.NewSignal[*MediaRow](nil),
		PreviewPlayer:      ui.NewSignal[*ui.VideoPlayer](nil),
		PreviewMobileView:  ui.NewSignal[MobileVideoHandle](nil),
		PreviewMobileState: ui.NewSignal(MobilePlayerState{}),
		PreviewMobileMuted: ui.NewSignal(false),
		PreviewPhoto:       ui.NewSignal[ui.ImageSource](nil),
		PreviewGallery:     ui.NewSignalFunc([]*MediaRow(nil), slices.Equal),
		PreviewPage:        ui.NewSignal(0),
		PreviewLoading:     ui.NewSignal(false),
		PreviewFallback:    ui.NewSignal(""),
		PreviewVariant:     ui.NewSignal(""),

		OutputDir:      ui.NewSignal(outDir),
		DefaultQuality: ui.NewSignal(saved.DefaultQuality),
		DefaultGIFMode: ui.NewSignal(defaultGIFMode),
		GIFPresetLabel: ui.NewSignal(gifPreset),
		IncludeQuote:   ui.NewSignal(saved.IncludeQuote),
		Concurrency:    ui.NewSignal(saved.Concurrency),
		MediaFilter:    ui.NewSignal(FilterAll),
		SplitRatio:     ui.NewSignal[float32](58),
		DarkMode:       ui.NewSignal(saved.ThemeMode),

		SettingsOpen:    ui.NewSignal(false),
		ProxyModeLabel:  ui.NewSignal(activeMode.DisplayLabel()),
		ProxyCustomURL:  ui.NewSignal(activeCustom),
		ProxyStatusText: ui.NewSignal(proxyRouter.ActiveSummary("https://api.fxtwitter.com")),
		ProxyErrorText:  ui.NewSignal(""),
		GIFEngineLabel:  ui.NewSignal(gifEngineToLabel(gifconv.Engine(saved.GIFEngine))),
		GIFEngineStatus: ui.NewSignal(gifConverter.EngineSummary()),
		GIFReady:        ui.NewSignal(gifReady),
		FFmpegInputPath: ui.NewSignal(saved.FFmpegPath),
		FFmpegPath:      ui.NewSignal(gifConverter.Path()),
		ClipboardWatch:  ui.NewSignal(saved.ClipboardWatch),

		QueueRows:     ui.NewSignalFunc([]*QueueRow(nil), slices.Equal),
		QueueRevision: ui.NewSignal(0),

		queueByID: make(map[string]*QueueRow),
		thumbCtx:  thumbCtx,
		thumbStop: thumbStop,
	}

	dlManager.SetOnUpdate(a.handleDownloadUpdate)
	return a
}

// DefaultOutputDir returns ~/Downloads/X-Downloads (or current working directory as fallback).
func DefaultOutputDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if cwd, cerr := os.Getwd(); cerr == nil {
			return filepath.Join(cwd, "downloads")
		}
		return "downloads"
	}
	return filepath.Join(home, "Downloads", "X-Downloads")
}

// Close cancels background parsing, account fetching, preview players, thumbnail loading, and downloads.
func (a *App) Close() {
	a.releasePreviewResources()

	a.mu.Lock()
	stopKeep := a.keepRunningStop
	a.keepRunningStop = nil
	a.mu.Unlock()
	if stopKeep != nil {
		stopKeep()
	}

	a.parseMu.Lock()
	if a.parseStop != nil {
		a.parseStop()
		a.parseStop = nil
	}
	a.parseMu.Unlock()

	a.accountMu.Lock()
	if a.accountStop != nil {
		a.accountStop()
		a.accountStop = nil
	}
	a.accountMu.Unlock()

	a.thumbMu.Lock()
	if a.thumbStop != nil {
		a.thumbStop()
	}
	a.thumbMu.Unlock()

	if a.authService != nil {
		a.authService.Close()
	}
	if a.dlManager != nil {
		a.dlManager.Close()
	}
}

func (a *App) bindContext(c *ui.Context) {
	a.mu.Lock()
	a.uiCtx = c
	pending := a.pendingExternalRaw
	a.pendingExternalRaw = ""
	a.mu.Unlock()
	if pending != "" && c != nil {
		c.Post(func() {
			a.IngestExternalURLs(pending)
		})
	}
}

// Haptic triggers a subtle platform haptic tick on mobile devices (no-op on desktop).
func (a *App) Haptic(kind string) {
	if a.platform.Haptic != nil {
		a.platform.Haptic(kind)
	}
}

// IsMobile reports whether the app is running on a mobile OS (Android / iOS).
func (a *App) IsMobile() bool {
	return a.platform.IsMobile
}

func (a *App) postToUI(fn func()) {
	a.mu.Lock()
	c := a.uiCtx
	a.mu.Unlock()
	if c != nil {
		c.Post(fn)
	}
}

// Window control actions for the custom frameless title bar.
func (a *App) MinimizeWindow() {
	if a.platform.MinimizeWindow != nil {
		a.platform.MinimizeWindow()
	}
}

func (a *App) ToggleMaximizeWindow() {
	if a.platform.ToggleMaximize != nil {
		a.IsMaximized.Set(a.platform.ToggleMaximize())
	}
}

func (a *App) CloseWindow() {
	if a.platform.CloseWindow != nil {
		a.platform.CloseWindow()
	}
}

// SaveConfig persists current user settings to disk if a config.Store is attached.
func (a *App) SaveConfig() {
	_ = a.saveConfigErr()
}

func (a *App) saveConfigErr() error {
	if a.cfgStore == nil {
		return nil
	}
	mode, customURL := a.proxyRouter.Settings()
	cfg := config.Settings{
		OutputDir:      strings.TrimSpace(a.OutputDir.Peek()),
		ProxyMode:      string(mode),
		ProxyURL:       customURL,
		GIFEngine:      string(gifEngineFromLabel(a.GIFEngineLabel.Peek())),
		FFmpegPath:     strings.TrimSpace(a.FFmpegInputPath.Peek()),
		DefaultQuality: a.DefaultQuality.Peek(),
		DefaultGIFMode: a.DefaultGIFMode.Peek(),
		GIFPreset:      a.GIFPresetLabel.Peek(),
		IncludeQuote:   a.IncludeQuote.Peek(),
		Concurrency:    a.Concurrency.Peek(),
		ClipboardWatch: a.ClipboardWatch.Peek(),
		ThemeMode:      a.DarkMode.Peek(),
		AuthScreenName: a.AuthScreenName.Peek(),
	}
	return a.cfgStore.Save(cfg)
}

// ApplyConcurrency updates the downloader worker pool limit based on the Concurrency dropdown.
func (a *App) ApplyConcurrency(label string) {
	a.dlManager.SetConcurrency(parseConcurrency(label))
}

func parseConcurrency(label string) int {
	switch label {
	case Conc1:
		return 1
	case Conc2:
		return 2
	case Conc5:
		return 5
	default:
		return 3
	}
}

func gifEngineToLabel(e gifconv.Engine) string {
	switch e {
	case gifconv.EngineNative:
		return GIFEngineNativeLabel
	case gifconv.EngineFFmpeg:
		return GIFEngineFFmpegLabel
	default:
		return GIFEngineAutoLabel
	}
}

func gifEngineFromLabel(label string) gifconv.Engine {
	switch {
	case strings.Contains(label, "仅使用内置"):
		return gifconv.EngineNative
	case strings.Contains(label, "外部 ffmpeg"):
		return gifconv.EngineFFmpeg
	default:
		return gifconv.EngineAuto
	}
}

// ApplyGIFEngine applies the selected GIF transcode engine and updates UI status pills.
func (a *App) ApplyGIFEngine(label string) {
	eng := gifEngineFromLabel(label)
	a.gifConv.SetEngine(eng)
	a.GIFReady.Set(a.gifConv.Available())
	a.GIFEngineStatus.Set(a.gifConv.EngineSummary())
	a.SaveConfig()
}

// OpenSettings opens the settings dialog and refreshes detected system proxy & GIF engine status.
func (a *App) OpenSettings() {
	a.ProxyErrorText.Set("")
	a.ProxyStatusText.Set(a.proxyRouter.ActiveSummary("https://api.fxtwitter.com"))
	a.GIFReady.Set(a.gifConv.Available())
	a.GIFEngineStatus.Set(a.gifConv.EngineSummary())
	a.SettingsOpen.Set(true)
}

// ApplyProxySettings validates and applies the selected proxy mode and custom URL immediately.
func (a *App) ApplyProxySettings() {
	c := ui.Current()
	mode := netutil.ModeFromLabel(a.ProxyModeLabel.Peek())
	rawURL := strings.TrimSpace(a.ProxyCustomURL.Peek())

	if err := a.proxyRouter.Configure(mode, rawURL); err != nil {
		a.ProxyErrorText.Set(err.Error())
		return
	}
	if a.authService != nil {
		_ = a.authService.SyncProxy()
	}
	a.ProxyErrorText.Set("")
	summary := a.proxyRouter.ActiveSummary("https://api.fxtwitter.com")
	a.ProxyStatusText.Set(summary)
	a.SaveConfig()
	showToast(c, "网络代理已生效："+summary)
}

// RefreshFFmpeg applies the optional custom ffmpeg input path (or auto-detects when empty).
func (a *App) RefreshFFmpeg() {
	c := ui.Current()
	custom := strings.TrimSpace(a.FFmpegInputPath.Peek())
	resolved := a.gifConv.SetCustomPath(custom)
	a.FFmpegPath.Set(resolved)
	a.GIFReady.Set(a.gifConv.Available())
	a.GIFEngineStatus.Set(a.gifConv.EngineSummary())
	a.SaveConfig()
	if resolved != "" {
		showToast(c, "已检测到可选 ffmpeg："+filepath.Base(resolved))
	} else if a.gifConv.Available() {
		showToast(c, "未检测到外部 ffmpeg，将使用内置免 ffmpeg 引擎")
	} else {
		showErrorToast(c, "未找到可用的 ffmpeg", "可安装 ffmpeg（"+gifconv.InstallHint()+"）或切换为内置引擎")
	}
}

// PickFFmpegFile opens a native file dialog to choose optional ffmpeg.exe.
func (a *App) PickFFmpegFile() {
	c := ui.Current()
	if a.platform.PickFFmpegFile == nil {
		return
	}
	cur := a.FFmpegInputPath.Peek()
	go func() {
		chosen, err := a.platform.PickFFmpegFile(cur)
		if err != nil {
			c.Post(func() {
				showErrorToast(c, "选择 ffmpeg 失败", err.Error())
			})
			return
		}
		if strings.TrimSpace(chosen) == "" {
			return
		}
		c.Post(func() {
			a.FFmpegInputPath.Set(chosen)
			a.RefreshFFmpeg()
		})
	}()
}

// HandleClipboardChange responds to OS clipboard changes when ClipboardWatch is enabled.
func (a *App) HandleClipboardChange(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	a.postToUI(func() {
		if !a.ClipboardWatch.Peek() {
			return
		}
		a.mu.Lock()
		sameAsCopied := trimmed == a.lastCopiedURL
		sameAsSniffed := trimmed == a.lastSniffed
		a.mu.Unlock()
		if sameAsCopied || sameAsSniffed {
			return
		}

		refs := twitter.ExtractRefs(trimmed)
		if len(refs) == 0 {
			return
		}
		a.mu.Lock()
		a.lastSniffed = trimmed
		a.mu.Unlock()

		cur := strings.TrimSpace(a.InputText.Peek())
		if cur == "" {
			a.InputText.Set(trimmed)
		} else if !strings.Contains(cur, trimmed) {
			a.InputText.Set(cur + "\n" + trimmed)
		}
		a.ActiveTab.Set(TabLinks)
		if a.uiCtx != nil {
			showToast(a.uiCtx, fmt.Sprintf("已自动捕获剪贴板中的 %d 条推特链接", len(refs)))
		}
	})
}

// IngestExternalURLs accepts tweet or profile URLs from Windows second-instance CLI arguments or Android Share intents.
func (a *App) IngestExternalURLs(raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	refs := twitter.ExtractRefs(trimmed)
	var handle string
	if len(refs) == 0 {
		if h, err := twitter.ParseAccountHandle(trimmed); err == nil && h != "" {
			handle = h
		}
	}
	if len(refs) == 0 && handle == "" {
		return
	}

	a.mu.Lock()
	c := a.uiCtx
	if c == nil {
		a.pendingExternalRaw = trimmed
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	c.Post(func() {
		a.Haptic("selection")
		if len(refs) > 0 {
			a.ActiveTab.Set(TabLinks)
			a.InputText.Set(trimmed)
			if !a.Parsing.Peek() {
				a.parseRefs(c, refs)
			}
			return
		}
		a.ActiveTab.Set(TabAccount)
		a.AccountInput.Set("@" + handle)
		if !a.AccountLoading.Peek() {
			a.fetchAccountWithContext(c)
		}
	})
}

func showToast(c *ui.Context, title string) {
	c.AddToast(ui.Toast{ID: "status", Title: title})
}

func showErrorToast(c *ui.Context, title, desc string) {
	c.AddToast(ui.Toast{ID: "status", Title: title, Description: desc, Type: "error"})
}

// PasteFromClipboard appends clipboard text into the URL input box.
func (a *App) PasteFromClipboard() {
	c := ui.Current()
	text := strings.TrimSpace(c.Clipboard().Text())
	if text == "" {
		showToast(c, "剪贴板为空")
		return
	}
	cur := strings.TrimSpace(a.InputText.Peek())
	if cur == "" {
		a.InputText.Set(text)
	} else {
		a.InputText.Set(cur + "\n" + text)
	}
	refs := twitter.ExtractRefs(text)
	if len(refs) > 0 {
		showToast(c, fmt.Sprintf("已粘贴并识别 %d 条推文链接", len(refs)))
	} else {
		showToast(c, "已从剪贴板粘贴内容")
	}
}

// ClearInput clears the link input box.
func (a *App) ClearInput() {
	a.InputText.Set("")
}

// ParseInput parses all links in InputText concurrently and appends resolved tweets.
func (a *App) ParseInput() {
	c := ui.Current()
	raw := strings.TrimSpace(a.InputText.Peek())
	if raw == "" {
		showToast(c, "请先粘贴一条或多条 X / Twitter 推文链接")
		return
	}

	refs := twitter.ExtractRefs(raw)
	if len(refs) == 0 {
		showErrorToast(c, "未识别到有效链接", "支持 x.com 推文/直播回放 (/i/broadcasts/...)、twitter.com、pscp.tv、t.co 或 15-22 位推文 ID")
		return
	}

	a.parseRefs(c, refs)
}

// RetryParseFailure retries a single failed parse entry.
func (a *App) RetryParseFailure(id string) {
	c := ui.Current()
	var target *ParseFailure
	current := a.ParseFailures.Peek()
	remaining := make([]ParseFailure, 0, len(current))
	for _, f := range current {
		if f.ID == id && target == nil {
			cp := f
			target = &cp
			continue
		}
		remaining = append(remaining, f)
	}
	if target == nil {
		return
	}
	a.ParseFailures.Set(remaining)
	a.parseRefs(c, []twitter.TweetRef{target.Ref})
}

// DismissParseFailure removes a failure alert card.
func (a *App) DismissParseFailure(id string) {
	current := a.ParseFailures.Peek()
	out := make([]ParseFailure, 0, len(current))
	for _, f := range current {
		if f.ID != id {
			out = append(out, f)
		}
	}
	a.ParseFailures.Set(out)
}

type shortURLExpander interface {
	ExpandShortURL(ctx context.Context, shortURL string) (twitter.TweetRef, error)
}

func (a *App) parseRefs(c *ui.Context, refs []twitter.TweetRef) {
	seq := a.parseSeq.Add(1)

	a.parseMu.Lock()
	if a.parseStop != nil {
		a.parseStop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.parseStop = cancel
	a.parseMu.Unlock()

	a.Parsing.Set(true)
	a.ParseProgress.Set(fmt.Sprintf("正在解析 0 / %d…", len(refs)))

	defaultMaxH := maxHeightFromQuality(a.DefaultQuality.Peek())
	defaultGIFIdx := 0
	if a.DefaultGIFMode.Peek() == GIFModeMP4 || !a.GIFReady.Peek() {
		defaultGIFIdx = 1
	}
	loggedIn := a.AuthLoggedIn.Peek()

	go func() {
		defer cancel()

		type outcome struct {
			ref   twitter.TweetRef
			tweet *twitter.Tweet
			err   error
		}
		results := make([]outcome, len(refs))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		var doneCount atomic.Int32
		var authExpired atomic.Bool

		for i, ref := range refs {
			wg.Add(1)
			go func(idx int, r twitter.TweetRef) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = outcome{ref: r, err: ctx.Err()}
					return
				}

				var (
					tw  *twitter.Tweet
					err error
				)
				if loggedIn {
					if a.authService == nil {
						err = fmt.Errorf("当前环境未初始化 X 登录态解析服务，请重启应用或退出登录后重试")
					} else {
						targetRef := r
						if !targetRef.HasTarget() && targetRef.ShortURL != "" {
							if exp, ok := a.resolver.(shortURLExpander); ok {
								expanded, expErr := exp.ExpandShortURL(ctx, targetRef.ShortURL)
								if expErr != nil {
									err = fmt.Errorf("展开短链接失败 (%s): %w", targetRef.ShortURL, expErr)
								} else {
									targetRef = expanded
								}
							} else {
								err = fmt.Errorf("无法展开短链接 %s（请粘贴完整 x.com 推文或直播链接）", targetRef.ShortURL)
							}
						}
						if err == nil {
							tw, err = a.authService.ResolveTweet(ctx, targetRef)
							if errors.Is(err, ErrAuthExpired) {
								authExpired.Store(true)
							}
						}
					}
				} else {
					tw, err = a.resolver.ResolveRef(ctx, r)
				}
				results[idx] = outcome{ref: r, tweet: tw, err: err}
				n := doneCount.Add(1)
				c.Post(func() {
					if a.parseSeq.Load() == seq {
						a.ParseProgress.Set(fmt.Sprintf("正在解析 %d / %d…", n, len(refs)))
					}
				})
			}(i, ref)
		}
		wg.Wait()

		if ctx.Err() != nil {
			return
		}

		c.Post(func() {
			if a.parseSeq.Load() != seq {
				return
			}
			a.Parsing.Set(false)
			a.ParseProgress.Set("")

			if authExpired.Load() {
				a.AuthLoggedIn.Set(false)
				a.AuthScreenName.Set("")
				a.SaveConfig()
				showErrorToast(c, "X 登录已过期", "请点击顶部「登录 X」一键重新登录")
			}

			existing := a.Tweets.Peek()
			byID := make(map[string]bool, len(existing))
			for _, e := range existing {
				byID[e.Tweet.ID] = true
			}

			addedTweets := make([]*ParsedTweetEntry, 0, len(results))
			newFailures := append([]ParseFailure(nil), a.ParseFailures.Peek()...)
			mediaCount := 0

			for _, res := range results {
				if res.err != nil {
					newFailures = append(newFailures, ParseFailure{
						ID:       fmt.Sprintf("err-%d", a.failSeq.Add(1)),
						RawInput: res.ref.RawInput,
						Ref:      res.ref,
						Message:  res.err.Error(),
					})
					continue
				}
				if res.tweet == nil {
					continue
				}
				allMedia := res.tweet.AllMedia(true)
				if len(allMedia) == 0 {
					newFailures = append(newFailures, ParseFailure{
						ID:       fmt.Sprintf("err-%d", a.failSeq.Add(1)),
						RawInput: res.ref.RawInput,
						Ref:      res.ref,
						Message:  "该推文未包含视频、GIF 或图片媒体",
					})
					continue
				}
				if byID[res.tweet.ID] {
					continue
				}
				byID[res.tweet.ID] = true

				entry := buildParsedTweetEntry(res.tweet, defaultMaxH, defaultGIFIdx)
				addedTweets = append(addedTweets, entry)
				mediaCount += len(entry.Rows)
			}

			if len(addedTweets) > 0 {
				merged := make([]*ParsedTweetEntry, 0, len(addedTweets)+len(existing))
				merged = append(merged, addedTweets...)
				merged = append(merged, existing...)
				a.Tweets.Set(merged)
				for _, entry := range addedTweets {
					for _, row := range entry.Rows {
						a.fetchThumbnailAsync(c, row)
					}
				}
			}
			a.ParseFailures.Set(newFailures)

			if len(addedTweets) > 0 {
				showToast(c, fmt.Sprintf("成功解析 %d 条推文，共发现 %d 个媒体项", len(addedTweets), mediaCount))
			} else if len(newFailures) > 0 && !authExpired.Load() {
				if loggedIn {
					showErrorToast(c, "登录态解析未获取到可下载媒体", newFailures[len(newFailures)-1].Message)
				} else {
					showErrorToast(c, "解析未获取到可下载媒体", "如遇网络超时，请点击顶部「设置」检查系统或自定义代理")
				}
			} else if !authExpired.Load() {
				showToast(c, "这些推文已在解析列表中")
			}
		})
	}()
}

func buildMediaRowsForTweet(tw *twitter.Tweet, includeQuote bool, defaultMaxH int, defaultGIFIdx int, prefix string) []*MediaRow {
	all := tw.AllMedia(includeQuote)
	rows := make([]*MediaRow, 0, len(all))
	for i, m := range all {
		labels := make([]string, 0, len(m.Variants))
		for _, v := range m.Variants {
			labels = append(labels, v.Label)
		}
		preferred := m.SelectVariantByMaxHeight(defaultMaxH)
		rowKey := fmt.Sprintf("%s%s:%s:%d:%t", prefix, tw.ID, m.ID, i, m.FromQuote)
		rows = append(rows, &MediaRow{
			Key:             rowKey,
			TweetText:       tw.Text,
			TweetURL:        tw.URL,
			Likes:           tw.Likes,
			Views:           tw.Views,
			CreatedAt:       tw.CreatedAt,
			CreatedTS:       tw.CreatedTimestamp,
			Item:            m,
			VariantLabels:   labels,
			SelectedVariant: ui.NewSignal(preferred.Label),
			GIFModeIdx:      ui.NewSignal(defaultGIFIdx),
			Selected:        ui.NewSignal(false),
			Thumb:           ui.NewSignal[ui.ImageSource](nil),
		})
	}
	return rows
}

func buildParsedTweetEntry(tw *twitter.Tweet, defaultMaxH int, defaultGIFIdx int) *ParsedTweetEntry {
	return &ParsedTweetEntry{
		Key:   tw.ID,
		Tweet: tw,
		Rows:  buildMediaRowsForTweet(tw, true, defaultMaxH, defaultGIFIdx, "link:"),
	}
}

type userAgentRoundTripper struct {
	base http.RoundTripper
	ua   string
}

func (u userAgentRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.Header.Get("User-Agent") == "" {
		clone.Header.Set("User-Agent", u.ua)
	}
	return u.base.RoundTrip(clone)
}

// thumbnailURLForCard requests Twitter/X CDN's 680px "small" variant for card thumbnails instead
// of downloading full 4K originals. Download variant URLs are never modified.
func thumbnailURLForCard(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Hostname(), "pbs.twimg.com") {
		return trimmed
	}
	p := u.Path
	if !strings.HasPrefix(p, "/media/") &&
		!strings.HasPrefix(p, "/ext_tw_video_thumb/") &&
		!strings.HasPrefix(p, "/amplify_video_thumb/") &&
		!strings.HasPrefix(p, "/tweet_video_thumb/") {
		return trimmed
	}
	q := u.Query()
	q.Set("name", "small")
	u.RawQuery = q.Encode()
	return u.String()
}

func (a *App) fetchThumbnailAsync(c *ui.Context, row *MediaRow) {
	if row == nil || row.Item.ThumbnailURL == "" || !row.ThumbLoaded.CompareAndSwap(false, true) {
		return
	}
	urlStr := thumbnailURLForCard(row.Item.ThumbnailURL)
	ctx := a.thumbCtx
	go func() {
		img, err := a.loadThumb(ctx, urlStr)
		if err != nil || img == nil || ctx.Err() != nil {
			return
		}
		c.Post(func() {
			row.Thumb.Set(img)
		})
	}()
}

func defaultThumbnailLoader(client *http.Client, maxSide int) ThumbnailLoader {
	sem := make(chan struct{}, 6)
	return func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) XFlow/2.1.5")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("thumbnail HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return nil, err
		}
		if maxSide > 0 {
			if bmp, err := ui.DecodeBitmapScaled(data, maxSide); err == nil {
				return bmp, nil
			}
		}
		return ui.DecodeImage(data)
	}
}

// MediaRowVisible reports whether a link-parsed media row matches active IncludeQuote & MediaFilter signals.
func (a *App) MediaRowVisible(row *MediaRow) bool {
	if row.Item.FromQuote && !a.IncludeQuote.Get() {
		return false
	}
	return matchesFilter(row.Item.Type, a.MediaFilter.Get())
}

// MediaRowVisiblePeek is the non-tracking version for handlers.
func (a *App) MediaRowVisiblePeek(row *MediaRow) bool {
	if row.Item.FromQuote && !a.IncludeQuote.Peek() {
		return false
	}
	return matchesFilter(row.Item.Type, a.MediaFilter.Peek())
}

func matchesFilter(t twitter.MediaType, filter int) bool {
	switch filter {
	case FilterVideo:
		return t == twitter.MediaVideo
	case FilterGIF:
		return t == twitter.MediaGIF
	case FilterPhoto:
		return t == twitter.MediaPhoto
	default:
		return true
	}
}

// ClearParsed removes all parsed tweets and parse errors, releasing decoded thumbnails immediately.
func (a *App) ClearParsed() {
	for _, entry := range a.Tweets.Peek() {
		for _, row := range entry.Rows {
			row.Thumb.Set(nil)
		}
	}
	a.Tweets.Set(nil)
	a.ParseFailures.Set(nil)
}

// RemoveTweet removes one tweet card from the parsed list and releases its thumbnails.
func (a *App) RemoveTweet(tweetID string) {
	cur := a.Tweets.Peek()
	out := make([]*ParsedTweetEntry, 0, len(cur))
	for _, e := range cur {
		if e.Key != tweetID {
			out = append(out, e)
		} else {
			for _, row := range e.Rows {
				row.Thumb.Set(nil)
			}
		}
	}
	a.Tweets.Set(out)
}

// EnqueueMedia adds a single media item (from either Link Parser or Account Explorer) to the download queue.
func (a *App) EnqueueMedia(row *MediaRow) {
	c := ui.Current()
	if row == nil {
		return
	}
	v := row.SelectedVariantValue()
	if v.URL == "" {
		showErrorToast(c, "未找到可用下载地址", "")
		return
	}

	convertGIF := row.Item.Type == twitter.MediaGIF && row.GIFModeIdx.Peek() == 0
	if convertGIF && !a.GIFReady.Peek() {
		showErrorToast(c, "GIF 转码引擎不可用", "请在设置中切换为「内置免 ffmpeg 引擎」或切换为「原画 MP4」直接保存")
		return
	}

	req := downloader.Request{
		TweetID:      row.Item.TweetID,
		AuthorHandle: row.Item.AuthorHandle,
		MediaIndex:   row.Item.Index,
		MediaType:    row.Item.Type,
		MediaURL:     v.URL,
		AudioURL:     v.AudioURL,
		Container:    v.Container,
		QualityTag:   v.QualityTag(),
		OutputDir:    a.OutputDir.Peek(),
		ConvertToGIF: convertGIF,
		GIFPreset:    gifconv.PresetFromLabel(a.GIFPresetLabel.Peek()),
	}

	snap := a.dlManager.Enqueue(req)
	a.ensureQueueRow(snap)
	showToast(c, fmt.Sprintf("已加入下载队列：%s", snap.Filename))
}

// EnqueueAllVisible adds every currently visible link-parsed media item to the download queue.
func (a *App) EnqueueAllVisible() {
	c := ui.Current()
	tweets := a.Tweets.Peek()
	var rows []*MediaRow
	for _, entry := range tweets {
		for _, row := range entry.Rows {
			if a.MediaRowVisiblePeek(row) {
				rows = append(rows, row)
			}
		}
	}
	a.enqueueRowsBatch(c, rows)
}

func (a *App) enqueueRowsBatch(c *ui.Context, rows []*MediaRow) {
	outDir := a.OutputDir.Peek()
	preset := gifconv.PresetFromLabel(a.GIFPresetLabel.Peek())
	gifOK := a.GIFReady.Peek()

	count := 0
	fallbackMP4 := 0
	for _, row := range rows {
		v := row.SelectedVariantValue()
		if v.URL == "" {
			continue
		}
		convertGIF := row.Item.Type == twitter.MediaGIF && row.GIFModeIdx.Peek() == 0
		if convertGIF && !gifOK {
			convertGIF = false
			fallbackMP4++
		}
		req := downloader.Request{
			TweetID:      row.Item.TweetID,
			AuthorHandle: row.Item.AuthorHandle,
			MediaIndex:   row.Item.Index,
			MediaType:    row.Item.Type,
			MediaURL:     v.URL,
			AudioURL:     v.AudioURL,
			Container:    v.Container,
			QualityTag:   v.QualityTag(),
			OutputDir:    outDir,
			ConvertToGIF: convertGIF,
			GIFPreset:    preset,
		}
		snap := a.dlManager.Enqueue(req)
		a.ensureQueueRow(snap)
		count++
	}

	if count == 0 {
		showToast(c, "当前没有可下载的媒体项")
		return
	}
	if fallbackMP4 > 0 {
		showToast(c, fmt.Sprintf("已加入 %d 个任务（%d 个 GIF 将保存为 MP4）", count, fallbackMP4))
	} else {
		showToast(c, fmt.Sprintf("已批量加入 %d 个下载任务", count))
	}
}

// CopyMediaURL copies the selected variant's direct CDN URL to the clipboard.
func (a *App) CopyMediaURL(row *MediaRow) {
	c := ui.Current()
	if row == nil {
		return
	}
	v := row.SelectedVariantValue()
	if v.URL == "" {
		return
	}
	a.mu.Lock()
	a.lastCopiedURL = v.URL
	a.mu.Unlock()
	c.WriteClipboard(v.URL)
	showToast(c, "已复制媒体直链到剪贴板")
}

// CancelJob cancels one active or queued download.
func (a *App) CancelJob(id string) {
	a.dlManager.Cancel(id)
}

// CancelAllJobs cancels every queued or running download.
func (a *App) CancelAllJobs() {
	a.dlManager.CancelAll()
}

// RetryJob retries a failed or canceled download.
func (a *App) RetryJob(id string) {
	a.dlManager.Retry(id)
}

// RemoveJob removes a finished, failed, or canceled job from the UI queue.
func (a *App) RemoveJob(id string) {
	if !a.dlManager.Remove(id) {
		return
	}
	a.mu.Lock()
	delete(a.queueByID, id)
	a.mu.Unlock()

	cur := a.QueueRows.Peek()
	out := make([]*QueueRow, 0, len(cur))
	for _, r := range cur {
		if r.ID != id {
			out = append(out, r)
		}
	}
	a.QueueRows.Set(out)
	a.QueueRevision.Update(func(v int) int { return v + 1 })
}

// ClearFinishedJobs removes all done/canceled/failed rows from the queue list.
func (a *App) ClearFinishedJobs() {
	cur := a.QueueRows.Peek()
	kept := make([]*QueueRow, 0, len(cur))
	for _, r := range cur {
		if r.Status.Peek().IsActive() {
			kept = append(kept, r)
			continue
		}
		a.dlManager.Remove(r.ID)
		a.mu.Lock()
		delete(a.queueByID, r.ID)
		a.mu.Unlock()
	}
	a.QueueRows.Set(kept)
	a.QueueRevision.Update(func(v int) int { return v + 1 })
}

// ChooseOutputDir opens the native directory picker on a background goroutine.
func (a *App) ChooseOutputDir() {
	c := ui.Current()
	if a.platform.PickDirectory == nil {
		return
	}
	current := a.OutputDir.Peek()
	go func() {
		chosen, err := a.platform.PickDirectory(current)
		if err != nil {
			c.Post(func() {
				showErrorToast(c, "选择目录失败", err.Error())
			})
			return
		}
		trimmed := strings.TrimSpace(chosen)
		if trimmed == "" {
			return
		}
		cleaned := filepath.Clean(trimmed)
		c.Post(func() {
			a.OutputDir.Set(cleaned)
			if saveErr := a.saveConfigErr(); saveErr != nil {
				showErrorToast(c, "保存目录配置写入失败", saveErr.Error())
				return
			}
			showToast(c, "保存目录已更新："+cleaned)
		})
	}()
}

// OpenOutputDir opens the configured output folder in the OS file manager.
func (a *App) OpenOutputDir() {
	c := ui.Current()
	dir := a.OutputDir.Peek()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		showErrorToast(c, "无法创建目录", err.Error())
		return
	}
	if a.platform.OpenPath != nil {
		if err := a.platform.OpenPath(dir); err != nil {
			showErrorToast(c, "打开目录失败", err.Error())
		}
	}
}

// OpenDownloadedFile opens a completed media file with the system default player (or Android ACTION_VIEW).
func (a *App) OpenDownloadedFile(row *QueueRow) {
	c := ui.Current()
	if row == nil {
		return
	}
	a.Haptic("light")
	if a.platform.OpenMedia != nil {
		mime := ""
		switch {
		case row.AsGIF && strings.HasSuffix(strings.ToLower(row.FilePath.Peek()), ".gif"):
			mime = "image/gif"
		case row.MediaType == twitter.MediaPhoto:
			mime = "image/*"
		default:
			mime = "video/*"
		}
		if err := a.platform.OpenMedia(row.MediaURI.Peek(), row.FilePath.Peek(), mime); err != nil {
			showErrorToast(c, "打开文件失败", err.Error())
		}
		return
	}
	if a.platform.OpenPath == nil {
		return
	}
	if err := a.platform.OpenPath(row.FilePath.Peek()); err != nil {
		showErrorToast(c, "打开文件失败", err.Error())
	}
}

// ShareDownloadedFile opens the mobile system Share Sheet for a completed download.
func (a *App) ShareDownloadedFile(row *QueueRow) {
	c := ui.Current()
	if row == nil {
		return
	}
	a.Haptic("light")
	if a.platform.ShareFile != nil {
		if err := a.platform.ShareFile(row.FilePath.Peek()); err != nil {
			showErrorToast(c, "分享失败", err.Error())
		}
		return
	}
	a.RevealDownloadedFile(row)
}

// RevealDownloadedFile highlights a completed media file in Explorer / Finder / Share sheet.
func (a *App) RevealDownloadedFile(row *QueueRow) {
	if row == nil || a.platform.ShowInFolder == nil {
		return
	}
	a.Haptic("light")
	a.platform.ShowInFolder(row.FilePath.Peek())
}

// CycleTheme toggles between System (0), Light (1), and Dark (2) themes.
func (a *App) CycleTheme() {
	next := (a.DarkMode.Peek() + 1) % 3
	a.SetThemeMode(next)
}

// SetThemeMode explicitly sets System (0), Light (1), or Dark (2) theme and persists it.
func (a *App) SetThemeMode(mode int) {
	if mode < 0 || mode > 2 {
		mode = 0
	}
	a.Haptic("selection")
	a.DarkMode.Set(mode)
	a.SaveConfig()
}

// ensureQueueRow creates a QueueRow on the main thread if it doesn't exist yet.
func (a *App) ensureQueueRow(snap downloader.Snapshot) *QueueRow {
	a.mu.Lock()
	row, ok := a.queueByID[snap.ID]
	if !ok {
		row = &QueueRow{
			ID:           snap.ID,
			MediaType:    snap.Request.MediaType,
			AsGIF:        snap.Request.ConvertToGIF,
			Filename:     ui.NewSignal(snap.Filename),
			FilePath:     ui.NewSignal(snap.FilePath),
			MediaURI:     ui.NewSignal(""),
			GallerySaved: ui.NewSignal(false),
			Status:       ui.NewSignal(snap.Status),
			Progress:     ui.NewSignal(snap.ProgressFraction()),
			DetailText:   ui.NewSignal(formatQueueDetail(snap)),
			ErrorText:    ui.NewSignal(snap.Error),
		}
		a.queueByID[snap.ID] = row
		a.mu.Unlock()

		cur := a.QueueRows.Peek()
		next := make([]*QueueRow, 0, len(cur)+1)
		next = append(next, row)
		next = append(next, cur...)
		a.QueueRows.Set(next)
		a.QueueRevision.Update(func(v int) int { return v + 1 })
		return row
	}
	a.mu.Unlock()
	return row
}

// handleDownloadUpdate is called from downloader worker goroutines; it posts signal updates onto the UI thread.
func (a *App) handleDownloadUpdate(snap downloader.Snapshot) {
	a.postToUI(func() {
		row := a.ensureQueueRow(snap)
		prevStatus := row.Status.Peek()
		row.Filename.Set(snap.Filename)
		row.FilePath.Set(snap.FilePath)
		row.Status.Set(snap.Status)
		row.Progress.Set(snap.ProgressFraction())
		if !row.GallerySaved.Peek() {
			row.DetailText.Set(formatQueueDetail(snap))
		}
		row.ErrorText.Set(snap.Error)

		if prevStatus != snap.Status {
			a.QueueRevision.Update(func(v int) int { return v + 1 })
			a.syncKeepRunningLocked()

			if snap.Status == downloader.StatusDone {
				a.Haptic("success")
				if a.platform.ExportMedia != nil && !row.GallerySaved.Peek() {
					a.exportToGalleryAsync(row, snap)
				}
				if a.platform.Notify != nil && !a.hasActiveDownloadsPeek() {
					a.platform.Notify("下载完成", fmt.Sprintf("已保存 %s", snap.Filename))
				}
			} else if snap.Status == downloader.StatusFailed {
				a.Haptic("error")
			}
		}
	})
}

func (a *App) exportToGalleryAsync(row *QueueRow, snap downloader.Snapshot) {
	exportFn := a.platform.ExportMedia
	if exportFn == nil || snap.FilePath == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		uri, displayPath, err := exportFn(ctx, snap.FilePath, snap.Request.MediaType, snap.Filename)
		if err != nil {
			return
		}
		a.postToUI(func() {
			if uri != "" {
				row.MediaURI.Set(uri)
			}
			row.GallerySaved.Set(true)
			detail := formatQueueDetail(snap)
			if displayPath != "" {
				detail += " · 已存入相册"
			}
			row.DetailText.Set(detail)
		})
	}()
}

func (a *App) syncKeepRunningLocked() {
	if a.platform.KeepRunning == nil {
		return
	}
	active := a.hasActiveDownloadsPeek()
	a.mu.Lock()
	hasHold := a.keepRunningStop != nil
	if active && !hasHold {
		stop := a.platform.KeepRunning("正在下载 X 媒体")
		a.keepRunningStop = stop
		a.mu.Unlock()
		return
	}
	if !active && hasHold {
		stop := a.keepRunningStop
		a.keepRunningStop = nil
		a.mu.Unlock()
		stop()
		return
	}
	a.mu.Unlock()
}

func (a *App) hasActiveDownloadsPeek() bool {
	for _, r := range a.QueueRows.Peek() {
		if r.Status.Peek().IsActive() {
			return true
		}
	}
	return false
}

func formatQueueDetail(snap downloader.Snapshot) string {
	switch snap.Status {
	case downloader.StatusQueued:
		return "排队等待下载…"
	case downloader.StatusDownloading:
		var b strings.Builder
		b.WriteString(twitter.FormatBytes(snap.BytesDownloaded))
		if snap.TotalBytes > 0 {
			b.WriteString(" / ")
			b.WriteString(twitter.FormatBytes(snap.TotalBytes))
			pct := int(snap.ProgressFraction() * 100)
			fmt.Fprintf(&b, " (%d%%)", pct)
		}
		if snap.SpeedBPS > 0 {
			fmt.Fprintf(&b, " · %s/s", twitter.FormatBytes(int64(snap.SpeedBPS)))
		}
		return b.String()
	case downloader.StatusMuxing:
		return "正在无损封装为 MP4（免 ffmpeg）…"
	case downloader.StatusConverting:
		return "正在优化自适应调色板并转为 .gif…"
	case downloader.StatusDone:
		if snap.TotalBytes > 0 {
			return fmt.Sprintf("已完成 · %s", twitter.FormatBytes(snap.TotalBytes))
		}
		return "已完成"
	case downloader.StatusCanceled:
		return "任务已取消"
	case downloader.StatusFailed:
		if snap.Error != "" {
			return snap.Error
		}
		return "下载失败"
	default:
		return ""
	}
}

func maxHeightFromQuality(label string) int {
	switch label {
	case Quality1080p:
		return 1080
	case Quality720p:
		return 720
	case Quality480p:
		return 480
	default:
		return 0
	}
}

func shortenPath(p string, maxRunes int) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		p = "~" + strings.TrimPrefix(p, home)
	}
	runes := []rune(p)
	if len(runes) <= maxRunes || maxRunes < 10 {
		return p
	}
	keep := (maxRunes - 1) / 2
	return string(runes[:keep]) + "…" + string(runes[len(runes)-keep:])
}
