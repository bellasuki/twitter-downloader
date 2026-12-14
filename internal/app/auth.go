package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/twitter"
)

// ErrAuthExpired indicates that the stored X login session is missing or expired and requires re-login.
var ErrAuthExpired = errors.New("X 登录态已失效，请点击顶部「登录 X」重新登录")

// AuthState describes the current authenticated X account session.
type AuthState struct {
	LoggedIn    bool
	ScreenName  string
	DisplayName string
}

// AuthService abstracts the platform-native X browser login and authenticated media fetcher
// (Windows Edge WebView2 / macOS WKWebView / Linux WebKitGTK, or Android WebView in the future).
type AuthService interface {
	Available() bool
	CheckSession(ctx context.Context) (AuthState, error)
	OpenLogin(onUpdate func(AuthState)) error
	OpenBrowserWindow() error
	OpenBrowserURL(targetURL string) error
	ImportCookies(ctx context.Context, authToken, ct0 string) (AuthState, error)
	Logout(ctx context.Context) error
	SyncProxy() error
	FetchAccountMedia(ctx context.Context, handle, cursor string, count int) (*twitter.AccountMediaPage, error)
	ResolveTweet(ctx context.Context, ref twitter.TweetRef) (*twitter.Tweet, error)
	Close()
}

// ParseCookieInput forgivingly extracts X's auth_token and ct0 values from common copy/paste formats:
//   - HTTP Cookie header: "auth_token=xxx; ct0=yyy; ..."
//   - Multi-line key=value pairs
//   - Browser extension JSON cookie export: [{"name":"auth_token","value":"..."}, ...]
//   - Netscape cookies.txt tab-separated rows
func ParseCookieInput(raw string) (authToken, ct0 string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("请粘贴包含 auth_token 与 ct0 的 Cookie 文本")
	}

	// 1. JSON array export (Cookie-Editor / EditThisCookie).
	if strings.HasPrefix(s, "[") {
		var items []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if jerr := json.Unmarshal([]byte(s), &items); jerr == nil {
			for _, it := range items {
				switch strings.ToLower(strings.TrimSpace(it.Name)) {
				case "auth_token":
					authToken = strings.TrimSpace(it.Value)
				case "ct0":
					ct0 = strings.TrimSpace(it.Value)
				}
			}
		}
	}

	// 2. Netscape cookies.txt tab-separated lines.
	if authToken == "" || ct0 == "" {
		for _, line := range strings.Split(s, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) >= 7 {
				name := strings.ToLower(strings.TrimSpace(fields[5]))
				val := strings.TrimSpace(fields[6])
				if name == "auth_token" && authToken == "" {
					authToken = val
				} else if name == "ct0" && ct0 == "" {
					ct0 = val
				}
			}
		}
	}

	// 3. Header / semicolon / newline key=value format (also strips optional "Cookie:" prefix).
	if authToken == "" || ct0 == "" {
		cleaned := strings.TrimPrefix(s, "Cookie:")
		cleaned = strings.TrimPrefix(cleaned, "cookie:")
		cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
		parts := strings.FieldsFunc(cleaned, func(r rune) bool {
			return r == ';' || r == '\n'
		})
		for _, part := range parts {
			part = strings.TrimSpace(part)
			eq := strings.IndexByte(part, '=')
			if eq <= 0 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(part[:eq]))
			v := strings.Trim(strings.TrimSpace(part[eq+1:]), `"'`)
			if k == "auth_token" && authToken == "" {
				authToken = v
			} else if k == "ct0" && ct0 == "" {
				ct0 = v
			}
		}
	}

	if authToken == "" {
		return "", "", fmt.Errorf("未识别到 auth_token（推荐使用上方「一键登录 X」免手动复制）")
	}
	if ct0 == "" {
		return "", "", fmt.Errorf("未识别到 ct0（需要同时包含 auth_token 和 ct0）")
	}
	return authToken, ct0, nil
}

// AuthDisplayLabel returns the compact button label shown in the top navigation bar.
func (a *App) AuthDisplayLabel() string {
	if !a.AuthLoggedIn.Get() {
		return "登录 X"
	}
	if sn := strings.TrimSpace(a.AuthScreenName.Get()); sn != "" {
		return "@" + sn
	}
	return "已登录 X"
}

// RestoreAuthSessionAsync silently checks persisted WebView2 login cookies on startup without
// opening any visible window.
func (a *App) RestoreAuthSessionAsync() {
	if a.authService == nil || !a.authService.Available() {
		return
	}
	go func() {
		state, err := a.authService.CheckSession(context.Background())
		if err != nil {
			return
		}
		a.postToUI(func() {
			a.applyAuthState(state, false)
		})
	}()
}

// HandleAuthButtonClick provides the foolproof 1-click flow:
//   - If logged out: immediately launches the native X login window (zero extra clicks!).
//   - If logged in: opens the compact account status modal (check session / switch / logout).
func (a *App) HandleAuthButtonClick() {
	if a.AuthLoggedIn.Peek() {
		a.AuthErrorText.Set("")
		a.AuthManualOpen.Set(false)
		a.AuthDialogOpen.Set(true)
		return
	}
	if a.authService != nil && a.authService.Available() {
		a.StartOneClickLogin()
		return
	}
	a.AuthErrorText.Set("")
	a.AuthManualOpen.Set(true)
	a.AuthDialogOpen.Set(true)
}

// StartOneClickLogin opens the native X login window and auto-syncs the session on completion.
func (a *App) StartOneClickLogin() {
	c := ui.Current()
	if a.authService == nil || !a.authService.Available() {
		a.AuthErrorText.Set("当前系统未检测到 WebView 组件，可展开下方手动导入 Cookie")
		a.AuthManualOpen.Set(true)
		a.AuthDialogOpen.Set(true)
		return
	}
	a.AuthBusy.Set(true)
	a.AuthErrorText.Set("")
	a.AuthDialogOpen.Set(false)

	err := a.authService.OpenLogin(func(st AuthState) {
		a.postToUI(func() {
			a.AuthBusy.Set(false)
			a.applyAuthState(st, true)
		})
	})
	if err != nil {
		a.AuthBusy.Set(false)
		a.AuthErrorText.Set(err.Error())
		showErrorToast(c, "无法打开登录窗口", err.Error())
		return
	}
	showToast(c, "请在弹出的 X 登录窗口完成登录，成功后会自动关闭并同步")
}

// OpenAuthBrowserWindow shows the logged-in X session window so the user can inspect or re-verify.
func (a *App) OpenAuthBrowserWindow() {
	c := ui.Current()
	if a.authService == nil || !a.authService.Available() {
		showErrorToast(c, "不可用", "当前系统环境不支持内置浏览器窗口")
		return
	}
	a.AuthDialogOpen.Set(false)
	if err := a.authService.OpenBrowserWindow(); err != nil {
		showErrorToast(c, "打开 X 窗口失败", err.Error())
	}
}

// OpenCurrentAccountInXBrowser opens the currently entered account's /media page directly inside
// the shared logged-in X WebView2 window so the user can see or confirm any age/sensitive prompt.
func (a *App) OpenCurrentAccountInXBrowser() {
	c := ui.Current()
	if a.authService == nil || !a.authService.Available() {
		showErrorToast(c, "不可用", "当前系统环境不支持内置浏览器窗口")
		return
	}
	targetURL := "https://x.com/home"
	if handle, err := twitter.ParseAccountHandle(a.AccountInput.Peek()); err == nil && handle != "" {
		targetURL = fmt.Sprintf("https://x.com/%s/media", handle)
	}
	if err := a.authService.OpenBrowserURL(targetURL); err != nil {
		showErrorToast(c, "打开 X 页面失败", err.Error())
	}
}

// RefreshAuthSession re-checks the stored X cookies and updates the UI status badge.
func (a *App) RefreshAuthSession() {
	c := ui.Current()
	if a.authService == nil {
		return
	}
	a.AuthBusy.Set(true)
	a.AuthErrorText.Set("")
	go func() {
		st, err := a.authService.CheckSession(context.Background())
		c.Post(func() {
			a.AuthBusy.Set(false)
			if err != nil {
				a.AuthErrorText.Set(err.Error())
				return
			}
			a.applyAuthState(st, true)
		})
	}()
}

// ImportAuthCookieString imports manually pasted Cookie text into the persistent session.
func (a *App) ImportAuthCookieString() {
	c := ui.Current()
	if a.authService == nil {
		a.AuthErrorText.Set("当前环境未初始化登录服务")
		return
	}
	token, ct0, err := ParseCookieInput(a.AuthCookieInput.Peek())
	if err != nil {
		a.AuthErrorText.Set(err.Error())
		return
	}
	a.AuthBusy.Set(true)
	a.AuthErrorText.Set("")
	go func() {
		st, err := a.authService.ImportCookies(context.Background(), token, ct0)
		c.Post(func() {
			a.AuthBusy.Set(false)
			if err != nil {
				a.AuthErrorText.Set(err.Error())
				return
			}
			a.AuthCookieInput.Set("")
			a.AuthManualOpen.Set(false)
			a.AuthDialogOpen.Set(false)
			a.applyAuthState(st, true)
		})
	}()
}

// LogoutX clears the persisted X login session and returns to anonymous mode.
func (a *App) LogoutX() {
	c := ui.Current()
	if a.authService == nil {
		return
	}
	a.AuthBusy.Set(true)
	a.AuthErrorText.Set("")
	go func() {
		err := a.authService.Logout(context.Background())
		c.Post(func() {
			a.AuthBusy.Set(false)
			if err != nil {
				a.AuthErrorText.Set(err.Error())
				showErrorToast(c, "退出登录失败", err.Error())
				return
			}
			a.AuthLoggedIn.Set(false)
			a.AuthScreenName.Set("")
			a.AuthDialogOpen.Set(false)
			a.SaveConfig()
			showToast(c, "已退出 X 登录态，切换回免登录模式")
		})
	}()
}

func (a *App) applyAuthState(st AuthState, notify bool) {
	prevLogged := a.AuthLoggedIn.Peek()
	a.AuthLoggedIn.Set(st.LoggedIn)
	if st.LoggedIn {
		if strings.TrimSpace(st.ScreenName) != "" {
			a.AuthScreenName.Set(strings.TrimPrefix(strings.TrimSpace(st.ScreenName), "@"))
		}
		a.SaveConfig()
		if notify {
			a.mu.Lock()
			c := a.uiCtx
			a.mu.Unlock()
			if c != nil {
				who := "X 账号"
				if sn := a.AuthScreenName.Peek(); sn != "" {
					who = "@" + sn
				}
				showToast(c, fmt.Sprintf("已登录 %s，已解锁敏感账号与完整历史抓取", who))
			}
		}
		return
	}

	if prevLogged {
		a.AuthScreenName.Set("")
		a.SaveConfig()
		if notify {
			a.mu.Lock()
			c := a.uiCtx
			a.mu.Unlock()
			if c != nil {
				showToast(c, "当前未登录 X 账号")
			}
		}
	}
}
