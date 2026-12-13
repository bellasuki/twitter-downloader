//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"fmt"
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

// xPreloadJS runs before any X script executes (ICoreWebView2::AddScriptToExecuteOnDocumentCreated
// on Windows). It passively captures X's own genuine GraphQL responses (with X's own live queryIds,
// features, and x-client-transaction-id) without ever modifying requests or breaking X's web client.
const xPreloadJS = `(function() {
  if (window.__xflow) return;
  const state = {
    seq: 0,
    events: [],
    me: "",
  };

  function classify(url) {
    if (!url || typeof url !== 'string') return '';
    if (url.includes('/i/api/graphql/')) {
      if (url.includes('/UserMedia')) return 'media';
      if (url.includes('/UserByScreenName') || url.includes('/UserByRestId')) return 'profile';
      if (url.includes('/UserTweets')) return 'tweets';
      if (url.includes('/TweetDetail') || url.includes('/TweetResultByRestId')) return 'tweet';
      if (url.includes('/Viewer')) return 'viewer';
    }
    if (url.includes('/i/api/1.1/account/settings.json') || url.includes('/account/verify_credentials.json')) {
      return 'viewer';
    }
    return '';
  }

  function record(kind, url, status, body) {
    if (!kind || !body || typeof body !== 'string' || body.length < 2) return;
    if (kind === 'viewer') {
      try {
        const j = JSON.parse(body);
        if (j && typeof j.screen_name === 'string' && j.screen_name) {
          state.me = j.screen_name;
        }
      } catch (_) {}
    }
    state.seq += 1;
    state.events.push({ seq: state.seq, kind, url, status, body });
    if (state.events.length > 80) {
      state.events.splice(0, state.events.length - 80);
    }
  }

  const origFetch = window.fetch;
  if (typeof origFetch === 'function') {
    window.fetch = function(input, init) {
      const url = typeof input === 'string' ? input : (input && input.url) || '';
      const kind = classify(url);
      const p = origFetch.apply(this, arguments);
      if (kind) {
        p.then(function(resp) {
          try {
            resp.clone().text().then(function(txt) {
              record(kind, url, resp.status || 200, txt);
            }).catch(function() {});
          } catch (_) {}
        }).catch(function() {});
      }
      return p;
    };
  }

  const origOpen = XMLHttpRequest.prototype.open;
  const origSend = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function(method, url) {
    this.__xflowURL = typeof url === 'string' ? url : '';
    return origOpen.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function() {
    const kind = classify(this.__xflowURL);
    if (kind) {
      this.addEventListener('load', function() {
        try {
          if (typeof this.responseText === 'string') {
            record(kind, this.__xflowURL, this.status || 200, this.responseText);
          }
        } catch (_) {}
      });
    }
    return origSend.apply(this, arguments);
  };

  function detectMe() {
    if (state.me) return state.me;
    try {
      const link = document.querySelector('a[data-testid="AppTabBar_Profile_Link"]');
      if (link) {
        const href = (link.getAttribute('href') || '').trim();
        const seg = href.replace(/^\/+/, '').split('/')[0];
        if (seg && /^[A-Za-z0-9_]{1,30}$/.test(seg) && seg !== 'home' && seg !== 'explore' && seg !== 'i') {
          state.me = seg;
          return seg;
        }
      }
    } catch (_) {}
    try {
      const st = window.__INITIAL_STATE__;
      const uid = st && st.session && st.session.user_id;
      const users = st && st.entities && st.entities.users && st.entities.users.entities;
      if (uid && users && users[uid] && users[uid].screen_name) {
        state.me = users[uid].screen_name;
        return state.me;
      }
    } catch (_) {}
    return '';
  }

  function clickInterstitial() {
    try {
      // Automatically confirm X's sensitive-profile viewing prompt for authenticated users.
      const btn = document.querySelector('[data-testid="empty_state_button_text"]');
      if (btn) {
        btn.click();
        return true;
      }
      const candidates = document.querySelectorAll('[data-testid="primaryColumn"] button, [data-testid="primaryColumn"] [role="button"]');
      for (const el of candidates) {
        const txt = (el.innerText || '').trim();
        if (/^(Yes,\s*view profile|View profile|是，查看个人资料|查看个人资料|显示|Show)$/i.test(txt)) {
          el.click();
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function clickRetry() {
    try {
      const candidates = document.querySelectorAll('[data-testid="primaryColumn"] button, [data-testid="primaryColumn"] [role="button"]');
      for (const el of candidates) {
        const txt = (el.innerText || '').trim();
        if (/^(Retry|Try again|重试|再试一次)$/i.test(txt)) {
          el.click();
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function pageHint() {
    try {
      const col = document.querySelector('[data-testid="primaryColumn"]');
      if (!col) return 'idle';
      const buttons = col.querySelectorAll('button, [role="button"]');
      for (const el of buttons) {
        const txt = (el.innerText || '').trim();
        if (/^(Retry|Try again|重试|再试一次)$/i.test(txt)) {
          return 'error';
        }
      }
      if (col.querySelector('[role="progressbar"]')) {
        return 'loading';
      }
    } catch (_) {}
    return 'idle';
  }

  function pauseMedia() {
    try {
      document.querySelectorAll('video').forEach(function(v) {
        v.muted = true;
        if (!v.paused) v.pause();
      });
    } catch (_) {}
  }

  window.__xflow = {
    reset: function() {
      state.events = [];
      return state.seq;
    },
    drain: function(sinceSeq) {
      pauseMedia();
      const out = state.events.filter(function(e) { return e.seq > sinceSeq; });
      const last = out.length > 0 ? out[out.length - 1].seq : sinceSeq;
      if (out.length > 0) {
        state.events = state.events.filter(function(e) { return e.seq > last; });
      }
      return JSON.stringify({
        seq: last,
        url: location.href,
        me: detectMe(),
        events: out,
      });
    },
    clickInterstitial: clickInterstitial,
    clickRetry: clickRetry,
    pageHint: pageHint,
    scrollMore: function() {
      clickInterstitial();
      clickRetry();
      pauseMedia();
      const target = Math.max(document.body.scrollHeight, document.documentElement.scrollHeight);
      const nearBottom = (window.scrollY + window.innerHeight) >= (target - 240);
      if (nearBottom && target > 500) {
        // Briefly nudge upward then return to the bottom so X's IntersectionObserver always re-fires.
        window.scrollTo(0, Math.max(0, target - 600));
        requestAnimationFrame(function() {
          const nextTarget = Math.max(document.body.scrollHeight, document.documentElement.scrollHeight);
          window.scrollTo(0, nextTarget);
          window.scrollBy(0, 1800);
        });
      } else {
        window.scrollTo(0, target);
        window.scrollBy(0, 1800);
      }
      return target;
    },
    detectMe: detectMe,
  };
})();`

type capturedEvent struct {
	Seq    int    `json:"seq"`
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type drainPayload struct {
	Seq    int             `json:"seq"`
	URL    string          `json:"url"`
	Me     string          `json:"me"`
	Events []capturedEvent `json:"events"`
}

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
	if !s.Available() {
		return fmt.Errorf("当前系统未安装 WebView2 运行时")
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
		Title:           "X 内置会话检查（可直接查看设置或重新验证）",
		URL:             "https://x.com/home",
		Width:           960,
		Height:          720,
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
		_, _ = page.Eval(`window.__xflow && window.__xflow.reset()`)
		s.workerSeq = 0
		targetURL := fmt.Sprintf("https://x.com/%s/media", url.PathEscape(handle))
		if err := page.LoadURL(targetURL); err != nil {
			return nil, fmt.Errorf("加载 X 主页失败: %w", err)
		}
		return s.collectAccountPage(ctx, page, lowerHandle, 1, true)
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
	return s.collectAccountPage(ctx, page, lowerHandle, nextIdx, false)
}

func (s *desktopXAuthService) collectAccountPage(ctx context.Context, page *mygo.Page, lowerHandle string, pageIdx int, isFirst bool) (*twitter.AccountMediaPage, error) {
	timeout := 15 * time.Second
	if isFirst {
		timeout = 18 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var (
		profile           *twitter.AccountProfile
		tweets            []*twitter.Tweet
		gotMediaResp      bool
		gotMediaAt        time.Time
		hasBottom         bool
		hasNewerBottom    bool
		clickedGate       bool
		scrolledExtra     bool
		emptyPagesSkipped int
		lastScrollTime    = time.Now()
	)

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainPageEvents(page, &s.workerSeq)
		if err == nil && dp != nil {
			if isXLoginFlowURL(dp.URL) {
				return nil, app.ErrAuthExpired
			}
			// Ignore any leftover events from a previous document before navigation commits.
			if isFirst && !strings.Contains(strings.ToLower(dp.URL), "/"+lowerHandle) {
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
					if p, perr := twitter.ParseGraphQLProfile([]byte(ev.Body)); perr == nil && p != nil {
						profile = p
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
						gotMediaResp = true
						if gotMediaAt.IsZero() {
							gotMediaAt = time.Now()
						}
						if bottom != "" {
							hasBottom = true
							if bottom != s.workerLastBottomCursor {
								hasNewerBottom = true
								s.workerLastBottomCursor = bottom
							}
						}
						if profile == nil && p != nil {
							profile = p
						}
						for _, tw := range tws {
							if tw.ID == "" || s.workerSeenIDs[tw.ID] {
								continue
							}
							s.workerSeenIDs[tw.ID] = true
							tweets = append(tweets, tw)
						}
					}
				}
			}
		}

		// Handle X sensitive-profile viewing gate ("Yes, view profile") automatically.
		if isFirst && !gotMediaResp && !clickedGate && time.Since(lastScrollTime) > 1500*time.Millisecond {
			if clicked, _ := mygo.EvalAs[bool](page, `window.__xflow ? window.__xflow.clickInterstitial() : false`); clicked {
				clickedGate = true
			}
		}

		// On page 1, if X returned a small first batch and has more, perform 1 automatic quick scroll for richer first screen.
		if isFirst && gotMediaResp && len(tweets) < 18 && hasBottom && !scrolledExtra && time.Since(gotMediaAt) > 350*time.Millisecond {
			scrolledExtra = true
			lastScrollTime = time.Now()
			_, _ = page.Eval(`window.__xflow && window.__xflow.scrollMore()`)
			gotMediaAt = time.Time{}
			gotMediaResp = false
			hasNewerBottom = false
			continue
		}

		// On subsequent pages, if X returned a page of only duplicates/quote-only items AND a newer cursor,
		// automatically advance up to 2 times instead of terminating early.
		if !isFirst && gotMediaResp && len(tweets) == 0 && hasNewerBottom && emptyPagesSkipped < 2 {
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

		// Return once we have media results (and brief grace for profile on page 1).
		if gotMediaResp {
			if !isFirst || profile != nil || time.Since(gotMediaAt) > 900*time.Millisecond {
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
			return nil, fmt.Errorf("等待 X 页面返回媒体数据超时（请确认网络代理正常或点击顶部账号查看 X 页面状态）")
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

func isGraphQLRateLimited(body string) bool {
	if body == "" {
		return false
	}
	low := strings.ToLower(body)
	return strings.Contains(low, "rate limit exceeded") || strings.Contains(low, `"code":88`) || strings.Contains(low, `"code": 88`)
}

func (s *desktopXAuthService) ResolveTweet(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error) {
	if !s.Available() || ref.TweetID == "" {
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

	user := ref.ScreenName
	if user == "" {
		user = "i"
	}
	targetURL := fmt.Sprintf("https://x.com/%s/status/%s", url.PathEscape(user), url.PathEscape(ref.TweetID))
	if err := page.LoadURL(targetURL); err != nil {
		return nil, err
	}

	seq := 0
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dp, err := drainPageEvents(page, &seq)
		if err == nil && dp != nil {
			if isXLoginFlowURL(dp.URL) {
				return nil, app.ErrAuthExpired
			}
			for _, ev := range dp.Events {
				if ev.Kind != "tweet" {
					continue
				}
				if ev.Status == 429 || isGraphQLRateLimited(ev.Body) {
					return nil, fmt.Errorf("触发 X 接口频控（HTTP 429），请稍后重试")
				}
				tws, _, _, terr := twitter.ParseGraphQLTimeline([]byte(ev.Body), true)
				if terr != nil {
					continue
				}
				for _, tw := range tws {
					if tw.ID == ref.TweetID {
						return tw, nil
					}
				}
				for _, tw := range tws {
					if len(tw.AllMedia(true)) > 0 {
						return tw, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(220 * time.Millisecond):
		}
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

func isXLoginFlowURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	if u == "" || u == "about:blank" {
		return true
	}
	return strings.Contains(u, "/i/flow/login") ||
		strings.Contains(u, "/i/flow/signup") ||
		strings.Contains(u, "/login") ||
		strings.Contains(u, "/account/access") ||
		strings.Contains(u, "accounts.google.com") ||
		strings.Contains(u, "appleid.apple.com")
}
