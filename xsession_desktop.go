//go:build !android && !ios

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

	"twitter-downloader/internal/app"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

const xSessionName = "x-auth"

// desktopXAuthService implements app.AuthService using MyGo's native Edge WebView2 (Windows) /
// WKWebView (macOS) / WebKitGTK (Linux) session. Zero hardcoded GraphQL queryIds, zero manual cookie copying.
type desktopXAuthService struct {
	proxyRouter *netutil.ProxyRouter
	parentWinFn func() *mygo.Window

	mu                     sync.Mutex
	session                *mygo.Session
	proxyKey               string
	proxyClose             func()
	loginWin               *mygo.Window
	loginStop              chan struct{}
	workerWin              *mygo.Window
	workerHandle           string
	workerSeenIDs          map[string]bool
	workerSeq              int
	workerLastBottomCursor string

	fetchMu sync.Mutex
}

func newDesktopXAuthService(proxyRouter *netutil.ProxyRouter, parentWinFn func() *mygo.Window) *desktopXAuthService {
	return &desktopXAuthService{
		proxyRouter:   proxyRouter,
		parentWinFn:   parentWinFn,
		workerSeenIDs: make(map[string]bool),
	}
}

func (s *desktopXAuthService) Available() bool {
	return mygo.WebViewAvailable()
}

func (s *desktopXAuthService) ensureSessionLocked() (*mygo.Session, error) {
	mode, raw := s.proxyRouter.Settings()
	desiredKey := string(mode) + "|" + raw
	if s.session != nil && s.proxyKey == desiredKey {
		return s.session, nil
	}

	// Clean up existing worker/bridge before switching proxy session.
	s.destroyWorkerLocked()
	if s.proxyClose != nil {
		s.proxyClose()
		s.proxyClose = nil
	}

	wvProxy, err := s.proxyRouter.ResolveWebViewProxy()
	if err != nil {
		return nil, err
	}

	opts := mygo.SessionOptions{
		Name: xSessionName,
	}
	if wvProxy.HTTPProxy != "" {
		opts.Proxy = &mygo.SessionProxyConfig{
			HTTPProxy: wvProxy.HTTPProxy,
			Username:  wvProxy.Username,
			Password:  wvProxy.Password,
		}
	}

	sess, err := mygo.NewSessionWithOptions(opts)
	if err != nil {
		if wvProxy.Close != nil {
			wvProxy.Close()
		}
		return nil, fmt.Errorf("初始化内置 X 登录会话失败: %w", err)
	}
	s.session = sess
	s.proxyKey = desiredKey
	s.proxyClose = wvProxy.Close
	return sess, nil
}

func (s *desktopXAuthService) SyncProxy() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return nil
	}
	_, err := s.ensureSessionLocked()
	return err
}

func (s *desktopXAuthService) CheckSession(_ context.Context) (app.AuthState, error) {
	if !s.Available() {
		return app.AuthState{}, nil
	}
	s.mu.Lock()
	sess, err := s.ensureSessionLocked()
	s.mu.Unlock()
	if err != nil {
		return app.AuthState{}, err
	}
	hasAuth, err := hasXAuthCookies(sess)
	if err != nil || !hasAuth {
		return app.AuthState{LoggedIn: false}, err
	}
	return app.AuthState{LoggedIn: true}, nil
}

func hasXAuthCookies(sess *mygo.Session) (bool, error) {
	if sess == nil {
		return false, nil
	}
	cookies, err := sess.Cookies.List(mygo.CookieFilter{URL: "https://x.com"})
	if err != nil {
		return false, err
	}
	var hasToken, hasCT0 bool
	for _, c := range cookies {
		switch c.Name {
		case "auth_token":
			if strings.TrimSpace(c.Value) != "" {
				hasToken = true
			}
		case "ct0":
			if strings.TrimSpace(c.Value) != "" {
				hasCT0 = true
			}
		}
	}
	return hasToken && hasCT0, nil
}

func (s *desktopXAuthService) OpenLogin(onUpdate func(app.AuthState)) error {
	if !s.Available() {
		return fmt.Errorf("当前系统未安装 WebView2 运行时")
	}

	s.mu.Lock()
	sess, err := s.ensureSessionLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}

	// If login window is already open, bring it to front.
	if s.loginWin != nil && !s.loginWin.IsDestroyed() {
		win := s.loginWin
		s.mu.Unlock()
		win.Show()
		win.Focus()
		return nil
	}

	var parent *mygo.Window
	if s.parentWinFn != nil {
		parent = s.parentWinFn()
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "登录 X 账号 — 登录成功后将自动关闭并同步",
		URL:             "https://x.com/i/flow/login",
		Width:           560,
		Height:          740,
		MinWidth:        420,
		MinHeight:       560,
		Parent:          parent,
		BackgroundColor: "#000000",
		Page: mygo.PageOptions{
			Session:       sess,
			PreloadScript: xPreloadJS,
		},
	})

	// Allow Google / Apple OAuth popups opened from X's login page to share the same session.
	if page := win.Page(); page != nil {
		page.SetWindowOpenHandler(func(_ mygo.WindowOpenRequest) *mygo.WindowOptions {
			return &mygo.WindowOptions{
				Title:  "账号授权登录",
				Width:  520,
				Height: 680,
				Parent: win,
			}
		})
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

		// Even if user closed the window manually after logging in, check cookies once.
		go func() {
			ok, _ := hasXAuthCookies(sess)
			if ok {
				finish(app.AuthState{LoggedIn: true})
			} else {
				finish(app.AuthState{LoggedIn: false})
			}
		}()
	})

	// Poll every 700ms until auth_token + ct0 exist AND user has left the login/2FA flow.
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
				ok, err := hasXAuthCookies(sess)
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

				// Give X's home page a brief moment to populate the user's @screen_name.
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

func (s *desktopXAuthService) OpenBrowserWindow() error {
	return s.OpenBrowserURL("https://x.com/home")
}

func (s *desktopXAuthService) OpenBrowserURL(targetURL string) error {
	if !s.Available() {
		return fmt.Errorf("当前系统未安装 WebView2 运行时")
	}
	target := strings.TrimSpace(targetURL)
	if !strings.HasPrefix(target, "https://x.com/") && !strings.HasPrefix(target, "https://twitter.com/") {
		target = "https://x.com/home"
	}

	s.mu.Lock()
	sess, err := s.ensureSessionLocked()
	var parent *mygo.Window
	if s.parentWinFn != nil {
		parent = s.parentWinFn()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "X 内置浏览器（可直接查看此账号或调整敏感内容设置）",
		URL:             target,
		Width:           1020,
		Height:          740,
		Parent:          parent,
		BackgroundColor: "#000000",
		Page: mygo.PageOptions{
			Session:       sess,
			PreloadScript: xPreloadJS,
		},
	})
	win.Show()
	win.Focus()
	return nil
}

func (s *desktopXAuthService) ImportCookies(_ context.Context, authToken, ct0 string) (app.AuthState, error) {
	if !s.Available() {
		return app.AuthState{}, fmt.Errorf("当前系统未安装 WebView2 运行时")
	}
	s.mu.Lock()
	sess, err := s.ensureSessionLocked()
	s.mu.Unlock()
	if err != nil {
		return app.AuthState{}, err
	}

	exp := time.Now().Add(365 * 24 * time.Hour)
	for _, domain := range []string{".x.com", ".twitter.com"} {
		if err := sess.Cookies.Set(mygo.Cookie{
			Name:     "auth_token",
			Value:    authToken,
			Domain:   domain,
			Path:     "/",
			Expires:  exp,
			Secure:   true,
			HTTPOnly: true,
			SameSite: mygo.CookieSameSiteNone,
		}); err != nil {
			return app.AuthState{}, fmt.Errorf("写入 auth_token 失败: %w", err)
		}
		if err := sess.Cookies.Set(mygo.Cookie{
			Name:     "ct0",
			Value:    ct0,
			Domain:   domain,
			Path:     "/",
			Expires:  exp,
			Secure:   true,
			HTTPOnly: false,
			SameSite: mygo.CookieSameSiteLax,
		}); err != nil {
			return app.AuthState{}, fmt.Errorf("写入 ct0 失败: %w", err)
		}
	}

	return app.AuthState{LoggedIn: true}, nil
}

func (s *desktopXAuthService) Logout(_ context.Context) error {
	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	s.mu.Lock()
	sess := s.session
	if sess == nil && s.Available() {
		sess, _ = s.ensureSessionLocked()
	}
	s.destroyWorkerLocked()
	if s.loginWin != nil && !s.loginWin.IsDestroyed() {
		s.loginWin.Close()
	}
	s.mu.Unlock()

	if sess != nil {
		if err := sess.ClearData(mygo.SiteDataAll); err != nil {
			return err
		}
	}
	return nil
}

func (s *desktopXAuthService) ensureWorkerLocked() (*mygo.Window, error) {
	sess, err := s.ensureSessionLocked()
	if err != nil {
		return nil, err
	}
	if s.workerWin != nil && !s.workerWin.IsDestroyed() {
		return s.workerWin, nil
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:       "XFlow Session Worker",
		URL:         "about:blank",
		Width:       1280,
		Height:      900,
		Hidden:      true,
		SkipTaskbar: true,
		Page: mygo.PageOptions{
			Session:              sess,
			PreloadScript:        xPreloadJS,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	if p := win.Page(); p != nil {
		p.SetAudioMuted(true)
	}
	s.workerWin = win
	s.workerHandle = ""
	s.workerSeenIDs = make(map[string]bool)
	s.workerSeq = 0
	s.workerLastBottomCursor = ""
	return win, nil
}

func (s *desktopXAuthService) destroyWorkerLocked() {
	if s.workerWin != nil {
		w := s.workerWin
		s.workerWin = nil
		s.workerHandle = ""
		s.workerSeenIDs = make(map[string]bool)
		s.workerSeq = 0
		s.workerLastBottomCursor = ""
		if !w.IsDestroyed() {
			w.Destroy()
		}
	}
}

func (s *desktopXAuthService) FetchAccountMedia(ctx context.Context, rawHandle, cursor string, _ int) (*twitter.AccountMediaPage, error) {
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
	sess, err := s.ensureSessionLocked()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	ok, _ := hasXAuthCookies(sess)
	if !ok {
		s.mu.Unlock()
		return nil, app.ErrAuthExpired
	}
	win, err := s.ensureWorkerLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	page := win.Page()
	if page == nil {
		return nil, fmt.Errorf("内置工作页未就绪")
	}
	page.SetMemoryTarget(mygo.MemoryNormal)
	defer page.SetMemoryTarget(mygo.MemoryLow)

	lowerHandle := strings.ToLower(handle)
	isFirstPage := strings.TrimSpace(cursor) == "" || !strings.HasPrefix(cursor, "wv|") || s.workerHandle != lowerHandle

	if isFirstPage {
		s.workerHandle = lowerHandle
		s.workerSeenIDs = make(map[string]bool)
		s.workerLastBottomCursor = ""
		prevDocID, _ := mygo.EvalAs[string](page, `window.__xflow ? window.__xflow.reset() : ""`)
		s.workerSeq = 0
		targetURL := fmt.Sprintf("https://x.com/%s/media", url.PathEscape(handle))
		if strings.HasPrefix(lowerHandle, "id:") {
			targetURL = fmt.Sprintf("https://x.com/i/user/%s", url.PathEscape(strings.TrimPrefix(lowerHandle, "id:")))
		}
		if err := page.LoadURL(targetURL); err != nil {
			return nil, fmt.Errorf("加载 X 主页失败: %w", err)
		}
		return s.collectAccountPage(ctx, page, lowerHandle, 1, true, prevDocID)
	}

	// Parse page index from "wv|<handle>|<n>" and scroll the live authenticated /media page to trigger next batch.
	nextIdx := 2
	parts := strings.Split(cursor, "|")
	if len(parts) == 3 {
		if n, err := strconv.Atoi(parts[2]); err == nil && n >= 1 {
			nextIdx = n + 1
		}
	}
	_, _ = page.Eval(`window.__xflow && window.__xflow.scrollMore()`)
	return s.collectAccountPage(ctx, page, lowerHandle, nextIdx, false, "")
}

func diagnosePage(page *mygo.Page) pageDiagnosis {
	raw, err := mygo.EvalAs[string](page, `window.__xflow ? window.__xflow.diagnose() : ""`)
	if err != nil || strings.TrimSpace(raw) == "" {
		return pageDiagnosis{}
	}
	var d pageDiagnosis
	_ = json.Unmarshal([]byte(raw), &d)
	return d
}

func (s *desktopXAuthService) collectAccountPage(ctx context.Context, page *mygo.Page, lowerHandle string, pageIdx int, isFirst bool, prevDocID string) (*twitter.AccountMediaPage, error) {
	timeout := 15 * time.Second
	if isFirst {
		timeout = 26 * time.Second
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
		dp, err := drainPageEvents(page, &s.workerSeq)
		if err == nil && dp != nil {
			// Skip events from the previous document while a same-handle LoadURL navigation is still committing.
			if isFirst && prevDocID != "" && dp.DocID == prevDocID && time.Since(startedAt) < 3*time.Second {
				s.workerSeq = 0
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(120 * time.Millisecond):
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
			// Ignore any leftover events from a previous document or about:blank before navigation commits.
			if isFirst && !docURLMatchesTarget(dp.URL, lowerHandle) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(150 * time.Millisecond):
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
						return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请等待 1–2 分钟后点击「加载下一页」继续抓取")
					}
					if ev.Status >= 500 {
						return nil, fmt.Errorf("X 服务器暂时繁忙（HTTP %d），请稍后点击「加载下一页」重试", ev.Status)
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
						// On page 1, never let an empty UserTweets response terminate waiting for the
						// real media/videos tab GraphQL response.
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

		// Handle X sensitive-profile viewing gates ("Yes, view profile" / "是，查看个人资料" / etc.) across multiple attempts.
		if isFirst && len(tweets) == 0 && gateClicks < 6 && time.Since(lastGateCheck) > 1500*time.Millisecond {
			lastGateCheck = time.Now()
			if clicked, _ := mygo.EvalAs[bool](page, `window.__xflow ? window.__xflow.clickInterstitial() : false`); clicked {
				gateClicks++
				lastScrollTime = time.Now()
			} else if !triedMediaTab && ((gateClicks > 0 && time.Since(lastScrollTime) > 2200*time.Millisecond) || (!gotMediaResp && time.Since(startedAt) > 5500*time.Millisecond)) {
				triedMediaTab = true
				_, _ = page.Eval(fmt.Sprintf(`window.__xflow && window.__xflow.ensureMediaTab(%q)`, lowerHandle))
			}
		}

		// Periodically check for terminal X empty states (protected / suspended / not-found) so we fail fast
		// instead of waiting 26s. Never early-exit on profile.MediaCount == 0 because slim 2026 User payloads
		// may omit legacy.media_count even on accounts with thousands of videos.
		if isFirst && !gotMediaResp && len(tweets) == 0 && time.Since(startedAt) > 4500*time.Millisecond && time.Since(lastDiagCheck) > 3000*time.Millisecond {
			lastDiagCheck = time.Now()
			diag := diagnosePage(page)
			if terminalErr := detectTerminalPageError(lowerHandle, profile, diag); terminalErr != nil {
				return nil, terminalErr
			}
		}

		// On page 1, if X returned a small first batch and has more, perform 1 automatic quick scroll for richer first screen.
		if isFirst && gotMediaResp && len(tweets) > 0 && len(tweets) < 18 && hasBottom && !scrolledExtra && time.Since(gotMediaAt) > 350*time.Millisecond {
			scrolledExtra = true
			lastScrollTime = time.Now()
			_, _ = page.Eval(`window.__xflow && window.__xflow.scrollMore()`)
			gotMediaAt = time.Time{}
			gotMediaResp = false
			hasNewerBottom = false
			continue
		}

		// If X returned an empty/duplicate-only batch AND a newer bottom cursor, automatically advance up to 2 times.
		if gotMediaResp && len(tweets) == 0 && hasNewerBottom && emptyPagesSkipped < 2 {
			emptyPagesSkipped++
			lastScrollTime = time.Now()
			_, _ = page.Eval(`window.__xflow && window.__xflow.scrollMore()`)
			gotMediaAt = time.Time{}
			gotMediaResp = false
			hasNewerBottom = false
			continue
		}

		// On subsequent pages, issue a follow-up scroll/retry nudge if no response arrived after 2.4s.
		if !isFirst && !gotMediaResp && time.Since(lastScrollTime) > 2400*time.Millisecond {
			lastScrollTime = time.Now()
			_, _ = page.Eval(`window.__xflow && window.__xflow.scrollMore()`)
		}

		// Return once we have media results (with brief grace for profile on page 1, and longer grace
		// if only an empty timeline response has arrived so a delayed Videos/Media batch isn't cut off).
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
		case <-time.After(220 * time.Millisecond):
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
			diag := diagnosePage(page)
			return nil, formatFirstPageFailure(lowerHandle, profile, diag)
		}
		hint, _ := mygo.EvalAs[string](page, `window.__xflow ? window.__xflow.pageHint() : "idle"`)
		switch hint {
		case "error":
			return nil, fmt.Errorf("X 页面暂时加载失败（可能触发频控），请稍等片刻后点击「加载下一页」重试")
		case "loading":
			return nil, fmt.Errorf("等待 X 返回下一页超时，请点击「加载下一页」重试")
		default:
			// X's frontend is idle with no error and issued no further GraphQL requests: end of timeline.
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

func (s *desktopXAuthService) ResolveTweet(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error) {
	if !s.Available() || !ref.HasTarget() {
		return nil, fmt.Errorf("内置登录会话不可用")
	}

	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	s.mu.Lock()
	sess, err := s.ensureSessionLocked()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	ok, _ := hasXAuthCookies(sess)
	if !ok {
		s.mu.Unlock()
		return nil, app.ErrAuthExpired
	}
	s.mu.Unlock()

	if ref.BroadcastID != "" {
		return s.resolveBroadcastLocked(ctx, sess, ref.BroadcastID)
	}
	return s.resolveTweetLocked(ctx, sess, ref, 0)
}

func (s *desktopXAuthService) resolveBroadcastLocked(ctx context.Context, sess *mygo.Session, broadcastID string) (*twitter.Tweet, error) {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:       "XFlow Broadcast Resolver",
		URL:         "about:blank",
		Width:       1024,
		Height:      768,
		Hidden:      true,
		SkipTaskbar: true,
		Page: mygo.PageOptions{
			Session:              sess,
			PreloadScript:        xPreloadJS,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	defer func() {
		if !win.IsDestroyed() {
			win.Destroy()
		}
	}()

	page := win.Page()
	if page == nil {
		return nil, fmt.Errorf("内置解析页未就绪")
	}
	page.SetAudioMuted(true)
	page.SetMemoryTarget(mygo.MemoryNormal)

	targetURL := "https://x.com/i/broadcasts/" + url.PathEscape(broadcastID)
	if err := page.LoadURL(targetURL); err != nil {
		return nil, err
	}

	seq := 0
	startedAt := time.Now()
	deadline := startedAt.Add(22 * time.Second)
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
		dp, err := drainPageEvents(page, &seq)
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

		// If BroadcastQuery gave us a media_key but X's player hasn't called live_video_stream/status yet,
		// proactively invoke it inside the authenticated page origin.
		if bInfo != nil && bInfo.MediaKey != "" && playbackURL == "" && !fetchedStream && time.Since(bInfoAt) > 900*time.Millisecond {
			fetchedStream = true
			_, _ = page.Eval(fmt.Sprintf(`window.__xflow && window.__xflow.fetchLiveStream(%q)`, bInfo.MediaKey))
		}

		if playbackURL != "" && (bInfo != nil || time.Since(playbackAt) > 1200*time.Millisecond) {
			client := s.proxyRouter.NewHTTPClient(12 * time.Second)
			return buildResolvedBroadcastTweet(ctx, client, broadcastID, bInfo, playbackURL), nil
		}

		if gateClicks < 3 && time.Since(lastGateCheck) > 2000*time.Millisecond {
			lastGateCheck = time.Now()
			if clicked, _ := mygo.EvalAs[bool](page, `window.__xflow ? window.__xflow.clickInterstitial() : false`); clicked {
				gateClicks++
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(220 * time.Millisecond):
		}
	}

	if playbackURL != "" {
		client := s.proxyRouter.NewHTTPClient(12 * time.Second)
		return buildResolvedBroadcastTweet(ctx, client, broadcastID, bInfo, playbackURL), nil
	}
	if bInfo != nil && bInfo.State == "ENDED" && !bInfo.AvailableForReplay {
		return nil, fmt.Errorf("该 X 直播（%s）已结束且主播未开放回放", broadcastID)
	}
	diag := diagnosePage(page)
	if label := strings.TrimSpace(diag.EmptyHeader); label != "" {
		return nil, fmt.Errorf("登录态解析直播 %s 失败（%s）", broadcastID, truncateDiag(label, 60))
	}
	if lastStreamStat != "" {
		return nil, fmt.Errorf("登录态未能获取直播 %s 的播放地址（状态：%s）", broadcastID, lastStreamStat)
	}
	return nil, fmt.Errorf("登录态解析直播 %s 超时，请确认链接有效或检查网络代理", broadcastID)
}

func (s *desktopXAuthService) resolveTweetLocked(ctx context.Context, sess *mygo.Session, ref twitter.TweetRef, depth int) (*twitter.Tweet, error) {
	// Use an isolated short-lived hidden window sharing the same authenticated Session so
	// resolving a single protected tweet link never resets the user's scrolled Account Explorer worker.
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:       "XFlow Tweet Resolver",
		URL:         "about:blank",
		Width:       1024,
		Height:      768,
		Hidden:      true,
		SkipTaskbar: true,
		Page: mygo.PageOptions{
			Session:              sess,
			PreloadScript:        xPreloadJS,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	destroyWin := func() {
		if !win.IsDestroyed() {
			win.Destroy()
		}
	}
	defer destroyWin()

	page := win.Page()
	if page == nil {
		return nil, fmt.Errorf("内置解析页未就绪")
	}
	page.SetAudioMuted(true)
	page.SetMemoryTarget(mygo.MemoryNormal)

	user := ref.ScreenName
	if user == "" {
		user = "i"
	}
	targetURL := fmt.Sprintf("https://x.com/%s/status/%s", url.PathEscape(user), url.PathEscape(ref.TweetID))
	if err := page.LoadURL(targetURL); err != nil {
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
	deadline := startedAt.Add(20 * time.Second)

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
				_, _ = page.Eval(fmt.Sprintf(`window.__xflow && window.__xflow.fetchLiveStream(%q)`, br.MediaKey))
			}
		}
	}

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainPageEvents(page, &seq)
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

				// Fallback when a retweet was unwrapped to its underlying tweet ID (only when focal tweet hasn't been matched).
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

		// Once we have the focal tweet without inline media, wait up to 3.5s for a delayed
		// /1.1/videos/tweet/config/ or /1.1/live_video_stream/status/ response before concluding.
		if matchedEmpty != nil && time.Since(matchedEmptyAt) > 3500*time.Millisecond {
			break
		}

		if gateClicks < 3 && time.Since(lastGateCheck) > 2000*time.Millisecond {
			lastGateCheck = time.Now()
			if clicked, _ := mygo.EvalAs[bool](page, `window.__xflow ? window.__xflow.clickInterstitial() : false`); clicked {
				gateClicks++
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(220 * time.Millisecond):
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
			// Follow embedded broadcast card IDs or referenced tweet/broadcast links.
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
				// Release this hidden WebView window before recursing so only one resolver window exists at a time.
				destroyWin()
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
						sub, subErr = s.resolveBroadcastLocked(ctx, sess, subRef.BroadcastID)
					} else {
						sub, subErr = s.resolveTweetLocked(ctx, sess, subRef, depth+1)
					}
					if subErr == nil && sub != nil && attachReferencedMedia(matchedEmpty, sub, subRef) {
						return matchedEmpty, nil
					}
				}
			}
		}
		return matchedEmpty, nil
	}

	diag := diagnosePage(page)
	if label := strings.TrimSpace(diag.EmptyHeader); label != "" {
		return nil, fmt.Errorf("登录态解析推文 %s 失败（%s）", ref.TweetID, truncateDiag(label, 60))
	}
	return nil, fmt.Errorf("登录态解析推文 %s 超时", ref.TweetID)
}

func drainPageEvents(page *mygo.Page, seq *int) (*drainPayload, error) {
	raw, err := mygo.EvalAs[string](page, fmt.Sprintf(`window.__xflow ? window.__xflow.drain(%d) : ""`, *seq))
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

func (s *desktopXAuthService) Close() {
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
	s.destroyWorkerLocked()
	if s.proxyClose != nil {
		s.proxyClose()
		s.proxyClose = nil
	}
}
