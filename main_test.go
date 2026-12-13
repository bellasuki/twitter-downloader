package main

import (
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

	for _, want := range []string{"XFlow", "v2.1.2", "链接解析", "账号抓取", "下载队列", "登录 X", "解析链接"} {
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
