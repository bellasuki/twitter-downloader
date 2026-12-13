package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/twitter"
)

// TweetResolver abstracts tweet metadata resolution for testability.
type TweetResolver interface {
	ResolveRef(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error)
}

// ThumbnailLoader fetches and decodes a media thumbnail off the main thread.
type ThumbnailLoader func(ctx context.Context, rawURL string) (ui.ImageSource, error)

// PlatformHooks holds OS-level desktop actions (file picker, open folder, notifications)
// that can be stubbed cleanly in headless unit tests.
type PlatformHooks struct {
	PickDirectory func(current string) (string, error)
	OpenPath      func(path string) error
	ShowInFolder  func(path string)
	Notify        func(title, body string)
}

// Options configures a new App instance.
type Options struct {
	Resolver      TweetResolver
	Downloader    *downloader.Manager
	GIFConverter  *gifconv.Converter
	LoadThumbnail ThumbnailLoader
	Platform      PlatformHooks
	OutputDir     string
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

// MediaRow represents one parsed media item with its own reactive per-row signals.
type MediaRow struct {
	Key             string
	Item            twitter.MediaItem
	VariantLabels   []string
	SelectedVariant *ui.Signal[string]
	GIFModeIdx      *ui.Signal[int] // 0 = .gif, 1 = .mp4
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
	ID         string
	MediaType  twitter.MediaType
	AsGIF      bool
	Filename   *ui.Signal[string]
	FilePath   *ui.Signal[string]
	Status     *ui.Signal[downloader.Status]
	Progress   *ui.Signal[float64]
	DetailText *ui.Signal[string]
	ErrorText  *ui.Signal[string]
}

// App owns the application state, services, and reactive signals for the MyGo Native UI.
type App struct {
	resolver   TweetResolver
	dlManager  *downloader.Manager
	gifConv    *gifconv.Converter
	loadThumb  ThumbnailLoader
	platform   PlatformHooks
	httpClient *http.Client

	// Input and parsing state.
	InputText     *ui.Signal[string]
	Parsing       *ui.Signal[bool]
	ParseProgress *ui.Signal[string]
	Tweets        *ui.Signal[[]*ParsedTweetEntry]
	ParseFailures *ui.Signal[[]ParseFailure]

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

	// Environment status.
	FFmpegAvailable *ui.Signal[bool]
	FFmpegPath      *ui.Signal[string]

	// Download queue state.
	QueueRows *ui.Signal[[]*QueueRow]
	// QueueRevision increments on queue status changes to wake lightweight aggregate counters.
	QueueRevision *ui.Signal[int]

	// Internal synchronization for UI context & goroutines.
	mu         sync.Mutex
	uiCtx      *ui.Context
	queueByID  map[string]*QueueRow
	parseSeq   atomic.Uint64
	failSeq    atomic.Uint64
	parseMu    sync.Mutex
	parseStop  context.CancelFunc
	thumbMu    sync.Mutex
	thumbStop  context.CancelFunc
	thumbCtx   context.Context
	batchTotal int
	batchDone  int
}

// New constructs an App ready to attach to a MyGo window or ui.NewTester.
func New(opts Options) *App {
	httpClient := &http.Client{Timeout: 15 * time.Second}

	gifConverter := opts.GIFConverter
	if gifConverter == nil {
		gifConverter = gifconv.NewConverter()
	}

	resolver := opts.Resolver
	if resolver == nil {
		resolver = twitter.NewResolver()
	}

	dlManager := opts.Downloader
	if dlManager == nil {
		dlManager = downloader.NewManager(
			downloader.WithGIFConverter(gifConverter),
			downloader.WithConcurrency(3),
		)
	}

	loadThumb := opts.LoadThumbnail
	if loadThumb == nil {
		loadThumb = defaultThumbnailLoader(httpClient)
	}

	outDir := strings.TrimSpace(opts.OutputDir)
	if outDir == "" {
		outDir = DefaultOutputDir()
	}

	ffmpegAvail := gifConverter.Available()
	defaultGIFMode := GIFModeGIF
	if !ffmpegAvail {
		defaultGIFMode = GIFModeMP4
	}

	thumbCtx, thumbStop := context.WithCancel(context.Background())

	a := &App{
		resolver:   resolver,
		dlManager:  dlManager,
		gifConv:    gifConverter,
		loadThumb:  loadThumb,
		platform:   opts.Platform,
		httpClient: httpClient,

		InputText:     ui.NewSignal(""),
		Parsing:       ui.NewSignal(false),
		ParseProgress: ui.NewSignal(""),
		Tweets:        ui.NewSignalFunc([]*ParsedTweetEntry(nil), slices.Equal),
		ParseFailures: ui.NewSignalFunc([]ParseFailure(nil), func(x, y []ParseFailure) bool {
			return slices.Equal(x, y)
		}),

		OutputDir:      ui.NewSignal(outDir),
		DefaultQuality: ui.NewSignal(QualityBest),
		DefaultGIFMode: ui.NewSignal(defaultGIFMode),
		GIFPresetLabel: ui.NewSignal(gifconv.PresetBalanced.DisplayLabel()),
		IncludeQuote:   ui.NewSignal(true),
		Concurrency:    ui.NewSignal(Conc3),
		MediaFilter:    ui.NewSignal(FilterAll),
		SplitRatio:     ui.NewSignal[float32](58),
		DarkMode:       ui.NewSignal(0),

		FFmpegAvailable: ui.NewSignal(ffmpegAvail),
		FFmpegPath:      ui.NewSignal(gifConverter.Path()),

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

// Close cancels background parsing, thumbnail loading, and active downloads.
func (a *App) Close() {
	a.parseMu.Lock()
	if a.parseStop != nil {
		a.parseStop()
		a.parseStop = nil
	}
	a.parseMu.Unlock()

	a.thumbMu.Lock()
	if a.thumbStop != nil {
		a.thumbStop()
	}
	a.thumbMu.Unlock()

	if a.dlManager != nil {
		a.dlManager.Close()
	}
}

func (a *App) bindContext(c *ui.Context) {
	a.mu.Lock()
	a.uiCtx = c
	a.mu.Unlock()
}

func (a *App) postToUI(fn func()) {
	a.mu.Lock()
	c := a.uiCtx
	a.mu.Unlock()
	if c != nil {
		c.Post(fn)
	}
}

// ApplyConcurrency updates the downloader worker pool limit based on the Concurrency dropdown.
func (a *App) ApplyConcurrency(label string) {
	n := 3
	switch label {
	case Conc1:
		n = 1
	case Conc2:
		n = 2
	case Conc5:
		n = 5
	}
	a.dlManager.SetConcurrency(n)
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

// ClearInput clears the input box.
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
		showErrorToast(c, "未识别到有效链接", "支持 x.com、twitter.com、fxtwitter、vxtwitter、t.co 或 15-22 位推文 ID")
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
	if a.DefaultGIFMode.Peek() == GIFModeMP4 || !a.FFmpegAvailable.Peek() {
		defaultGIFIdx = 1
	}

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

				tw, err := a.resolver.ResolveRef(ctx, r)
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
				// Prepend newly parsed tweets so the freshest links appear right at the top.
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
			} else if len(newFailures) > 0 {
				showErrorToast(c, "解析未获取到可下载媒体", "请查看左侧错误提示或检查推文是否公开")
			} else {
				showToast(c, "这些推文已在解析列表中")
			}
		})
	}()
}

func buildParsedTweetEntry(tw *twitter.Tweet, defaultMaxH int, defaultGIFIdx int) *ParsedTweetEntry {
	all := tw.AllMedia(true)
	rows := make([]*MediaRow, 0, len(all))
	for i, m := range all {
		labels := make([]string, 0, len(m.Variants))
		for _, v := range m.Variants {
			labels = append(labels, v.Label)
		}
		preferred := m.SelectVariantByMaxHeight(defaultMaxH)
		rowKey := fmt.Sprintf("%s:%s:%d:%t", tw.ID, m.ID, i, m.FromQuote)
		rows = append(rows, &MediaRow{
			Key:             rowKey,
			Item:            m,
			VariantLabels:   labels,
			SelectedVariant: ui.NewSignal(preferred.Label),
			GIFModeIdx:      ui.NewSignal(defaultGIFIdx),
			Thumb:           ui.NewSignal[ui.ImageSource](nil),
		})
	}
	return &ParsedTweetEntry{
		Key:   tw.ID,
		Tweet: tw,
		Rows:  rows,
	}
}

func (a *App) fetchThumbnailAsync(c *ui.Context, row *MediaRow) {
	if row == nil || row.Item.ThumbnailURL == "" || !row.ThumbLoaded.CompareAndSwap(false, true) {
		return
	}
	urlStr := row.Item.ThumbnailURL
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

func defaultThumbnailLoader(client *http.Client) ThumbnailLoader {
	return func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MyGoTwitterDownloader/1.0)")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("thumbnail HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
		if err != nil {
			return nil, err
		}
		return ui.DecodeImage(data)
	}
}

// MediaRowVisible reports whether a media row matches the active IncludeQuote and MediaFilter signals.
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

// ClearParsed removes all parsed tweets and parse errors.
func (a *App) ClearParsed() {
	a.Tweets.Set(nil)
	a.ParseFailures.Set(nil)
}

// RemoveTweet removes one tweet card from the parsed list.
func (a *App) RemoveTweet(tweetID string) {
	cur := a.Tweets.Peek()
	out := make([]*ParsedTweetEntry, 0, len(cur))
	for _, e := range cur {
		if e.Key != tweetID {
			out = append(out, e)
		}
	}
	a.Tweets.Set(out)
}

// EnqueueMedia adds a single parsed media item to the concurrent download queue.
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
	if convertGIF && !a.FFmpegAvailable.Peek() {
		showErrorToast(c, "未检测到 ffmpeg", fmt.Sprintf("转为 .gif 需要 ffmpeg（可运行 %s 安装），或切换为「原 MP4」直接保存", gifconv.InstallHint()))
		return
	}

	req := downloader.Request{
		TweetID:      row.Item.TweetID,
		AuthorHandle: row.Item.AuthorHandle,
		MediaIndex:   row.Item.Index,
		MediaType:    row.Item.Type,
		MediaURL:     v.URL,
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

// EnqueueAllVisible adds every currently visible parsed media item to the download queue.
func (a *App) EnqueueAllVisible() {
	c := ui.Current()
	tweets := a.Tweets.Peek()
	outDir := a.OutputDir.Peek()
	preset := gifconv.PresetFromLabel(a.GIFPresetLabel.Peek())
	ffmpegOK := a.FFmpegAvailable.Peek()

	count := 0
	skippedGIF := 0
	for _, entry := range tweets {
		for _, row := range entry.Rows {
			if !a.MediaRowVisiblePeek(row) {
				continue
			}
			v := row.SelectedVariantValue()
			if v.URL == "" {
				continue
			}
			convertGIF := row.Item.Type == twitter.MediaGIF && row.GIFModeIdx.Peek() == 0
			if convertGIF && !ffmpegOK {
				// Gracefully fall back to original MP4 during batch download if ffmpeg is unavailable.
				convertGIF = false
				skippedGIF++
			}
			req := downloader.Request{
				TweetID:      row.Item.TweetID,
				AuthorHandle: row.Item.AuthorHandle,
				MediaIndex:   row.Item.Index,
				MediaType:    row.Item.Type,
				MediaURL:     v.URL,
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
	}

	if count == 0 {
		showToast(c, "当前没有可下载的媒体项")
		return
	}
	if skippedGIF > 0 {
		showToast(c, fmt.Sprintf("已加入 %d 个任务（未检测到 ffmpeg，%d 个 GIF 将保存为 MP4）", count, skippedGIF))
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
				c.AddToast(ui.Toast{Title: "选择目录失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		if strings.TrimSpace(chosen) == "" {
			return
		}
		c.Post(func() {
			a.OutputDir.Set(chosen)
			c.Toast("保存目录已更新")
		})
	}()
}

// OpenOutputDir opens the configured output folder in the OS file manager.
func (a *App) OpenOutputDir() {
	c := ui.Current()
	dir := a.OutputDir.Peek()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		c.AddToast(ui.Toast{Title: "无法创建目录", Description: err.Error(), Type: "error"})
		return
	}
	if a.platform.OpenPath != nil {
		if err := a.platform.OpenPath(dir); err != nil {
			c.AddToast(ui.Toast{Title: "打开目录失败", Description: err.Error(), Type: "error"})
		}
	}
}

// OpenDownloadedFile opens a completed media file with the system default player.
func (a *App) OpenDownloadedFile(row *QueueRow) {
	c := ui.Current()
	if row == nil || a.platform.OpenPath == nil {
		return
	}
	if err := a.platform.OpenPath(row.FilePath.Peek()); err != nil {
		c.AddToast(ui.Toast{Title: "打开文件失败", Description: err.Error(), Type: "error"})
	}
}

// RevealDownloadedFile highlights a completed media file in Finder / Explorer / file manager.
func (a *App) RevealDownloadedFile(row *QueueRow) {
	if row == nil || a.platform.ShowInFolder == nil {
		return
	}
	a.platform.ShowInFolder(row.FilePath.Peek())
}

// CycleTheme toggles between System (0), Light (1), and Dark (2) themes.
func (a *App) CycleTheme() {
	c := ui.Current()
	next := (a.DarkMode.Peek() + 1) % 3
	a.DarkMode.Set(next)
	switch next {
	case 0:
		c.SetTheme(nil)
	case 1:
		c.SetTheme(ui.LightTheme())
	case 2:
		c.SetTheme(ui.DarkTheme())
	}
}

// ensureQueueRow creates a QueueRow on the main thread if it doesn't exist yet.
func (a *App) ensureQueueRow(snap downloader.Snapshot) *QueueRow {
	a.mu.Lock()
	row, ok := a.queueByID[snap.ID]
	if !ok {
		row = &QueueRow{
			ID:         snap.ID,
			MediaType:  snap.Request.MediaType,
			AsGIF:      snap.Request.ConvertToGIF,
			Filename:   ui.NewSignal(snap.Filename),
			FilePath:   ui.NewSignal(snap.FilePath),
			Status:     ui.NewSignal(snap.Status),
			Progress:   ui.NewSignal(snap.ProgressFraction()),
			DetailText: ui.NewSignal(formatQueueDetail(snap)),
			ErrorText:  ui.NewSignal(snap.Error),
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
		row.DetailText.Set(formatQueueDetail(snap))
		row.ErrorText.Set(snap.Error)

		if prevStatus != snap.Status {
			a.QueueRevision.Update(func(v int) int { return v + 1 })
			if snap.Status == downloader.StatusDone && a.platform.Notify != nil && !a.hasActiveDownloadsPeek() {
				a.platform.Notify("下载完成", fmt.Sprintf("已保存 %s", snap.Filename))
			}
		}
	})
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
	case downloader.StatusConverting:
		return "正在使用 ffmpeg 优化调色板并转为 .gif…"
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
