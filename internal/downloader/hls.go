package downloader

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/twitter"
)

const (
	hlsDefaultWorkers      = 12
	hlsMaxWorkers          = 24
	hlsMaxRetries          = 8
	hlsDefaultStallTimeout = 10 * time.Second
	hlsMaxRetryBackoff     = 8 * time.Second
	hlsMaxPlaylistSz       = 16 << 20
	hlsMaxSegmentSz        = 64 << 20
	hlsReadBufSize         = 32 * 1024
	hlsProgressInterval    = 250 * time.Millisecond
	hlsSpeedWindow         = 2 * time.Second
	hlsBrowserUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

func (m *Manager) getHLSClient() *http.Client {
	if m.hlsHTTPClient != nil {
		return m.hlsHTTPClient
	}
	return m.httpClient
}

func (m *Manager) getHLSWorkers() int {
	w := m.hlsConcurrency
	if w <= 0 {
		w = hlsDefaultWorkers
	}
	if w > hlsMaxWorkers {
		w = hlsMaxWorkers
	}
	return w
}

func (m *Manager) getHLSStallTimeout() time.Duration {
	if m.hlsStallTimeout > 0 {
		return m.hlsStallTimeout
	}
	return hlsDefaultStallTimeout
}

type hlsSegment struct {
	URI            string
	Duration       float64
	SeqNum         uint64
	KeyMethod      string
	KeyURL         string
	KeyIV          []byte
	ByteRangeStart int64
	ByteRangeLen   int64
}

type hlsMediaPlaylist struct {
	InitURI            string
	InitByteRangeStart int64
	InitByteRangeLen   int64
	Segments           []hlsSegment
}

func isHLSRequest(req Request) bool {
	if strings.EqualFold(req.Container, "m3u8") {
		return true
	}
	low := strings.ToLower(req.MediaURL)
	if idx := strings.IndexByte(low, '?'); idx > 0 {
		low = low[:idx]
	}
	return strings.HasSuffix(low, ".m3u8")
}

func (m *Manager) downloadHLS(ctx context.Context, entry *jobEntry, seq uint64, req Request, finalPath string) (int64, string, error) {
	playlistURL := req.MediaURL
	audioPlaylistURL := req.AudioURL

	playlistBody, resolvedURL, err := m.fetchHLSBytes(ctx, playlistURL, hlsMaxPlaylistSz, 0, 0, nil)
	if err != nil {
		return 0, finalPath, err
	}

	// If caller passed a master playlist directly, pick the highest-quality child variant automatically.
	if masterVars := twitter.ParseHLSMasterVariants(resolvedURL, playlistBody); len(masterVars) > 0 {
		best := masterVars[0]
		playlistURL = best.URL
		if audioPlaylistURL == "" && best.AudioURL != "" {
			audioPlaylistURL = best.AudioURL
		}
		playlistBody, resolvedURL, err = m.fetchHLSBytes(ctx, playlistURL, hlsMaxPlaylistSz, 0, 0, nil)
		if err != nil {
			return 0, finalPath, err
		}
	}

	pl, err := parseHLSMediaPlaylist(resolvedURL, playlistBody)
	if err != nil {
		return 0, finalPath, err
	}
	if len(pl.Segments) == 0 {
		return 0, finalPath, fmt.Errorf("HLS 播放列表中未找到可下载的媒体分片")
	}

	var audioPL *hlsMediaPlaylist
	if audioPlaylistURL != "" {
		if abody, aResolved, aErr := m.fetchHLSBytes(ctx, audioPlaylistURL, hlsMaxPlaylistSz, 0, 0, nil); aErr == nil {
			if parsed, pErr := parseHLSMediaPlaylist(aResolved, abody); pErr == nil && len(parsed.Segments) > 0 {
				audioPL = parsed
			}
		}
	}

	totalSegs := int64(len(pl.Segments))
	if audioPL != nil {
		totalSegs += int64(len(audioPL.Segments))
	}

	var (
		keyCacheMu        sync.Mutex
		keyCache          = make(map[string][]byte)
		liveBytes         atomic.Int64
		completedSegs     atomic.Int64
		completedSegBytes atomic.Int64
		initBytes         atomic.Int64
	)

	addLiveBytes := func(delta int64) {
		if delta != 0 {
			liveBytes.Add(delta)
		}
	}

	getAESKey := func(keyCtx context.Context, keyURL string) ([]byte, error) {
		keyCacheMu.Lock()
		if k, ok := keyCache[keyURL]; ok {
			keyCacheMu.Unlock()
			return k, nil
		}
		keyCacheMu.Unlock()

		raw, _, err := m.fetchHLSBytes(keyCtx, keyURL, 1024, 0, 0, nil)
		if err != nil {
			return nil, fmt.Errorf("获取 HLS 解密密钥失败: %w", err)
		}
		if len(raw) != 16 {
			return nil, fmt.Errorf("无效的 AES-128 密钥长度: %d", len(raw))
		}
		keyCacheMu.Lock()
		keyCache[keyURL] = raw
		keyCacheMu.Unlock()
		return raw, nil
	}

	fetchSegmentData := func(segCtx context.Context, seg hlsSegment) ([]byte, error) {
		data, _, err := m.fetchHLSBytes(segCtx, seg.URI, hlsMaxSegmentSz, seg.ByteRangeStart, seg.ByteRangeLen, addLiveBytes)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(seg.KeyMethod, "AES-128") && seg.KeyURL != "" {
			key, kerr := getAESKey(segCtx, seg.KeyURL)
			if kerr != nil {
				return nil, kerr
			}
			dec, derr := decryptHLSAES128(data, key, seg.KeyIV, seg.SeqNum)
			if derr != nil {
				return nil, derr
			}
			data = dec
		}
		completedSegBytes.Add(int64(len(data)))
		completedSegs.Add(1)
		return data, nil
	}

	// Real-time progress ticker: decoupled from sequential file writes so the UI reflects
	// live network bytes and rolling ~2s instantaneous throughput across all concurrent workers.
	type speedSample struct {
		t time.Time
		b int64
	}
	progDone := make(chan struct{})
	var progStopOnce sync.Once
	var progWG sync.WaitGroup
	stopProgress := func() {
		progStopOnce.Do(func() {
			close(progDone)
		})
		progWG.Wait()
	}
	defer stopProgress()

	emitLiveProgress := func(curBytes, doneSegs, doneBytes int64, speed float64) {
		if curBytes < 0 {
			curBytes = 0
		}
		var estTotal int64
		if doneSegs > 0 && doneSegs < totalSegs {
			estTotal = initBytes.Load() + int64(float64(doneBytes)*float64(totalSegs)/float64(doneSegs))
			if estTotal < curBytes {
				estTotal = curBytes
			}
		} else if doneSegs >= totalSegs && totalSegs > 0 {
			estTotal = curBytes
		}
		entry.mu.Lock()
		if entry.runSeq == seq {
			entry.snap.BytesDownloaded = curBytes
			entry.snap.TotalBytes = estTotal
			entry.snap.SpeedBPS = speed
			snap := entry.snap
			entry.mu.Unlock()
			m.emit(snap)
		} else {
			entry.mu.Unlock()
		}
	}

	progWG.Add(1)
	go func() {
		defer progWG.Done()
		started := time.Now()
		samples := []speedSample{{t: started, b: 0}}
		ticker := time.NewTicker(hlsProgressInterval)
		defer ticker.Stop()

		for {
			select {
			case <-progDone:
				return
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				cur := liveBytes.Load()
				if cur < 0 {
					cur = 0
				}
				samples = append(samples, speedSample{t: now, b: cur})
				cutoff := now.Add(-hlsSpeedWindow)
				trimIdx := 0
				for trimIdx+1 < len(samples) && samples[trimIdx+1].t.Before(cutoff) {
					trimIdx++
				}
				if trimIdx > 0 {
					samples = samples[trimIdx:]
				}
				ref := samples[0]
				var speed float64
				if dt := now.Sub(ref.t).Seconds(); dt > 0.05 {
					if db := cur - ref.b; db > 0 {
						speed = float64(db) / dt
					}
				}
				emitLiveProgress(cur, completedSegs.Load(), completedSegBytes.Load(), speed)
			}
		}
	}()

	// Optional fMP4 initialization segment (#EXT-X-MAP).
	var initData []byte
	if pl.InitURI != "" {
		initData, _, err = m.fetchHLSBytes(ctx, pl.InitURI, hlsMaxSegmentSz, pl.InitByteRangeStart, pl.InitByteRangeLen, addLiveBytes)
		if err != nil {
			return 0, finalPath, fmt.Errorf("下载 HLS 初始化分片失败: %w", err)
		}
		initBytes.Store(int64(len(initData)))
	}

	// Ordered sliding-window consumer: downloads segments in parallel across HTTP/1.1 workers
	// while consuming them strictly in sequence with bounded memory backpressure.
	type modeKind int
	const (
		modeUndecided modeKind = iota
		modeFMP4
		modeTSRemux
		modeTSRaw
	)

	var (
		mode        = modeUndecided
		rawPartPath = finalPath + ".hls.part"
		rawFile     *os.File
		rawBuf      *bufio.Writer
		remuxer     *tsToMP4Remuxer
	)
	defer func() {
		if remuxer != nil {
			remuxer.Close()
		}
		if rawFile != nil {
			_ = rawFile.Close()
			_ = os.Remove(rawPartPath)
		}
	}()

	openRawWriter := func() error {
		f, err := os.Create(rawPartPath)
		if err != nil {
			return fmt.Errorf("创建临时媒体文件失败: %w", err)
		}
		rawFile = f
		rawBuf = bufio.NewWriterSize(f, 256*1024)
		return nil
	}

	consumeVideoSeg := func(segIdx int, data []byte) error {
		if mode == modeUndecided {
			if len(initData) > 0 || looksLikeISOBMFF(data) {
				mode = modeFMP4
				if err := openRawWriter(); err != nil {
					return err
				}
				if len(initData) > 0 {
					if _, err := rawBuf.Write(initData); err != nil {
						return err
					}
				}
			} else if looksLikeMPEGTS(data) {
				rm, err := newTSToMP4Remuxer(finalPath + ".mdat.tmp")
				if err != nil {
					return fmt.Errorf("创建 MP4 封装缓存失败: %w", err)
				}
				if err := rm.FeedTS(data); err != nil {
					rm.Close()
					return err
				}
				if rm.videoPID != 0 || rm.audioPID != 0 {
					mode = modeTSRemux
					remuxer = rm
					return nil
				}
				// MPEG-TS without H.264/AAC (e.g. HEVC/AC-3): fall back to raw TS capture + optional ffmpeg remux.
				rm.Close()
				mode = modeTSRaw
				if err := openRawWriter(); err != nil {
					return err
				}
			} else {
				mode = modeFMP4
				if err := openRawWriter(); err != nil {
					return err
				}
			}
		}

		switch mode {
		case modeFMP4, modeTSRaw:
			_, err := rawBuf.Write(data)
			return err
		case modeTSRemux:
			return remuxer.FeedTS(data)
		}
		return nil
	}

	workers := m.getHLSWorkers()
	if err := runOrderedHLSStream(ctx, workers, pl.Segments, fetchSegmentData, consumeVideoSeg); err != nil {
		return 0, finalPath, err
	}

	// If a separate audio rendition was listed in the HLS master playlist, pull it into the remuxer too.
	if audioPL != nil && mode == modeTSRemux && remuxer != nil {
		if err := runOrderedHLSStream(ctx, workers, audioPL.Segments, fetchSegmentData, func(_ int, data []byte) error {
			return remuxer.FeedAudioTS(data)
		}); err != nil {
			return 0, finalPath, err
		}
	}

	stopProgress()
	downloaded := liveBytes.Load()
	if downloaded <= 0 {
		downloaded = initBytes.Load() + completedSegBytes.Load()
	}
	emitLiveProgress(downloaded, totalSegs, completedSegBytes.Load(), 0)

	switch mode {
	case modeFMP4:
		if err := rawBuf.Flush(); err != nil {
			return 0, finalPath, err
		}
		if err := rawFile.Close(); err != nil {
			return 0, finalPath, err
		}
		rawFile = nil
		if err := os.Rename(rawPartPath, finalPath); err != nil {
			return 0, finalPath, fmt.Errorf("重命名 MP4 文件失败: %w", err)
		}
		if info, statErr := os.Stat(finalPath); statErr == nil {
			return info.Size(), finalPath, nil
		}
		return downloaded, finalPath, nil

	case modeTSRemux:
		m.setJobMuxing(entry, seq)
		written, err := remuxer.Finalize(ctx, finalPath)
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return 0, finalPath, ctx.Err()
			}
			return 0, finalPath, fmt.Errorf("无损封装 MP4 失败: %w", err)
		}
		return written, finalPath, nil

	case modeTSRaw:
		if err := rawBuf.Flush(); err != nil {
			return 0, finalPath, err
		}
		if err := rawFile.Close(); err != nil {
			return 0, finalPath, err
		}
		rawFile = nil

		// Optional ffmpeg copy-remux for exotic non-H.264/AAC TS codecs when installed.
		if ffmpegPath := gifconv.FindFFmpeg(""); ffmpegPath != "" {
			m.setJobMuxing(entry, seq)
			cmd := exec.CommandContext(ctx, ffmpegPath,
				"-y", "-hide_banner", "-loglevel", "error",
				"-i", rawPartPath,
				"-c", "copy",
				"-movflags", "+faststart",
				finalPath,
			)
			if err := cmd.Run(); err == nil {
				_ = os.Remove(rawPartPath)
				if info, statErr := os.Stat(finalPath); statErr == nil {
					return info.Size(), finalPath, nil
				}
				return downloaded, finalPath, nil
			}
			if ctx.Err() != nil {
				return 0, finalPath, ctx.Err()
			}
		}

		// No ffmpeg or remux declined: preserve the playable MPEG-TS file cleanly with .ts extension.
		tsPath := strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + ".ts"
		if uniqueTS, uerr := uniqueTargetPath(filepath.Dir(tsPath), filepath.Base(tsPath)); uerr == nil {
			tsPath = uniqueTS
		}
		if err := os.Rename(rawPartPath, tsPath); err != nil {
			return 0, finalPath, fmt.Errorf("保存 TS 录像失败: %w", err)
		}
		entry.mu.Lock()
		if entry.runSeq == seq {
			entry.snap.FilePath = tsPath
			entry.snap.Filename = filepath.Base(tsPath)
		}
		entry.mu.Unlock()
		if info, statErr := os.Stat(tsPath); statErr == nil {
			return info.Size(), tsPath, nil
		}
		return downloaded, tsPath, nil
	}

	return 0, finalPath, fmt.Errorf("未能识别有效的 HLS 视频流内容")
}

func (m *Manager) setJobMuxing(entry *jobEntry, seq uint64) {
	entry.mu.Lock()
	if entry.runSeq != seq {
		entry.mu.Unlock()
		return
	}
	entry.snap.Status = StatusMuxing
	entry.snap.SpeedBPS = 0
	snap := entry.snap
	entry.mu.Unlock()
	m.emit(snap)
}

func runOrderedHLSStream(
	ctx context.Context,
	maxWorkers int,
	segments []hlsSegment,
	fetchFn func(context.Context, hlsSegment) ([]byte, error),
	consumeFn func(idx int, data []byte) error,
) error {
	if len(segments) == 0 {
		return nil
	}
	workers := maxWorkers
	if workers <= 0 {
		workers = hlsDefaultWorkers
	}
	if workers > hlsMaxWorkers {
		workers = hlsMaxWorkers
	}
	if len(segments) < workers {
		workers = len(segments)
	}
	windowCap := workers * 2
	maxPendingBytes := int64(workers) * (8 << 20) // ~96 MB desktop / ~48 MB mobile soft cap

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type segResult struct {
		idx  int
		data []byte
		err  error
	}
	jobs := make(chan int, windowCap)
	results := make(chan segResult, windowCap)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if runCtx.Err() != nil {
					return
				}
				data, err := fetchFn(runCtx, segments[idx])
				select {
				case results <- segResult{idx: idx, data: data, err: err}:
				case <-runCtx.Done():
					return
				}
			}
		}()
	}

	pending := make(map[int][]byte, windowCap)
	var pendingBytes int64
	nextDispatch := 0
	nextConsume := 0
	var firstErr error

	dispatchMore := func() {
		for nextDispatch < len(segments) && (nextDispatch-nextConsume) < windowCap {
			if pendingBytes >= maxPendingBytes && nextDispatch > nextConsume {
				break
			}
			jobs <- nextDispatch
			nextDispatch++
		}
	}
	dispatchMore()

	for nextConsume < len(segments) {
		select {
		case <-runCtx.Done():
			firstErr = runCtx.Err()
			goto shutdown
		case res := <-results:
			if res.err != nil {
				firstErr = res.err
				cancel()
				goto shutdown
			}
			pending[res.idx] = res.data
			pendingBytes += int64(len(res.data))
			for {
				data, ok := pending[nextConsume]
				if !ok {
					break
				}
				delete(pending, nextConsume)
				pendingBytes -= int64(len(data))
				if err := consumeFn(nextConsume, data); err != nil {
					firstErr = err
					cancel()
					goto shutdown
				}
				nextConsume++
			}
			dispatchMore()
		}
	}

	if firstErr == nil && nextConsume != len(segments) {
		firstErr = fmt.Errorf("HLS 分片下载不完整（已完成 %d/%d）", nextConsume, len(segments))
	}

shutdown:
	cancel()
	close(jobs)
	wg.Wait()
	return firstErr
}

func (m *Manager) fetchHLSBytes(
	ctx context.Context,
	rawURL string,
	maxBytes int64,
	rangeStart, rangeLen int64,
	onBytes func(delta int64),
) ([]byte, string, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsedURL.Host == "" {
		return nil, "", fmt.Errorf("无效的 HLS 地址: %s", rawURL)
	}
	host := parsedURL.Hostname()
	client := m.getHLSClient()
	stallTimeout := m.getHLSStallTimeout()

	tickInterval := stallTimeout / 5
	if tickInterval < 20*time.Millisecond {
		tickInterval = 20 * time.Millisecond
	}
	if tickInterval > time.Second {
		tickInterval = time.Second
	}

	baseBackoff := 500 * time.Millisecond
	if stallTimeout < time.Second {
		baseBackoff = stallTimeout / 4
		if baseBackoff < 10*time.Millisecond {
			baseBackoff = 10 * time.Millisecond
		}
	}

	var lastErr error
	for attempt := 0; attempt < hlsMaxRetries; attempt++ {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if attempt > 0 {
			delay := baseBackoff << uint(attempt-1)
			if delay > hlsMaxRetryBackoff {
				delay = hlsMaxRetryBackoff
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, "", ctx.Err()
			case <-timer.C:
			}
		}

		attemptCtx, attemptCancel := context.WithCancel(ctx)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, parsedURL.String(), nil)
		if err != nil {
			attemptCancel()
			return nil, "", err
		}
		req.Header.Set("User-Agent", hlsBrowserUA)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Origin", "https://x.com")
		req.Header.Set("Referer", "https://x.com/")
		if rangeLen > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rangeStart, rangeStart+rangeLen-1))
		}
		// Force a fresh TCP socket on retries so a poisoned keep-alive/proxy tunnel is never reused.
		if attempt > 0 {
			req.Close = true
		}

		resp, err := client.Do(req)
		if err != nil {
			attemptCancel()
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			lastErr = twitter.FormatBroadcastNetworkError(host, fmt.Errorf("拉取 HLS 数据失败: %w", err))
			continue
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			attemptCancel()
			lastErr = fmt.Errorf("HLS 服务器返回 HTTP %d（%s）", resp.StatusCode, host)
			if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
				break // non-retryable
			}
			continue
		}

		var (
			lastDataNano atomic.Int64
			stalled      atomic.Bool
			doneRead     = make(chan struct{})
			watchWG      sync.WaitGroup
		)
		lastDataNano.Store(time.Now().UnixNano())

		watchWG.Add(1)
		go func() {
			defer watchWG.Done()
			ticker := time.NewTicker(tickInterval)
			defer ticker.Stop()
			for {
				select {
				case <-doneRead:
					return
				case <-ctx.Done():
					attemptCancel()
					return
				case now := <-ticker.C:
					if time.Duration(now.UnixNano()-lastDataNano.Load()) > stallTimeout {
						stalled.Store(true)
						attemptCancel()
						return
					}
				}
			}
		}()

		var buf bytes.Buffer
		if resp.ContentLength > 0 && resp.ContentLength <= maxBytes {
			buf.Grow(int(resp.ContentLength))
		}
		tmp := make([]byte, hlsReadBufSize)
		lr := io.LimitReader(resp.Body, maxBytes)
		var (
			attemptBytes int64
			readErr      error
		)
		for {
			n, rerr := lr.Read(tmp)
			if n > 0 {
				lastDataNano.Store(time.Now().UnixNano())
				buf.Write(tmp[:n])
				attemptBytes += int64(n)
				if onBytes != nil {
					onBytes(int64(n))
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					readErr = rerr
				}
				break
			}
		}

		close(doneRead)
		watchWG.Wait()
		_ = resp.Body.Close()
		attemptCancel()

		if readErr == nil && resp.ContentLength > 0 && resp.ContentLength <= maxBytes && int64(buf.Len()) < resp.ContentLength {
			readErr = io.ErrUnexpectedEOF
		}

		if readErr != nil {
			if onBytes != nil && attemptBytes > 0 {
				onBytes(-attemptBytes)
			}
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			if stalled.Load() {
				lastErr = twitter.FormatBroadcastNetworkError(host, fmt.Errorf("读取 HLS 分片停滞超时（超过 %v 无数据）", stallTimeout))
			} else {
				lastErr = twitter.FormatBroadcastNetworkError(host, fmt.Errorf("读取 HLS 分片中断: %w", readErr))
			}
			continue
		}

		finalURL := parsedURL.String()
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL.String()
		}
		return buf.Bytes(), finalURL, nil
	}
	return nil, "", lastErr
}

func parseHLSMediaPlaylist(playlistURL string, body []byte) (*hlsMediaPlaylist, error) {
	base, err := url.Parse(strings.TrimSpace(playlistURL))
	if err != nil {
		return nil, err
	}
	pl := &hlsMediaPlaylist{}
	var (
		seqNum      uint64
		keyMethod   string
		keyURL      string
		keyIV       []byte
		pendingDur  float64
		hasExtInf   bool
		brStart     int64
		brLen       int64
		lastByteEnd int64
	)

	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			if n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64); err == nil {
				seqNum = n
			}
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			attrs := parseHLSAttrs(strings.TrimPrefix(line, "#EXT-X-KEY:"))
			keyMethod = strings.ToUpper(attrs["METHOD"])
			if keyMethod == "NONE" {
				keyMethod = ""
				keyURL = ""
				keyIV = nil
			} else {
				if u := attrs["URI"]; u != "" {
					keyURL = resolveRelativeURI(base, u)
				}
				if ivHex := strings.TrimPrefix(strings.TrimPrefix(attrs["IV"], "0x"), "0X"); ivHex != "" {
					if decoded, derr := hex.DecodeString(ivHex); derr == nil && len(decoded) == 16 {
						keyIV = decoded
					}
				} else {
					keyIV = nil
				}
			}
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			attrs := parseHLSAttrs(strings.TrimPrefix(line, "#EXT-X-MAP:"))
			if u := attrs["URI"]; u != "" {
				pl.InitURI = resolveRelativeURI(base, u)
			}
			if br := attrs["BYTERANGE"]; br != "" {
				l, off, ok := parseHLSByteRange(br, 0)
				if ok {
					pl.InitByteRangeStart = off
					pl.InitByteRangeLen = l
				}
			}
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			l, off, ok := parseHLSByteRange(strings.TrimPrefix(line, "#EXT-X-BYTERANGE:"), lastByteEnd)
			if ok {
				brStart = off
				brLen = l
				lastByteEnd = off + l
			}
		case strings.HasPrefix(line, "#EXTINF:"):
			raw := strings.TrimPrefix(line, "#EXTINF:")
			if comma := strings.IndexByte(raw, ','); comma >= 0 {
				raw = raw[:comma]
			}
			pendingDur, _ = strconv.ParseFloat(strings.TrimSpace(raw), 64)
			hasExtInf = true
		case strings.HasPrefix(line, "#"):
			continue
		default:
			if hasExtInf || (!strings.HasPrefix(line, "#") && line != "") {
				seg := hlsSegment{
					URI:            resolveRelativeURI(base, line),
					Duration:       pendingDur,
					SeqNum:         seqNum,
					KeyMethod:      keyMethod,
					KeyURL:         keyURL,
					KeyIV:          keyIV,
					ByteRangeStart: brStart,
					ByteRangeLen:   brLen,
				}
				pl.Segments = append(pl.Segments, seg)
				seqNum++
				pendingDur = 0
				hasExtInf = false
				brStart = 0
				brLen = 0
			}
		}
	}
	return pl, nil
}

func parseHLSAttrs(s string) map[string]string {
	out := make(map[string]string)
	i, n := 0, len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == ',') {
			i++
		}
		kStart := i
		for i < n && s[i] != '=' && s[i] != ',' {
			i++
		}
		if i >= n || s[i] != '=' {
			break
		}
		key := strings.ToUpper(strings.TrimSpace(s[kStart:i]))
		i++
		var val string
		if i < n && s[i] == '"' {
			i++
			vStart := i
			for i < n && s[i] != '"' {
				i++
			}
			val = s[vStart:i]
			if i < n && s[i] == '"' {
				i++
			}
		} else {
			vStart := i
			for i < n && s[i] != ',' {
				i++
			}
			val = strings.TrimSpace(s[vStart:i])
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

func parseHLSByteRange(raw string, defaultOffset int64) (length, offset int64, ok bool) {
	raw = strings.TrimSpace(raw)
	if at := strings.IndexByte(raw, '@'); at >= 0 {
		l, err1 := strconv.ParseInt(strings.TrimSpace(raw[:at]), 10, 64)
		o, err2 := strconv.ParseInt(strings.TrimSpace(raw[at+1:]), 10, 64)
		if err1 == nil && err2 == nil && l > 0 && o >= 0 {
			return l, o, true
		}
		return 0, 0, false
	}
	l, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || l <= 0 {
		return 0, 0, false
	}
	return l, defaultOffset, true
}

func resolveRelativeURI(base *url.URL, raw string) string {
	ref, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	return base.ResolveReference(ref).String()
}

func decryptHLSAES128(data, key, explicitIV []byte, seqNum uint64) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("AES-128 加密分片长度无效: %d", len(data))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, aes.BlockSize)
	if len(explicitIV) == aes.BlockSize {
		copy(iv, explicitIV)
	} else {
		binary.BigEndian.PutUint64(iv[8:], seqNum)
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)

	// Strip PKCS#7 padding.
	pad := int(out[len(out)-1])
	if pad > 0 && pad <= aes.BlockSize && pad <= len(out) {
		valid := true
		for i := len(out) - pad; i < len(out); i++ {
			if int(out[i]) != pad {
				valid = false
				break
			}
		}
		if valid {
			out = out[:len(out)-pad]
		}
	}
	return out, nil
}

func looksLikeMPEGTS(data []byte) bool {
	if len(data) < tsPacketSize {
		return false
	}
	if data[0] == tsSyncByte && (len(data) < 2*tsPacketSize || data[tsPacketSize] == tsSyncByte) {
		return true
	}
	// Allow tiny leading ID3 metadata tag before first 0x47 sync byte.
	limit := len(data) - tsPacketSize
	if limit > 4096 {
		limit = 4096
	}
	for i := 0; i <= limit; i++ {
		if data[i] == tsSyncByte && (i+tsPacketSize >= len(data) || data[i+tsPacketSize] == tsSyncByte) {
			return true
		}
	}
	return false
}

func looksLikeISOBMFF(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	tag := string(data[4:8])
	return tag == "ftyp" || tag == "styp" || tag == "moof" || tag == "sidx" || tag == "moov"
}
