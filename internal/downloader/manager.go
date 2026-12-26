package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/twitter"
)

// Status describes the lifecycle state of a download job.
type Status string

const (
	StatusQueued      Status = "queued"
	StatusDownloading Status = "downloading"
	StatusMuxing      Status = "muxing"
	StatusConverting  Status = "converting"
	StatusDone        Status = "done"
	StatusCanceled    Status = "canceled"
	StatusFailed      Status = "failed"
)

// DisplayLabel returns a short Chinese label for UI badges.
func (s Status) DisplayLabel() string {
	switch s {
	case StatusQueued:
		return "等待中"
	case StatusDownloading:
		return "下载中"
	case StatusMuxing:
		return "封装 MP4"
	case StatusConverting:
		return "转换 GIF"
	case StatusDone:
		return "已完成"
	case StatusCanceled:
		return "已取消"
	case StatusFailed:
		return "失败"
	default:
		return string(s)
	}
}

// IsActive reports whether the job is queued or currently running.
func (s Status) IsActive() bool {
	return s == StatusQueued || s == StatusDownloading || s == StatusMuxing || s == StatusConverting
}

// Request describes a single media download to enqueue.
type Request struct {
	TweetID      string
	AuthorHandle string
	MediaIndex   int
	MediaType    twitter.MediaType
	MediaURL     string
	AudioURL     string
	Container    string
	QualityTag   string
	OutputDir    string
	ConvertToGIF bool
	GIFPreset    gifconv.Preset
}

// Snapshot is an immutable point-in-time view of a download job for UI updates.
type Snapshot struct {
	ID              string
	Request         Request
	Filename        string
	FilePath        string
	Status          Status
	BytesDownloaded int64
	TotalBytes      int64
	SpeedBPS        float64
	Error           string
	CreatedAt       time.Time
	FinishedAt      time.Time
}

// ProgressFraction returns a progress value in [0, 1], or -1 for indeterminate activity.
func (s Snapshot) ProgressFraction() float64 {
	switch s.Status {
	case StatusDone:
		return 1.0
	case StatusMuxing, StatusConverting:
		return -1.0
	case StatusDownloading:
		if s.TotalBytes > 0 {
			p := float64(s.BytesDownloaded) / float64(s.TotalBytes)
			if p < 0 {
				return 0
			}
			if p > 1 {
				return 1
			}
			return p
		}
		return -1.0
	default:
		return 0.0
	}
}

// GIFConverter abstracts MP4 -> GIF transcoding so Manager is easy to test.
type GIFConverter interface {
	Available() bool
	Convert(ctx context.Context, inputMP4, outputGIF string, preset gifconv.Preset) error
}

// Option configures a Manager.
type Option func(*Manager)

// WithHTTPClient overrides the HTTP client used for media downloads.
func WithHTTPClient(c *http.Client) Option {
	return func(m *Manager) {
		if c != nil {
			m.httpClient = c
		}
	}
}

// WithHLSHTTPClient overrides the HTTP client dedicated to HLS (.m3u8/.ts/.m4s) downloads.
// Production callers should pass an HTTP/1.1-forced client (e.g. ProxyRouter.NewHLSHTTPClient)
// so concurrent segment workers do not suffer HTTP/2 single-connection head-of-line blocking.
func WithHLSHTTPClient(c *http.Client) Option {
	return func(m *Manager) {
		if c != nil {
			m.hlsHTTPClient = c
		}
	}
}

// WithHLSConcurrency sets the number of concurrent segment workers per HLS download job.
func WithHLSConcurrency(n int) Option {
	return func(m *Manager) {
		if n > 0 {
			m.hlsConcurrency = n
		}
	}
}

// WithHLSStallTimeout sets the per-segment no-data read timeout before the stall watchdog
// aborts and retries on a fresh connection.
func WithHLSStallTimeout(d time.Duration) Option {
	return func(m *Manager) {
		if d > 0 {
			m.hlsStallTimeout = d
		}
	}
}

// WithGIFConverter overrides the GIF converter used for MP4 -> GIF conversion.
func WithGIFConverter(conv GIFConverter) Option {
	return func(m *Manager) {
		if conv != nil {
			m.gifConv = conv
		}
	}
}

// WithConcurrency sets the maximum number of simultaneous downloads.
func WithConcurrency(n int) Option {
	return func(m *Manager) {
		if n > 0 {
			m.concurrency = n
		}
	}
}

// WithAllowInsecureHTTP allows plain http:// media URLs (intended for local httptest servers).
func WithAllowInsecureHTTP(allow bool) Option {
	return func(m *Manager) {
		m.allowInsecure = allow
	}
}

// WithOnUpdate registers a callback invoked whenever a job changes state or progress.
func WithOnUpdate(fn func(Snapshot)) Option {
	return func(m *Manager) {
		m.onUpdate = fn
	}
}

type jobEntry struct {
	mu     sync.Mutex
	snap   Snapshot
	cancel context.CancelFunc
	runSeq uint64
}

// Manager runs concurrent media downloads and optional GIF conversions with real-time progress.
type Manager struct {
	httpClient      *http.Client
	hlsHTTPClient   *http.Client
	hlsConcurrency  int
	hlsStallTimeout time.Duration
	gifConv         GIFConverter
	concurrency     int
	allowInsecure   bool
	onUpdate        func(Snapshot)

	mu      sync.Mutex
	jobs    map[string]*jobEntry
	order   []string
	nextID  atomic.Uint64
	semMu   sync.Mutex
	sem     chan struct{}
	baseCtx context.Context
	stopAll context.CancelFunc
}

// NewManager creates a download queue manager.
func NewManager(opts ...Option) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		httpClient: &http.Client{
			Timeout: 0, // Managed by per-job context and transport timeouts.
			Transport: &http.Transport{
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				IdleConnTimeout:       60 * time.Second,
				MaxIdleConnsPerHost:   8,
			},
		},
		hlsConcurrency:  hlsDefaultWorkers,
		hlsStallTimeout: hlsDefaultStallTimeout,
		gifConv:         gifconv.NewConverter(),
		concurrency:     3,
		jobs:            make(map[string]*jobEntry),
		baseCtx:         ctx,
		stopAll:         cancel,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if m.concurrency < 1 {
		m.concurrency = 1
	}
	m.sem = make(chan struct{}, m.concurrency)
	return m
}

// SetConcurrency updates the worker pool limit for subsequently started downloads.
func (m *Manager) SetConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	m.semMu.Lock()
	m.concurrency = n
	m.sem = make(chan struct{}, n)
	m.semMu.Unlock()
}

// SetOnUpdate sets or replaces the progress update callback.
func (m *Manager) SetOnUpdate(fn func(Snapshot)) {
	m.mu.Lock()
	m.onUpdate = fn
	m.mu.Unlock()
}

// Close cancels all running jobs.
func (m *Manager) Close() {
	m.stopAll()
}

// Enqueue adds a new download job to the queue and starts processing it asynchronously.
func (m *Manager) Enqueue(req Request) Snapshot {
	id := fmt.Sprintf("dl-%d", m.nextID.Add(1))
	filename := BuildFilename(req)
	snap := Snapshot{
		ID:        id,
		Request:   req,
		Filename:  filename,
		FilePath:  filepath.Join(req.OutputDir, filename),
		Status:    StatusQueued,
		CreatedAt: time.Now(),
	}

	entry := &jobEntry{snap: snap}
	m.mu.Lock()
	m.jobs[id] = entry
	m.order = append(m.order, id)
	m.mu.Unlock()

	m.startJob(entry)
	return snap
}

// Retry resets a failed or canceled job and starts it again.
func (m *Manager) Retry(id string) bool {
	m.mu.Lock()
	entry, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}

	entry.mu.Lock()
	if entry.snap.Status.IsActive() || entry.snap.Status == StatusDone {
		entry.mu.Unlock()
		return false
	}
	entry.snap.Status = StatusQueued
	entry.snap.BytesDownloaded = 0
	entry.snap.TotalBytes = 0
	entry.snap.SpeedBPS = 0
	entry.snap.Error = ""
	entry.snap.FinishedAt = time.Time{}
	entry.mu.Unlock()

	m.startJob(entry)
	return true
}

// Cancel cancels an active or queued job by ID.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	entry, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}

	entry.mu.Lock()
	if !entry.snap.Status.IsActive() {
		entry.mu.Unlock()
		return false
	}
	cancel := entry.cancel
	entry.snap.Status = StatusCanceled
	entry.snap.SpeedBPS = 0
	entry.snap.Error = "已取消"
	entry.snap.FinishedAt = time.Now()
	snap := entry.snap
	entry.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.emit(snap)
	return true
}

// CancelAll cancels every queued or running job.
func (m *Manager) CancelAll() {
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	for _, id := range ids {
		m.Cancel(id)
	}
}

// Remove deletes a non-active job from the manager's state.
func (m *Manager) Remove(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.jobs[id]
	if !ok {
		return false
	}
	entry.mu.Lock()
	active := entry.snap.Status.IsActive()
	entry.mu.Unlock()
	if active {
		return false
	}
	delete(m.jobs, id)
	for i, existing := range m.order {
		if existing == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	return true
}

// Snapshots returns all tracked jobs in creation order.
func (m *Manager) Snapshots() []Snapshot {
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	entries := make([]*jobEntry, 0, len(ids))
	for _, id := range ids {
		if e, ok := m.jobs[id]; ok {
			entries = append(entries, e)
		}
	}
	m.mu.Unlock()

	out := make([]Snapshot, 0, len(entries))
	for _, e := range entries {
		e.mu.Lock()
		out = append(out, e.snap)
		e.mu.Unlock()
	}
	return out
}

func (m *Manager) startJob(entry *jobEntry) {
	ctx, cancel := context.WithCancel(m.baseCtx)
	entry.mu.Lock()
	entry.cancel = cancel
	entry.runSeq++
	seq := entry.runSeq
	snap := entry.snap
	entry.mu.Unlock()

	m.emit(snap)

	go func() {
		defer cancel()
		m.runJob(ctx, entry, seq)
	}()
}

func (m *Manager) acquireSlot(ctx context.Context) (chan struct{}, error) {
	m.semMu.Lock()
	sem := m.sem
	m.semMu.Unlock()

	select {
	case sem <- struct{}{}:
		return sem, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) runJob(ctx context.Context, entry *jobEntry, seq uint64) {
	sem, err := m.acquireSlot(ctx)
	if err != nil {
		m.finishCanceled(entry, seq)
		return
	}
	defer func() { <-sem }()

	entry.mu.Lock()
	if entry.runSeq != seq || entry.snap.Status == StatusCanceled {
		entry.mu.Unlock()
		return
	}
	req := entry.snap.Request
	entry.snap.Status = StatusDownloading
	entry.snap.Error = ""
	snap := entry.snap
	entry.mu.Unlock()
	m.emit(snap)

	if err := m.validateRequest(req); err != nil {
		m.finishError(entry, seq, err)
		return
	}

	if err := os.MkdirAll(req.OutputDir, 0o755); err != nil {
		m.finishError(entry, seq, fmt.Errorf("无法创建保存目录: %w", err))
		return
	}

	finalPath, err := uniqueTargetPath(req.OutputDir, BuildFilename(req))
	if err != nil {
		m.finishError(entry, seq, err)
		return
	}

	// Update filename/path in case a numeric collision suffix was added.
	entry.mu.Lock()
	if entry.runSeq != seq {
		entry.mu.Unlock()
		return
	}
	entry.snap.FilePath = finalPath
	entry.snap.Filename = filepath.Base(finalPath)
	snap = entry.snap
	entry.mu.Unlock()
	m.emit(snap)

	needGIFConvert := req.MediaType == twitter.MediaGIF && req.ConvertToGIF
	if needGIFConvert && !m.gifConv.Available() {
		m.finishError(entry, seq, fmt.Errorf("%w（安装命令: %s）", gifconv.ErrFFmpegNotFound, gifconv.InstallHint()))
		return
	}

	downloadTarget := finalPath
	if needGIFConvert {
		downloadTarget = finalPath + ".source.mp4"
		defer os.Remove(downloadTarget)
	}

	var written int64
	if isHLSRequest(req) {
		var actualPath string
		written, actualPath, err = m.downloadHLS(ctx, entry, seq, req, downloadTarget)
		if err == nil && !needGIFConvert && actualPath != "" {
			finalPath = actualPath
		}
	} else {
		written, err = m.downloadFile(ctx, entry, seq, req.MediaURL, downloadTarget)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			m.finishCanceled(entry, seq)
			return
		}
		m.finishError(entry, seq, err)
		return
	}

	// Repair non-standard MP4 box headers (e.g. Twitter-vork ctts flags=0x000001 / iso5 brand)
	// in place without altering file size so both Android GIF decoding and native MP4 gallery playback work.
	if needGIFConvert || strings.EqualFold(filepath.Ext(finalPath), ".mp4") {
		_, _ = gifconv.SanitizeMP4ForAndroid(downloadTarget)
	}

	if needGIFConvert {
		entry.mu.Lock()
		if entry.runSeq != seq {
			entry.mu.Unlock()
			return
		}
		entry.snap.Status = StatusConverting
		entry.snap.SpeedBPS = 0
		snap = entry.snap
		entry.mu.Unlock()
		m.emit(snap)

		if err := m.gifConv.Convert(ctx, downloadTarget, finalPath, req.GIFPreset); err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				m.finishCanceled(entry, seq)
				return
			}
			m.finishError(entry, seq, err)
			return
		}
		if info, statErr := os.Stat(finalPath); statErr == nil {
			written = info.Size()
		}
	}

	entry.mu.Lock()
	if entry.runSeq != seq {
		entry.mu.Unlock()
		return
	}
	entry.snap.Status = StatusDone
	entry.snap.BytesDownloaded = written
	entry.snap.TotalBytes = written
	entry.snap.SpeedBPS = 0
	entry.snap.Error = ""
	entry.snap.FinishedAt = time.Now()
	snap = entry.snap
	entry.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) validateRequest(req Request) error {
	if strings.TrimSpace(req.MediaURL) == "" {
		return fmt.Errorf("下载地址为空")
	}
	if strings.TrimSpace(req.OutputDir) == "" {
		return fmt.Errorf("保存目录为空")
	}
	u, err := url.Parse(req.MediaURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("无效的媒体 URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(m.allowInsecure && scheme == "http") {
		return fmt.Errorf("不支持的下载协议: %s", u.Scheme)
	}
	return nil
}

func (m *Manager) downloadFile(ctx context.Context, entry *jobEntry, seq uint64, rawURL, targetPath string) (int64, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MyGoTwitterDownloader/1.0)")

	resp, err := m.httpClient.Do(httpReq)
	if err != nil {
		return 0, fmt.Errorf("下载请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("媒体服务器返回 HTTP %d", resp.StatusCode)
	}

	partPath := targetPath + ".part"
	f, err := os.Create(partPath)
	if err != nil {
		return 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	cleaned := false
	cleanupPart := func() {
		if !cleaned {
			cleaned = true
			_ = f.Close()
			_ = os.Remove(partPath)
		}
	}
	defer cleanupPart()

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 32*1024)
	started := time.Now()
	lastEmit := started

	for {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return 0, fmt.Errorf("写入文件失败: %w", wErr)
			}
			downloaded += int64(n)
			now := time.Now()
			if now.Sub(lastEmit) >= 60*time.Millisecond || readErr == io.EOF {
				elapsed := now.Sub(started).Seconds()
				var speed float64
				if elapsed > 0.05 {
					speed = float64(downloaded) / elapsed
				}
				entry.mu.Lock()
				if entry.runSeq == seq {
					entry.snap.BytesDownloaded = downloaded
					entry.snap.TotalBytes = total
					entry.snap.SpeedBPS = speed
					snap := entry.snap
					entry.mu.Unlock()
					m.emit(snap)
				} else {
					entry.mu.Unlock()
				}
				lastEmit = now
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return 0, fmt.Errorf("读取媒体流中断: %w", readErr)
		}
	}

	if total > 0 && downloaded != total {
		return 0, fmt.Errorf("文件下载不完整（已下载 %d / 总计 %d 字节）", downloaded, total)
	}

	if err := f.Close(); err != nil {
		return 0, fmt.Errorf("关闭文件失败: %w", err)
	}
	if err := os.Rename(partPath, targetPath); err != nil {
		return 0, fmt.Errorf("重命名文件失败: %w", err)
	}
	cleaned = true
	return downloaded, nil
}

func (m *Manager) finishError(entry *jobEntry, seq uint64, err error) {
	entry.mu.Lock()
	if entry.runSeq != seq || entry.snap.Status == StatusCanceled {
		entry.mu.Unlock()
		return
	}
	entry.snap.Status = StatusFailed
	entry.snap.SpeedBPS = 0
	entry.snap.Error = err.Error()
	entry.snap.FinishedAt = time.Now()
	snap := entry.snap
	entry.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) finishCanceled(entry *jobEntry, seq uint64) {
	entry.mu.Lock()
	if entry.runSeq != seq {
		entry.mu.Unlock()
		return
	}
	if entry.snap.Status != StatusCanceled {
		entry.snap.Status = StatusCanceled
		entry.snap.SpeedBPS = 0
		entry.snap.Error = "已取消"
		entry.snap.FinishedAt = time.Now()
	}
	snap := entry.snap
	entry.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) emit(snap Snapshot) {
	m.mu.Lock()
	cb := m.onUpdate
	m.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

var unsafeFilenameChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// BuildFilename constructs a clean, descriptive filename for a download request.
func BuildFilename(req Request) string {
	author := sanitizeToken(req.AuthorHandle)
	if author == "" {
		author = "x"
	}
	tweetID := sanitizeToken(req.TweetID)
	if tweetID == "" {
		tweetID = "media"
	}

	ext := strings.TrimPrefix(strings.ToLower(req.Container), ".")
	switch {
	case req.MediaType == twitter.MediaGIF && req.ConvertToGIF:
		ext = "gif"
	case ext == "m3u8" || isHLSRequest(req):
		ext = "mp4"
	case ext == "" && req.MediaType == twitter.MediaPhoto:
		ext = "jpg"
	case ext == "":
		ext = "mp4"
	}

	parts := []string{author, tweetID}
	if req.MediaIndex > 0 {
		parts = append(parts, fmt.Sprintf("%d", req.MediaIndex))
	}
	if req.MediaType == twitter.MediaGIF {
		if ext != "gif" {
			parts = append(parts, "gif")
		}
	} else if req.MediaType == twitter.MediaVideo {
		if tag := sanitizeToken(req.QualityTag); tag != "" && tag != "orig" {
			parts = append(parts, tag)
		}
	}

	return strings.Join(parts, "_") + "." + ext
}

func sanitizeToken(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "@"))
	s = unsafeFilenameChars.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._-")
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

func uniqueTargetPath(dir, filename string) (string, error) {
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	candidate := filepath.Join(dir, filename)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	}
	for i := 2; i < 10000; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("目标文件重名次数过多: %s", filename)
}
