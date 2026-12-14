package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
)

func TestMainAppViewAndMenu(t *testing.T) {
	var minimized, toggledMax, closed bool
	application := app.New(app.Options{
		OutputDir: t.TempDir(),
		Platform: app.PlatformHooks{
			CustomChrome:   true,
			MinimizeWindow: func() { minimized = true },
			ToggleMaximize: func() bool { toggledMax = true; return true },
			CloseWindow:    func() { closed = true },
		},
	})

	menu := buildMenu(application)
	if menu == nil {
		t.Fatal("buildMenu returned nil")
	}

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	for _, want := range []string{"XFlow", "v2.1.4", "链接解析", "账号抓取", "下载队列", "登录 X", "解析链接"} {
		if !tt.HasText(want) {
			t.Errorf("expected %q in view, got texts: %q", want, tt.Texts())
		}
	}

	// Verify custom frameless window caption buttons dispatch to platform hooks.
	if err := tt.Click("最小化"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("最大化"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("关闭窗口"); err != nil {
		t.Fatal(err)
	}
	if !minimized || !toggledMax || !closed {
		t.Errorf("custom caption hooks not triggered: min=%v max=%v close=%v", minimized, toggledMax, closed)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestIsGraphQLRateLimited(t *testing.T) {
	if !isGraphQLRateLimited(`{"errors":[{"message":"Rate limit exceeded","code":88}]}`) {
		t.Error("expected code 88 payload to be detected as rate limited")
	}
	if !isGraphQLRateLimited(`{"errors":[{"code": 88}]}`) {
		t.Error("expected spaced code 88 payload to be detected as rate limited")
	}
	if isGraphQLRateLimited(`{"data":{"user":{"result":{}}}}`) {
		t.Error("normal GraphQL payload should not be flagged as rate limited")
	}
}

func TestFormatFirstPageFailureAndAuthURL(t *testing.T) {
	if isXAuthExpiredURL("about:blank") || isXAuthExpiredURL("") {
		t.Error("about:blank must not be treated as expired auth during initial worker navigation")
	}
	if !isXLoginFlowURL("about:blank") {
		t.Error("about:blank should remain login-flow-pending for OpenLogin polling")
	}
	if !isXAuthExpiredURL("https://x.com/i/flow/login?redirect_after_login=%2FAnaimiya") {
		t.Error("login redirect URL must trigger ErrAuthExpired")
	}

	err := formatFirstPageFailure("anaimiya", nil, pageDiagnosis{
		EmptyHeader: "Age-restricted adult content",
		EmptyBody:   "To view this media, update your settings.",
	})
	if err == nil || !strings.Contains(err.Error(), "敏感/年龄限制") || !strings.Contains(err.Error(), "打开此 X 页面查看") {
		t.Fatalf("unexpected age-restriction error: %v", err)
	}

	err = formatFirstPageFailure("anaimiya", nil, pageDiagnosis{
		SeenOps: []string{"UserByScreenName"},
	})
	if err == nil || !strings.Contains(err.Error(), "UserByScreenName") {
		t.Fatalf("expected seenOps diagnostic hint, got: %v", err)
	}
}

func TestProfileAndDocTargetMatching(t *testing.T) {
	if docURLMatchesTarget("about:blank", "linsivvi303") {
		t.Error("about:blank should not match target doc URL")
	}
	if !docURLMatchesTarget("https://x.com/linsivvi303/media", "linsivvi303") {
		t.Error("expected /linsivvi303/media to match")
	}
	if !docURLMatchesTarget("https://x.com/linsivvi303", "id:123456") {
		t.Error("expected id: handle to match committed x.com URL")
	}
	if !urlTargetsHandle("https://x.com/i/api/graphql/abc/UserByScreenName?variables=%7B%22screen_name%22%3A%22linsivvi303%22%7D", "linsivvi303") {
		t.Error("expected URL-encoded screen_name query to match target handle")
	}
	if urlTargetsHandle("https://x.com/i/api/graphql/abc/UserByScreenName?variables=%7B%22screen_name%22%3A%22other_user%22%7D", "linsivvi303") {
		t.Error("unrelated UserByScreenName URL should not match target handle")
	}
}
