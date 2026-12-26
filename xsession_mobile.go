//go:build android || ios

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"twitter-downloader/internal/androidbridge"
	"twitter-downloader/internal/app"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

const (
	androidAccountSlot = "account"
	androidTweetSlot   = "tweet"
)

// mobileXAuthService implements app.AuthService on Android using Android's native WebView,
// shared CookieManager, ProxyController, and Material 3 pushed login/browser pages.
type mobileXAuthService struct {
	proxyRouter *netutil.ProxyRouter
	parentWinFn func() *mygo.Window

	mu                     sync.Mutex
	proxyKey               string
	proxyClose             func()
	loginWin               *mygo.Window
	loginStop              chan struct{}
	workerHandle           string
	workerSeenIDs          map[string]bool
	workerSeq              int
	workerLastBottomCursor string

	fetchMu sync.Mutex
}

func newMobileXAuthService(proxyRouter *netutil.ProxyRouter, parentWinFn func() *mygo.Window) *mobileXAuthService {
	return &mobileXAuthService{
		proxyRouter:   proxyRouter,
		parentWinFn:   parentWinFn,
		workerSeenIDs: make(map[string]bool),
	}
}

func (s *mobileXAuthService) Available() bool {
	return mygo.WebViewAvailable() && androidbridge.Available()
}

func (s *mobileXAuthService) syncProxyLocked(ctx context.Context) error {
	if s.proxyRouter == nil || !androidbridge.Available() {
		return nil
	}
	mode, raw := s.proxyRouter.Settings()
	desiredKey := string(mode) + "|" + raw
	if s.proxyKey == desiredKey {
		return nil
	}
	if s.proxyClose != nil {
		s.proxyClose()
		s.proxyClose = nil
	}

	wvProxy, err := s.proxyRouter.ResolveWebViewProxy()
	if err != nil {
		return err
	}
	if err := androidbridge.SetWebViewProxy(ctx, wvProxy.HTTPProxy); err != nil {
		if wvProxy.Close != nil {
			wvProxy.Close()
		}
		return err
	}
	s.proxyKey = desiredKey
	s.proxyClose = wvProxy.Close
	return nil
}

func (s *mobileXAuthService) SyncProxy() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.syncProxyLocked(ctx)
}

func (s *mobileXAuthService) CheckSession(ctx context.Context) (app.AuthState, error) {
	if !s.Available() {
		return app.AuthState{}, nil
	}
	ok, err := androidbridge.HasXCookies(ctx)
	if err != nil || !ok {
		return app.AuthState{LoggedIn: false}, err
	}
	return app.AuthState{LoggedIn: true}, nil
}

func (s *mobileXAuthService) OpenLogin(onUpdate func(app.AuthState)) error {
	if !s.Available() {
		return fmt.Errorf("当前设备 WebView 不可用")
	}

	s.mu.Lock()
	_ = s.syncProxyLocked(context.Background())
	if s.loginWin != nil && !s.loginWin.IsDestroyed() {
		win := s.loginWin
		s.mu.Unlock()
		win.Show()
		return nil
	}

	var parent *mygo.Window
	if s.parentWinFn != nil {
		parent = s.parentWinFn()
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "登录 X 账号",
		URL:             "https://x.com/i/flow/login",
		Hidden:          parent != nil,
		BackgroundColor: "#000000",
		Page: mygo.PageOptions{
			PreloadScript: xPreloadJS,
		},
	})
	if parent != nil {
		parent.Push(win)
	} else {
		win.Show()
	}

	stopCh := make(chan struct{})
	s.loginWin = win
	s.loginStop = stopCh
	s.mu.Unlock()

	var notifyOnce sync.Once
	finish := func(st app.AuthState) {
		notifyOnce.Do(func() {
			if onUpdate != nil {
				onUpdate(st)
			}
		})
	}

	win.OnClosed(func() {
		s.mu.Lock()
		if s.loginWin == win {
			s.loginWin = nil
			if s.loginStop == stopCh {
				close(stopCh)
				s.loginStop = nil
			}
		}
		s.mu.Unlock()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			ok, _ := androidbridge.HasXCookies(ctx)
			finish(app.AuthState{LoggedIn: ok})
		}()
	})

	go func() {
		ticker := time.NewTicker(700 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if win.IsDestroyed() {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				ok, err := androidbridge.HasXCookies(ctx)
				cancel()
				if err != nil || !ok {
					continue
				}
				page := win.Page()
				curURL := ""
				if page != nil {
					curURL = page.URL()
				}
				if isXLoginFlowURL(curURL) {
					continue
				}

				me := ""
				for i := 0; i < 4; i++ {
					if page != nil {
						if got, err := mygo.EvalAs[string](page, `window.__xflow ? window.__xflow.detectMe() : ""`); err == nil && strings.TrimSpace(got) != "" {
							me = strings.TrimSpace(got)
							break
						}
					}
					select {
					case <-stopCh:
						return
					case <-time.After(350 * time.Millisecond):
					}
				}

				finish(app.AuthState{LoggedIn: true, ScreenName: me})
				if !win.IsDestroyed() {
					win.Close()
				}
				return
			}
		}
	}()

	return nil
}

func (s *mobileXAuthService) OpenBrowserWindow() error {
	return s.OpenBrowserURL("https://x.com/home")
}

func (s *mobileXAuthService) OpenBrowserURL(targetURL string) error {
	if !s.Available() {
		return fmt.Errorf("当前设备 WebView 不可用")
	}
	target := strings.TrimSpace(targetURL)
	if !strings.HasPrefix(target, "https://x.com/") && !strings.HasPrefix(target, "https://twitter.com/") {
		target = "https://x.com/home"
	}

	s.mu.Lock()
	_ = s.syncProxyLocked(context.Background())
	var parent *mygo.Window
	if s.parentWinFn != nil {
		parent = s.parentWinFn()
	}
	s.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "X 内置浏览器",
		URL:             target,
		Hidden:          parent != nil,
		BackgroundColor: "#000000",
		Page: mygo.PageOptions{
			PreloadScript: xPreloadJS,
		},
	})
	if parent != nil {
		parent.Push(win)
	} else {
		win.Show()
	}
	return nil
}

func (s *mobileXAuthService) ImportCookies(ctx context.Context, authToken, ct0 string) (app.AuthState, error) {
	if !s.Available() {
		return app.AuthState{}, fmt.Errorf("当前设备 WebView 不可用")
	}
	if err := androidbridge.SetXCookies(ctx, authToken, ct0); err != nil {
		return app.AuthState{}, fmt.Errorf("写入 X Cookie 失败: %w", err)
	}
	return app.AuthState{LoggedIn: true}, nil
}

func (s *mobileXAuthService) Logout(ctx context.Context) error {
	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	s.mu.Lock()
	if s.loginWin != nil && !s.loginWin.IsDestroyed() {
		s.loginWin.Close()
	}
	s.workerHandle = ""
	s.workerSeenIDs = make(map[string]bool)
	s.workerSeq = 0
	s.workerLastBottomCursor = ""
	s.mu.Unlock()

	_ = androidbridge.WorkerDestroy(ctx, androidAccountSlot)
	_ = androidbridge.WorkerDestroy(ctx, androidTweetSlot)
	return androidbridge.ClearXCookies(ctx)
}

func (s *mobileXAuthService) FetchAccountMedia(ctx context.Context, rawHandle, cursor string, _ int) (*twitter.AccountMediaPage, error) {
	handle, err := twitter.ParseAccountHandle(rawHandle)
	if err != nil {
		return nil, err
	}
	if !s.Available() {
		return nil, fmt.Errorf("内置浏览器不可用")
	}

	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	s.mu.Lock()
	_ = s.syncProxyLocked(ctx)
	s.mu.Unlock()

	ok, err := androidbridge.HasXCookies(ctx)
	if err != nil || !ok {
		return nil, app.ErrAuthExpired
	}

	lowerHandle := strings.ToLower(handle)
	isFirstPage := strings.TrimSpace(cursor) == "" || !strings.HasPrefix(cursor, "wv|") || s.workerHandle != lowerHandle

	if isFirstPage {
		s.workerHandle = lowerHandle
		s.workerSeenIDs = make(map[string]bool)
		s.workerLastBottomCursor = ""
		prevDocID, _ := androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow ? window.__xflow.reset() : ""`)
		s.workerSeq = 0
		targetURL := fmt.Sprintf("https://x.com/%s/media", url.PathEscape(handle))
		if strings.HasPrefix(lowerHandle, "id:") {
			targetURL = fmt.Sprintf("https://x.com/i/user/%s", url.PathEscape(strings.TrimPrefix(lowerHandle, "id:")))
		}
		if err := androidbridge.WorkerLoad(ctx, androidAccountSlot, targetURL, xPreloadJS); err != nil {
			return nil, fmt.Errorf("加载 X 主页失败: %w", err)
		}
		return s.collectAccountPage(ctx, lowerHandle, 1, true, prevDocID)
	}

	nextIdx := 2
	parts := strings.Split(cursor, "|")
	if len(parts) == 3 {
		if n, err := strconv.Atoi(parts[2]); err == nil && n >= 1 {
			nextIdx = n + 1
		}
	}
	_, _ = androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow && window.__xflow.scrollMore()`)
	return s.collectAccountPage(ctx, lowerHandle, nextIdx, false, "")
}

func drainAndroidWorkerEvents(ctx context.Context, slot string, seq *int) (*drainPayload, error) {
	raw, err := androidbridge.WorkerEval(ctx, slot, fmt.Sprintf(`window.__xflow ? window.__xflow.drain(%d) : ""`, *seq))
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var dp drainPayload
	if err := json.Unmarshal([]byte(raw), &dp); err != nil {
		return nil, err
	}
	if dp.Seq > *seq {
		*seq = dp.Seq
	}
	return &dp, nil
}

func diagnoseAndroidWorker(ctx context.Context, slot string) pageDiagnosis {
	raw, err := androidbridge.WorkerEval(ctx, slot, `window.__xflow ? window.__xflow.diagnose() : ""`)
	if err != nil || strings.TrimSpace(raw) == "" {
		return pageDiagnosis{}
	}
	var d pageDiagnosis
	_ = json.Unmarshal([]byte(raw), &d)
	return d
}

func (s *mobileXAuthService) collectAccountPage(ctx context.Context, lowerHandle string, pageIdx int, isFirst bool, prevDocID string) (*twitter.AccountMediaPage, error) {
	timeout := 16 * time.Second
	if isFirst {
		timeout = 28 * time.Second
	}
	startedAt := time.Now()
	deadline := startedAt.Add(timeout)

	var (
		profile           *twitter.AccountProfile
		tweets            []*twitter.Tweet
		activeDocID       string
		gotMediaResp      bool
		gotMediaAt        time.Time
		hasBottom         bool
		hasNewerBottom    bool
		gateClicks        int
		lastGateCheck     = startedAt
		triedMediaTab     bool
		lastDiagCheck     = startedAt
		scrolledExtra     bool
		emptyPagesSkipped int
		lastScrollTime    = startedAt
	)

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainAndroidWorkerEvents(ctx, androidAccountSlot, &s.workerSeq)
		if err == nil && dp != nil {
			if isFirst && prevDocID != "" && dp.DocID == prevDocID && time.Since(startedAt) < 3*time.Second {
				s.workerSeq = 0
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(140 * time.Millisecond):
				}
				continue
			}
			if dp.DocID != "" && dp.DocID != activeDocID {
				activeDocID = dp.DocID
				s.workerSeq = dp.Seq
			}
			if isXAuthExpiredURL(dp.URL) {
				return nil, app.ErrAuthExpired
			}
			if isFirst && !docURLMatchesTarget(dp.URL, lowerHandle) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(160 * time.Millisecond):
				}
				continue
			}

			for _, ev := range dp.Events {
				switch ev.Kind {
				case "profile":
					if ev.Status == 401 {
						return nil, app.ErrAuthExpired
					}
					if ev.Status == 429 || isGraphQLRateLimited(ev.Body) {
						return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请等待 1–2 分钟后重试")
					}
					p, reason, perr := twitter.ParseGraphQLProfileStatus([]byte(ev.Body))
					if reason != "" && urlTargetsHandle(ev.URL, lowerHandle) {
						return nil, formatUnavailableProfileError(lowerHandle, reason)
					}
					if perr == nil && profileMatchesTarget(p, lowerHandle) {
						profile = twitter.MergeAccountProfile(profile, p)
					}
				case "media", "tweets":
					if ev.Status == 401 {
						return nil, app.ErrAuthExpired
					}
					if ev.Status == 429 || isGraphQLRateLimited(ev.Body) {
						return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请等待 1–2 分钟后点击「加载更多」继续抓取")
					}
					if ev.Status >= 500 {
						return nil, fmt.Errorf("X 服务器暂时繁忙（HTTP %d），请稍后重试", ev.Status)
					}

					tws, bottom, p, terr := twitter.ParseGraphQLTimeline([]byte(ev.Body), false)
					if terr == nil {
						if profileMatchesTarget(p, lowerHandle) {
							profile = twitter.MergeAccountProfile(profile, p)
						}
						addedNow := 0
						var vmapClient *http.Client
						for _, tw := range tws {
							if tw.ID == "" || s.workerSeenIDs[tw.ID] {
								continue
							}
							if len(tw.PendingVMAPs) > 0 && len(tw.Media) == 0 {
								if vmapClient == nil {
									vmapClient = s.proxyRouter.NewHTTPClient(10 * time.Second)
								}
								twitter.EnrichTweetVMAP(ctx, vmapClient, tw)
							}
							if len(tw.AllMedia(false)) == 0 {
								continue
							}
							s.workerSeenIDs[tw.ID] = true
							tweets = append(tweets, tw)
							addedNow++
						}
						hasTimeline := len(tws) > 0 || bottom != "" ||
							strings.Contains(ev.Body, `"instructions"`) ||
							strings.Contains(ev.Body, `"entries"`)
						if addedNow > 0 || (ev.Kind == "media" && hasTimeline) || (!isFirst && hasTimeline) {
							gotMediaResp = true
							if gotMediaAt.IsZero() {
								gotMediaAt = time.Now()
							}
						}
						if bottom != "" {
							hasBottom = true
							if bottom != s.workerLastBottomCursor {
								hasNewerBottom = true
								s.workerLastBottomCursor = bottom
							}
						}
					}
				}
			}
		}

		if isFirst && len(tweets) == 0 && gateClicks < 6 && time.Since(lastGateCheck) > 1500*time.Millisecond {
			lastGateCheck = time.Now()
			if res, _ := androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow ? String(!!window.__xflow.clickInterstitial()) : "false"`); res == "true" {
				gateClicks++
				lastScrollTime = time.Now()
			} else if !triedMediaTab && ((gateClicks > 0 && time.Since(lastScrollTime) > 2200*time.Millisecond) || (!gotMediaResp && time.Since(startedAt) > 5500*time.Millisecond)) {
				triedMediaTab = true
				_, _ = androidbridge.WorkerEval(ctx, androidAccountSlot, fmt.Sprintf(`window.__xflow && window.__xflow.ensureMediaTab(%q)`, lowerHandle))
			}
		}

		if isFirst && !gotMediaResp && len(tweets) == 0 && time.Since(startedAt) > 4500*time.Millisecond && time.Since(lastDiagCheck) > 3000*time.Millisecond {
			lastDiagCheck = time.Now()
			diag := diagnoseAndroidWorker(ctx, androidAccountSlot)
			if terminalErr := detectTerminalPageError(lowerHandle, profile, diag); terminalErr != nil {
				return nil, terminalErr
			}
		}

		if isFirst && gotMediaResp && len(tweets) > 0 && len(tweets) < 16 && hasBottom && !scrolledExtra && time.Since(gotMediaAt) > 350*time.Millisecond {
			scrolledExtra = true
			lastScrollTime = time.Now()
			_, _ = androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow && window.__xflow.scrollMore()`)
			gotMediaAt = time.Time{}
			gotMediaResp = false
			hasNewerBottom = false
			continue
		}

		if gotMediaResp && len(tweets) == 0 && hasNewerBottom && emptyPagesSkipped < 2 {
			emptyPagesSkipped++
			lastScrollTime = time.Now()
			_, _ = androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow && window.__xflow.scrollMore()`)
			gotMediaAt = time.Time{}
			gotMediaResp = false
			hasNewerBottom = false
			continue
		}

		if !isFirst && !gotMediaResp && time.Since(lastScrollTime) > 2500*time.Millisecond {
			lastScrollTime = time.Now()
			_, _ = androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow && window.__xflow.scrollMore()`)
		}

		if gotMediaResp {
			if !isFirst {
				break
			}
			if len(tweets) > 0 && (profile != nil || time.Since(gotMediaAt) > 900*time.Millisecond) {
				break
			}
			if len(tweets) == 0 && time.Since(gotMediaAt) > 3500*time.Millisecond {
				break
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(240 * time.Millisecond):
		}
	}

	if profile == nil && len(tweets) > 0 {
		a := tweets[0].Author
		profile = &twitter.AccountProfile{
			Name:       a.Name,
			ScreenName: a.ScreenName,
			AvatarURL:  a.AvatarURL,
		}
	}
	if !gotMediaResp && len(tweets) == 0 {
		if isFirst {
			diag := diagnoseAndroidWorker(ctx, androidAccountSlot)
			return nil, formatFirstPageFailure(lowerHandle, profile, diag)
		}
		hint, _ := androidbridge.WorkerEval(ctx, androidAccountSlot, `window.__xflow ? window.__xflow.pageHint() : "idle"`)
		switch hint {
		case "error":
			return nil, fmt.Errorf("X 页面暂时加载失败（可能触发频控），请稍后点击「加载更多」重试")
		case "loading":
			return nil, fmt.Errorf("等待 X 返回下一页超时，请点击「加载更多」重试")
		default:
			return &twitter.AccountMediaPage{Profile: profile, Tweets: nil, NextCursor: ""}, nil
		}
	}

	nextCursor := ""
	if len(tweets) > 0 && (hasBottom || isFirst || len(tweets) >= 8) {
		nextCursor = fmt.Sprintf("wv|%s|%d", lowerHandle, pageIdx)
	}
	return &twitter.AccountMediaPage{
		Profile:    profile,
		Tweets:     tweets,
		NextCursor: nextCursor,
	}, nil
}

func (s *mobileXAuthService) ResolveTweet(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error) {
	if !s.Available() || !ref.HasTarget() {
		return nil, fmt.Errorf("内置登录会话不可用")
	}

	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	s.mu.Lock()
	_ = s.syncProxyLocked(ctx)
	s.mu.Unlock()

	ok, err := androidbridge.HasXCookies(ctx)
	if err != nil || !ok {
		return nil, app.ErrAuthExpired
	}

	if ref.BroadcastID != "" {
		return s.resolveBroadcastLocked(ctx, ref.BroadcastID)
	}
	return s.resolveTweetLocked(ctx, ref, 0)
}

func (s *mobileXAuthService) resolveBroadcastLocked(ctx context.Context, broadcastID string) (*twitter.Tweet, error) {
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = androidbridge.WorkerDestroy(cleanupCtx, androidTweetSlot)
	}()

	targetURL := "https://x.com/i/broadcasts/" + url.PathEscape(broadcastID)
	if err := androidbridge.WorkerLoad(ctx, androidTweetSlot, targetURL, xPreloadJS); err != nil {
		return nil, err
	}

	seq := 0
	startedAt := time.Now()
	deadline := startedAt.Add(24 * time.Second)
	var (
		bInfo          *twitter.BroadcastInfo
		bInfoAt        time.Time
		playbackURL    string
		playbackAt     time.Time
		lastStreamStat string
		fetchedStream  bool
		lastGateCheck  = startedAt
		gateClicks     int
	)

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainAndroidWorkerEvents(ctx, androidTweetSlot, &seq)
		if err == nil && dp != nil {
			if isXAuthExpiredURL(dp.URL) {
				return nil, app.ErrAuthExpired
			}
			for _, ev := range dp.Events {
				switch ev.Kind {
				case "broadcast":
					if ev.Status == 401 {
						return nil, app.ErrAuthExpired
					}
					if ev.Status == 429 || isGraphQLRateLimited(ev.Body) {
						return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请稍后重试")
					}
					if info, berr := twitter.ParseBroadcastQueryJSON([]byte(ev.Body), broadcastID); berr == nil && info != nil {
						bInfo = mergeBroadcastInfo(bInfo, info)
						if bInfoAt.IsZero() {
							bInfoAt = time.Now()
						}
					}
				case "live_stream":
					if ev.Status == 401 {
						return nil, app.ErrAuthExpired
					}
					if ev.Status == 429 {
						return nil, fmt.Errorf("触发 X 直播流接口频控（HTTP 429），请稍后重试")
					}
					pb, st, extra := parseLiveStreamEvent(ev, broadcastID)
					if st != "" {
						lastStreamStat = st
					}
					if extra != nil {
						bInfo = mergeBroadcastInfo(bInfo, extra)
					}
					if pb != "" && playbackURL == "" {
						playbackURL = pb
						playbackAt = time.Now()
					}
				}
			}
		}

		if bInfo != nil && bInfo.MediaKey != "" && playbackURL == "" && !fetchedStream && time.Since(bInfoAt) > 900*time.Millisecond {
			fetchedStream = true
			_, _ = androidbridge.WorkerEval(ctx, androidTweetSlot, fmt.Sprintf(`window.__xflow && window.__xflow.fetchLiveStream(%q)`, bInfo.MediaKey))
		}

		if playbackURL != "" && (bInfo != nil || time.Since(playbackAt) > 1200*time.Millisecond) {
			client := s.proxyRouter.NewHTTPClient(12 * time.Second)
			return buildResolvedBroadcastTweet(ctx, client, broadcastID, bInfo, playbackURL), nil
		}

		if gateClicks < 3 && time.Since(lastGateCheck) > 2000*time.Millisecond {
			lastGateCheck = time.Now()
			if res, _ := androidbridge.WorkerEval(ctx, androidTweetSlot, `window.__xflow ? String(!!window.__xflow.clickInterstitial()) : "false"`); res == "true" {
				gateClicks++
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(240 * time.Millisecond):
		}
	}

	if playbackURL != "" {
		client := s.proxyRouter.NewHTTPClient(12 * time.Second)
		return buildResolvedBroadcastTweet(ctx, client, broadcastID, bInfo, playbackURL), nil
	}
	if bInfo != nil && bInfo.State == "ENDED" && !bInfo.AvailableForReplay {
		return nil, fmt.Errorf("该 X 直播（%s）已结束且主播未开放回放", broadcastID)
	}
	diag := diagnoseAndroidWorker(ctx, androidTweetSlot)
	if label := strings.TrimSpace(diag.EmptyHeader); label != "" {
		return nil, fmt.Errorf("登录态解析直播 %s 失败（%s）", broadcastID, truncateDiag(label, 60))
	}
	if lastStreamStat != "" {
		return nil, fmt.Errorf("登录态未能获取直播 %s 的播放地址（状态：%s）", broadcastID, lastStreamStat)
	}
	return nil, fmt.Errorf("登录态解析直播 %s 超时，请确认链接有效或检查网络代理", broadcastID)
}

func (s *mobileXAuthService) resolveTweetLocked(ctx context.Context, ref twitter.TweetRef, depth int) (*twitter.Tweet, error) {
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = androidbridge.WorkerDestroy(cleanupCtx, androidTweetSlot)
	}()

	user := ref.ScreenName
	if user == "" {
		user = "i"
	}
	targetURL := fmt.Sprintf("https://x.com/%s/status/%s", url.PathEscape(user), url.PathEscape(ref.TweetID))
	if err := androidbridge.WorkerLoad(ctx, androidTweetSlot, targetURL, xPreloadJS); err != nil {
		return nil, err
	}

	var vmapClient *http.Client
	getVMAPClient := func() *http.Client {
		if vmapClient == nil {
			vmapClient = s.proxyRouter.NewHTTPClient(10 * time.Second)
		}
		return vmapClient
	}

	enrichTweet := func(tw *twitter.Tweet) {
		if tw == nil {
			return
		}
		if len(tw.PendingVMAPs) > 0 || (tw.QuotedTweet != nil && len(tw.QuotedTweet.PendingVMAPs) > 0) {
			twitter.EnrichTweetVMAP(ctx, getVMAPClient(), tw)
		}
	}

	resolveConfigItem := func(ev capturedEvent) *twitter.MediaItem {
		directItem, vmapRef := twitter.ParseVideoConfig([]byte(ev.Body), ref.TweetID, ref.ScreenName)
		if vmapRef != nil {
			if variants, err := twitter.ResolveVMAPVariants(ctx, getVMAPClient(), vmapRef.URL); err == nil && len(variants) > 0 {
				w, h := vmapRef.Width, vmapRef.Height
				if w == 0 || h == 0 {
					w, h = variants[0].Width, variants[0].Height
				}
				return &twitter.MediaItem{
					ID:           vmapRef.ID,
					TweetID:      ref.TweetID,
					AuthorHandle: ref.ScreenName,
					Index:        1,
					Type:         twitter.MediaVideo,
					ThumbnailURL: vmapRef.ThumbnailURL,
					Width:        w,
					Height:       h,
					DurationSec:  vmapRef.DurationSec,
					Variants:     variants,
				}
			}
		}
		return directItem
	}

	seq := 0
	startedAt := time.Now()
	lastGateCheck := startedAt
	gateClicks := 0
	deadline := startedAt.Add(22 * time.Second)

	var (
		matchedEmpty      *twitter.Tweet
		matchedEmptyAt    time.Time
		configItem        *twitter.MediaItem
		configExactMatch  bool
		livePlaybackURL   string
		requestedLiveKeys = make(map[string]bool)
	)

	tryFetchBroadcastMediaKeys := func(tw *twitter.Tweet) {
		if tw == nil {
			return
		}
		for _, br := range tw.PendingBroadcasts {
			if br.MediaKey != "" && !requestedLiveKeys[br.MediaKey] {
				requestedLiveKeys[br.MediaKey] = true
				_, _ = androidbridge.WorkerEval(ctx, androidTweetSlot, fmt.Sprintf(`window.__xflow && window.__xflow.fetchLiveStream(%q)`, br.MediaKey))
			}
		}
	}

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainAndroidWorkerEvents(ctx, androidTweetSlot, &seq)
		if err == nil && dp != nil {
			if isXAuthExpiredURL(dp.URL) {
				return nil, app.ErrAuthExpired
			}
			for _, ev := range dp.Events {
				if ev.Kind == "live_stream" {
					pb, _, _ := parseLiveStreamEvent(ev, "")
					if pb != "" {
						livePlaybackURL = pb
						if matchedEmpty != nil {
							var bRef twitter.BroadcastRef
							if len(matchedEmpty.PendingBroadcasts) > 0 {
								bRef = matchedEmpty.PendingBroadcasts[0]
							}
							if attachBroadcastStreamMedia(ctx, getVMAPClient(), matchedEmpty, bRef, livePlaybackURL) {
								return matchedEmpty, nil
							}
						}
					}
					continue
				}

				if ev.Kind == "video_config" {
					if ev.Status >= 400 || len(ev.Body) < 2 {
						continue
					}
					isExactID := strings.Contains(ev.URL, ref.TweetID)
					if isExactID || !configExactMatch {
						if item := resolveConfigItem(ev); item != nil {
							configItem = item
							configExactMatch = isExactID
						}
					}
					if matchedEmpty != nil && configItem != nil {
						attachConfigMedia(matchedEmpty, configItem)
						return matchedEmpty, nil
					}
					continue
				}

				if ev.Kind != "tweet" && !((ev.Kind == "media" || ev.Kind == "tweets") && strings.Contains(ev.Body, ref.TweetID)) {
					continue
				}
				if ev.Status == 401 {
					return nil, app.ErrAuthExpired
				}
				if ev.Status == 429 || isGraphQLRateLimited(ev.Body) {
					return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请稍后重试")
				}
				tws, _, _, terr := twitter.ParseGraphQLTimeline([]byte(ev.Body), true)
				if terr != nil {
					continue
				}

				byID := make(map[string]*twitter.Tweet, len(tws))
				for _, tw := range tws {
					if tw != nil && tw.ID != "" {
						byID[tw.ID] = tw
					}
				}

				if target := byID[ref.TweetID]; target != nil {
					if len(target.AllMedia(true)) == 0 {
						enrichTweet(target)
					}
					if len(target.AllMedia(true)) == 0 && configItem != nil {
						attachConfigMedia(target, configItem)
					}
					if len(target.AllMedia(true)) == 0 && livePlaybackURL != "" {
						var bRef twitter.BroadcastRef
						if len(target.PendingBroadcasts) > 0 {
							bRef = target.PendingBroadcasts[0]
						}
						attachBroadcastStreamMedia(ctx, getVMAPClient(), target, bRef, livePlaybackURL)
					}
					if len(target.AllMedia(true)) == 0 && len(target.ReferencedTweetRefs) > 0 {
						for _, subRef := range target.ReferencedTweetRefs {
							if subRef.TweetID != "" {
								if sub := byID[subRef.TweetID]; sub != nil {
									enrichTweet(sub)
									if attachReferencedMedia(target, sub, subRef) {
										break
									}
								}
							}
						}
					}
					if len(target.AllMedia(true)) > 0 {
						return target, nil
					}
					tryFetchBroadcastMediaKeys(target)
					if matchedEmpty == nil {
						matchedEmptyAt = time.Now()
					}
					matchedEmpty = target
					continue
				}

				if matchedEmpty == nil && ev.Kind == "tweet" {
					for _, tw := range tws {
						enrichTweet(tw)
						if len(tw.AllMedia(true)) > 0 {
							return tw, nil
						}
					}
				}
			}
		}

		if matchedEmpty != nil && time.Since(matchedEmptyAt) > 3500*time.Millisecond {
			break
		}

		if gateClicks < 3 && time.Since(lastGateCheck) > 2000*time.Millisecond {
			lastGateCheck = time.Now()
			if res, _ := androidbridge.WorkerEval(ctx, androidTweetSlot, `window.__xflow ? String(!!window.__xflow.clickInterstitial()) : "false"`); res == "true" {
				gateClicks++
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(240 * time.Millisecond):
		}
	}

	if matchedEmpty != nil {
		if configItem != nil {
			attachConfigMedia(matchedEmpty, configItem)
			return matchedEmpty, nil
		}
		if livePlaybackURL != "" {
			var bRef twitter.BroadcastRef
			if len(matchedEmpty.PendingBroadcasts) > 0 {
				bRef = matchedEmpty.PendingBroadcasts[0]
			}
			if attachBroadcastStreamMedia(ctx, getVMAPClient(), matchedEmpty, bRef, livePlaybackURL) {
				return matchedEmpty, nil
			}
		}
		if depth < 1 {
			var followRefs []twitter.TweetRef
			for _, br := range matchedEmpty.PendingBroadcasts {
				if br.BroadcastID != "" {
					followRefs = append(followRefs, twitter.TweetRef{
						RawInput:    "https://x.com/i/broadcasts/" + br.BroadcastID,
						BroadcastID: br.BroadcastID,
					})
				}
			}
			followRefs = append(followRefs, matchedEmpty.ReferencedTweetRefs...)
			if len(followRefs) > 0 {
				_ = androidbridge.WorkerDestroy(ctx, androidTweetSlot)
				limit := len(followRefs)
				if limit > 2 {
					limit = 2
				}
				for _, subRef := range followRefs[:limit] {
					if ctx.Err() != nil {
						break
					}
					var (
						sub    *twitter.Tweet
						subErr error
					)
					if subRef.BroadcastID != "" {
						sub, subErr = s.resolveBroadcastLocked(ctx, subRef.BroadcastID)
					} else {
						sub, subErr = s.resolveTweetLocked(ctx, subRef, depth+1)
					}
					if subErr == nil && sub != nil && attachReferencedMedia(matchedEmpty, sub, subRef) {
						return matchedEmpty, nil
					}
				}
			}
		}
		return matchedEmpty, nil
	}

	diag := diagnoseAndroidWorker(ctx, androidTweetSlot)
	if label := strings.TrimSpace(diag.EmptyHeader); label != "" {
		return nil, fmt.Errorf("登录态解析推文 %s 失败（%s）", ref.TweetID, truncateDiag(label, 60))
	}
	return nil, fmt.Errorf("登录态解析推文 %s 超时", ref.TweetID)
}

func (s *mobileXAuthService) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loginStop != nil {
		close(s.loginStop)
		s.loginStop = nil
	}
	if s.loginWin != nil {
		w := s.loginWin
		s.loginWin = nil
		if !w.IsDestroyed() {
			w.Destroy()
		}
	}
	if s.proxyClose != nil {
		s.proxyClose()
		s.proxyClose = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = androidbridge.WorkerDestroy(ctx, androidAccountSlot)
	_ = androidbridge.WorkerDestroy(ctx, androidTweetSlot)
}
