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

// xPreloadJS runs before any X script executes (ICoreWebView2::AddScriptToExecuteOnDocumentCreated
// on Windows). It passively captures X's own genuine GraphQL responses (with X's own live queryIds,
// features, and x-client-transaction-id) without ever modifying requests or breaking X's web client.
const xPreloadJS = `(function() {
  if (window.__xflow) return;
  const state = {
    docID: Math.random().toString(36).slice(2) + '_' + Date.now(),
    seq: 0,
    events: [],
    seenOps: [],
    me: "",
  };

  function extractOp(url) {
    try {
      const m = url.match(/\/graphql\/[^/]+\/([^/?#]+)/i);
      return m && m[1] ? m[1] : '';
    } catch (_) {
      return '';
    }
  }

  function rememberOp(op) {
    if (!op) return;
    if (!state.seenOps.includes(op)) {
      state.seenOps.push(op);
      if (state.seenOps.length > 20) state.seenOps.shift();
    }
  }

  const ignoredOpsRe = /^(HomeTimeline|HomeLatestTimeline|Explore|Trends|Sidebar|WhoToFollow|ConnectTab|Recommended|Notifications|Inbox|DM|AudioSpace|List|Community|Bookmark|Settings|Subscriptions|Grok|Create|Delete|Favorite|Retweet|Unretweet|Follow|Unfollow|Block|Mute|Report|AboutAccount|UserBusinessProfile|Followers|Following|BlueVerifiedFollowers|VerifiedFollowers|Subscribers|Likes|Favoriters|Retweeters|SearchTypeahead|DataSaver|PinnedTimelines|FetchDraft|FetchScheduled|Onboarding|Auth|Consent|Privacy|Safety|Device|Push|Badge|Unread|Job|Commerce|Shopping|LiveEvent|Broadcast|Topic|Place|Geo|Curated|Moment|Poll|Card|AltText|Translate|Birdwatch|CommunityNote|Premium|SuperFollow|TipJar|Affiliate)/i;

  function classify(url) {
    if (!url || typeof url !== 'string') return '';
    if (url.includes('/graphql/')) {
      const op = extractOp(url);
      rememberOp(op);
      if (/^(UserByScreenName|UserByRestId|ProfileSpotlights)/i.test(op)) return 'profile';
      if (/^(TweetDetail|TweetResultByRestId|TweetResultsByRestIds|TweetResultById)/i.test(op)) return 'tweet';
      if (/^Viewer$/i.test(op)) return 'viewer';
      if (/^(UserMedia|UserVideo|UserPhoto|ProfileMedia|ProfileVideo|MediaTimeline|VideoTimeline|UserProfileMedia|UserProfileVideo)/i.test(op)) return 'media';
      if (/^(UserTweets|UserHighlights|ProfileTweets)/i.test(op)) return 'tweets';
      if (op && !ignoredOpsRe.test(op)) return 'maybe_media';
      return '';
    }
    if (url.includes('/videos/tweet/config/')) {
      return 'video_config';
    }
    if (url.includes('/i/api/1.1/account/settings.json') || url.includes('/account/verify_credentials.json')) {
      return 'viewer';
    }
    return '';
  }

  function looksLikeMediaTimelineBody(body) {
    if (!body || typeof body !== 'string' || body.length < 40) return false;
    const hasTimeline = body.includes('"TimelineAddEntries"') ||
      body.includes('"TimelineAddToModule"') ||
      body.includes('"tweet_results"') ||
      body.includes('"tweetResult"');
    if (!hasTimeline) return false;
    return body.includes('"extended_entities"') ||
      body.includes('"media_url_https"') ||
      body.includes('"video_info"') ||
      body.includes('"unified_card"') ||
      body.includes('"player_stream_url"') ||
      body.includes('"amplify_url_vmap"') ||
      body.includes('"profile-grid-') ||
      body.includes('"TimelineTimelineItem"');
  }

  function record(kind, url, status, body) {
    if (!kind) return;
    const text = typeof body === 'string' ? body : '';
    if (kind === 'maybe_media') {
      if (status === 401 || status === 429) {
        kind = 'media';
      } else if (looksLikeMediaTimelineBody(text)) {
        kind = 'media';
      } else {
        return;
      }
    }
    if (status < 400 && text.length < 2) return;
    if (kind === 'viewer' && text.length >= 2) {
      try {
        const j = JSON.parse(text);
        if (j && typeof j.screen_name === 'string' && j.screen_name) {
          state.me = j.screen_name;
        }
      } catch (_) {}
    }
    state.seq += 1;
    state.events.push({ seq: state.seq, kind, url, status, body: text });
    if (state.events.length > 80) {
      state.events.splice(0, state.events.length - 80);
    }
  }

  const origFetch = window.fetch;
  if (typeof origFetch === 'function') {
    window.fetch = function(input, init) {
      const reqURL = typeof input === 'string' ? input : (input && (input.url || input.href)) || '';
      const reqKind = classify(reqURL);
      const p = origFetch.apply(this, arguments);
      p.then(function(resp) {
        try {
          const finalURL = (resp && resp.url) || reqURL;
          const kind = reqKind || classify(finalURL);
          if (!kind) return;
          resp.clone().text().then(function(txt) {
            record(kind, finalURL, resp.status || 200, txt);
          }).catch(function() {
            if (resp && resp.status >= 400) {
              record(kind, finalURL, resp.status, '');
            }
          });
        } catch (_) {}
      }).catch(function() {});
      return p;
    };
  }

  const origOpen = XMLHttpRequest.prototype.open;
  const origSend = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function(method, url) {
    this.__xflowURL = typeof url === 'string' ? url : (url && url.href) || '';
    return origOpen.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function() {
    const reqKind = classify(this.__xflowURL);
    this.addEventListener('load', function() {
      try {
        const finalURL = this.responseURL || this.__xflowURL || '';
        const kind = reqKind || classify(finalURL);
        if (!kind) return;
        let txt = '';
        if (this.responseType === '' || this.responseType === 'text') {
          txt = typeof this.responseText === 'string' ? this.responseText : '';
        } else if (this.responseType === 'json' && this.response != null) {
          txt = JSON.stringify(this.response);
        }
        record(kind, finalURL, this.status || 200, txt);
      } catch (_) {}
    });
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

  function isUnsafeButtonText(txt) {
    return /(log\s*in|sign\s*up|follow|subscribe|settings|learn\s*more|block|mute|report|登录|注册|关注|订阅|设置|了解更多|屏蔽|举报|設定|フォロー|ログイン)/i.test(txt);
  }

  function clickInterstitial() {
    try {
      // Automatically confirm X's sensitive-profile viewing prompt for authenticated users.
      const btnText = document.querySelector('[data-testid="empty_state_button_text"]');
      if (btnText) {
        const txt = (btnText.innerText || '').trim();
        if (txt && !isUnsafeButtonText(txt)) {
          const target = btnText.closest('button, [role="button"]') || btnText;
          target.click();
          return true;
        }
      }
      const candidates = document.querySelectorAll('[data-testid="emptyState"] button, [data-testid="emptyState"] [role="button"], [data-testid="primaryColumn"] button, [data-testid="primaryColumn"] [role="button"]');
      for (const el of candidates) {
        const txt = (el.innerText || '').trim();
        if (!txt || isUnsafeButtonText(txt)) continue;
        if (
          /^(Yes[,\s，]*view\s*profile|View\s*profile|Show|View|Continue|Retry|Try\s*again|是的?[，,\s]*查看(个人资料|简介|主页)|查看(个人资料|简介|内容)|是的?[，,\s]*檢視個人檔案|檢視個人檔案|显示|顯示|继续|繼續|重试|再试一次|はい[、,\s]*プロフィールを表示.*|プロフィールを表示|表示|続行)$/i.test(txt) ||
          /(view\s*profile|查看个人资料|查看简介|檢視個人檔案|プロフィールを表示)/i.test(txt)
        ) {
          el.click();
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function ensureMediaTab(lowerHandle) {
    try {
      const links = document.querySelectorAll('a[role="tab"], [data-testid="primaryColumn"] a');
      for (const a of links) {
        const href = (a.getAttribute('href') || '').toLowerCase();
        if (href === '/' + lowerHandle + '/media' || href.endsWith('/' + lowerHandle + '/media')) {
          if (a.getAttribute('aria-selected') !== 'true') {
            a.click();
            return true;
          }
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

  function diagnose() {
    let emptyHeader = '';
    let emptyBody = '';
    let emptyBtn = '';
    let hasSpinner = false;
    try {
      const h = document.querySelector('[data-testid="empty_state_header_text"]');
      if (h) emptyHeader = (h.innerText || '').trim();
      const b = document.querySelector('[data-testid="empty_state_body_text"]');
      if (b) emptyBody = (b.innerText || '').trim();
      const btn = document.querySelector('[data-testid="empty_state_button_text"]');
      if (btn) emptyBtn = (btn.innerText || '').trim();
      const col = document.querySelector('[data-testid="primaryColumn"]');
      if (col) {
        hasSpinner = !!col.querySelector('[role="progressbar"]');
        if (!emptyHeader) {
          const es = col.querySelector('[data-testid="emptyState"]');
          if (es) emptyHeader = (es.innerText || '').trim().slice(0, 140);
        }
      }
    } catch (_) {}
    return JSON.stringify({
      url: location.href,
      emptyHeader: emptyHeader,
      emptyBody: emptyBody,
      emptyBtn: emptyBtn,
      hasSpinner: hasSpinner,
      seenOps: state.seenOps.slice(0, 12),
    });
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
      state.seenOps = [];
      return state.docID;
    },
    drain: function(sinceSeq) {
      pauseMedia();
      let cursor = typeof sinceSeq === 'number' && sinceSeq >= 0 ? sinceSeq : 0;
      if (cursor > state.seq) cursor = 0;
      const out = state.events.filter(function(e) { return e.seq > cursor; });
      const last = out.length > 0 ? out[out.length - 1].seq : cursor;
      if (out.length > 0) {
        state.events = state.events.filter(function(e) { return e.seq > last; });
      }
      return JSON.stringify({
        docID: state.docID,
        seq: last,
        url: location.href,
        me: detectMe(),
        events: out,
      });
    },
    clickInterstitial: clickInterstitial,
    ensureMediaTab: ensureMediaTab,
    clickRetry: clickRetry,
    pageHint: pageHint,
    diagnose: diagnose,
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
	DocID  string          `json:"docID"`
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

type pageDiagnosis struct {
	URL         string   `json:"url"`
	EmptyHeader string   `json:"emptyHeader"`
	EmptyBody   string   `json:"emptyBody"`
	EmptyBtn    string   `json:"emptyBtn"`
	HasSpinner  bool     `json:"hasSpinner"`
	SeenOps     []string `json:"seenOps"`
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

func docURLMatchesTarget(docURL, lowerHandle string) bool {
	u := strings.ToLower(strings.TrimSpace(docURL))
	if u == "" || u == "about:blank" {
		return false
	}
	if strings.HasPrefix(lowerHandle, "id:") {
		return strings.Contains(u, "x.com/") || strings.Contains(u, "twitter.com/")
	}
	return strings.Contains(u, "/"+lowerHandle)
}

func profileMatchesTarget(p *twitter.AccountProfile, lowerHandle string) bool {
	if p == nil {
		return false
	}
	if strings.HasPrefix(lowerHandle, "id:") {
		wantID := strings.TrimPrefix(lowerHandle, "id:")
		return p.ID == "" || p.ID == wantID
	}
	return p.ScreenName == "" || strings.EqualFold(p.ScreenName, lowerHandle)
}

func urlTargetsHandle(rawURL, lowerHandle string) bool {
	decoded, err := url.QueryUnescape(rawURL)
	if err != nil {
		decoded = rawURL
	}
	low := strings.ToLower(decoded)
	if strings.HasPrefix(lowerHandle, "id:") {
		return strings.Contains(low, strings.TrimPrefix(lowerHandle, "id:"))
	}
	return strings.Contains(low, lowerHandle)
}

func formatUnavailableProfileError(handle, reason string) error {
	low := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case strings.Contains(low, "suspend"):
		return fmt.Errorf("账号 @%s 已被 X 封禁/冻结", handle)
	case strings.Contains(low, "notfound"), strings.Contains(low, "offboard"):
		return fmt.Errorf("未找到账号 @%s（可能不存在、已改名或已注销）", handle)
	default:
		return fmt.Errorf("账号 @%s 当前不可访问（%s）", handle, reason)
	}
}

func detectTerminalPageError(handle string, prof *twitter.AccountProfile, diag pageDiagnosis) error {
	combined := strings.ToLower(diag.EmptyHeader + " " + diag.EmptyBody)
	if prof != nil && prof.Protected && (strings.Contains(combined, "protected") || strings.Contains(combined, "受保护") || strings.Contains(combined, "保護")) {
		return fmt.Errorf("@%s 为私密受保护账号，需先在 X 关注并获批准后才能抓取", handle)
	}
	if strings.Contains(combined, "account suspended") || strings.Contains(combined, "账号已被冻结") || strings.Contains(combined, "帳戶已被停用") {
		return fmt.Errorf("账号 @%s 已被 X 封禁/冻结", handle)
	}
	if strings.Contains(combined, "doesn’t exist") || strings.Contains(combined, "doesn't exist") || strings.Contains(combined, "此账号不存在") || strings.Contains(combined, "此帳戶不存在") {
		return fmt.Errorf("账号 @%s 不存在或已改名", handle)
	}
	return nil
}

func formatFirstPageFailure(handle string, prof *twitter.AccountProfile, diag pageDiagnosis) error {
	if err := detectTerminalPageError(handle, prof, diag); err != nil {
		return err
	}
	combined := strings.ToLower(diag.EmptyHeader + " " + diag.EmptyBody + " " + diag.EmptyBtn)
	label := strings.TrimSpace(diag.EmptyHeader)
	if label == "" {
		label = strings.TrimSpace(diag.EmptyBody)
	}
	if strings.Contains(combined, "protected") || strings.Contains(combined, "受保护") || strings.Contains(combined, "保護") {
		return fmt.Errorf("@%s 为私密受保护账号，需先在 X 关注并获批准后才能抓取", handle)
	}
	if strings.Contains(combined, "age") || strings.Contains(combined, "年龄") || strings.Contains(combined, "年齡") ||
		strings.Contains(combined, "sensitive") || strings.Contains(combined, "敏感") ||
		strings.Contains(combined, "caution") || strings.Contains(combined, "注意") ||
		strings.Contains(combined, "birth") || strings.Contains(combined, "出生") ||
		strings.Contains(combined, "setting") || strings.Contains(combined, "设置") || strings.Contains(combined, "設定") {
		if label != "" {
			return fmt.Errorf("该账号触发 X 敏感/年龄限制（%s），请点右侧「打开此 X 页面查看」确认或开启敏感媒体设置后重试", truncateDiag(label, 60))
		}
		return fmt.Errorf("该账号触发 X 敏感/年龄限制，请点右侧「打开此 X 页面查看」确认查看或开启敏感媒体设置后重试")
	}
	if label != "" {
		return fmt.Errorf("X 页面未返回媒体（%s），可点右侧「打开此 X 页面查看」确认状态", truncateDiag(label, 70))
	}
	if len(diag.SeenOps) > 0 {
		return fmt.Errorf("等待 X 返回 @%s 媒体超时（已收到 %s，可点右侧「打开此 X 页面查看」确认是否存在年龄/验证提示）", handle, strings.Join(diag.SeenOps, "/"))
	}
	return fmt.Errorf("等待 X 页面返回媒体数据超时（请确认网络代理正常，或点右侧「打开此 X 页面查看」排查）")
}

func truncateDiag(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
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

	return s.resolveTweetLocked(ctx, sess, ref, 0)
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
		matchedEmpty     *twitter.Tweet
		matchedEmptyAt   time.Time
		configItem       *twitter.MediaItem
		configExactMatch bool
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
					if len(target.AllMedia(true)) == 0 && len(target.ReferencedTweetRefs) > 0 {
						for _, subRef := range target.ReferencedTweetRefs {
							if sub := byID[subRef.TweetID]; sub != nil {
								enrichTweet(sub)
								if attachReferencedMedia(target, sub, subRef) {
									break
								}
							}
						}
					}
					if len(target.AllMedia(true)) > 0 {
						return target, nil
					}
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
		// /1.1/videos/tweet/config/ response or richer GraphQL event before concluding.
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
		if depth < 1 && len(matchedEmpty.ReferencedTweetRefs) > 0 {
			// Release this hidden WebView window before recursing so only one resolver window exists at a time.
			destroyWin()
			limit := len(matchedEmpty.ReferencedTweetRefs)
			if limit > 2 {
				limit = 2
			}
			for _, subRef := range matchedEmpty.ReferencedTweetRefs[:limit] {
				if ctx.Err() != nil {
					break
				}
				sub, subErr := s.resolveTweetLocked(ctx, sess, subRef, depth+1)
				if subErr == nil && sub != nil && attachReferencedMedia(matchedEmpty, sub, subRef) {
					return matchedEmpty, nil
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

func attachConfigMedia(tw *twitter.Tweet, item *twitter.MediaItem) {
	if tw == nil || item == nil {
		return
	}
	cp := *item
	cp.TweetID = tw.ID
	if tw.Author.ScreenName != "" {
		cp.AuthorHandle = tw.Author.ScreenName
	}
	cp.Index = len(tw.Media) + 1
	tw.Media = append(tw.Media, cp)
}

func attachReferencedMedia(tw, sub *twitter.Tweet, ref twitter.TweetRef) bool {
	if tw == nil || sub == nil || len(sub.AllMedia(true)) == 0 {
		return false
	}
	lowRaw := strings.ToLower(ref.RawInput)
	if strings.Contains(lowRaw, "/video/") || strings.Contains(lowRaw, "/photo/") {
		for _, m := range sub.AllMedia(true) {
			m.Index = len(tw.Media) + 1
			m.TweetID = tw.ID
			if m.AuthorHandle == "" {
				m.AuthorHandle = tw.Author.ScreenName
			}
			tw.Media = append(tw.Media, m)
		}
		return len(tw.Media) > 0
	}
	if tw.QuotedTweet == nil {
		tw.QuotedTweet = sub
		return true
	}
	return false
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
	return isXAuthExpiredURL(u)
}

func isXAuthExpiredURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	if u == "" || u == "about:blank" {
		return false
	}
	return strings.Contains(u, "/i/flow/login") ||
		strings.Contains(u, "/i/flow/signup") ||
		strings.Contains(u, "/login") ||
		strings.Contains(u, "/account/access") ||
		strings.Contains(u, "accounts.google.com") ||
		strings.Contains(u, "appleid.apple.com")
}
