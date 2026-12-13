package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
)

func TestMainAppViewAndMenu(t *testing.T) {
	application := app.New(app.Options{
		OutputDir: t.TempDir(),
	})

	menu := buildMenu(application)
	if menu == nil {
		t.Fatal("buildMenu returned nil")
	}

	tt := ui.NewTester(application.View, 1120, 760)
	defer tt.Close()

	if !tt.HasText("X / 推特视频 & GIF 下载器") {
		t.Errorf("expected app title in view, got texts: %q", tt.Texts())
	}
	if !tt.HasText("解析链接") {
		t.Errorf("expected parse button in view, got texts: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}
