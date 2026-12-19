//go:build android || ios

package main

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
	"twitter-downloader/internal/config"
)

// preparePlatformApp configures the mobile runtime (Android / iOS) reusing the exact same
// Go core and responsive Native UI view.
func preparePlatformApp() bool {
	var cfgPath string
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		cfgPath = filepath.Join(dir, "config.json")
	}

	var outDir string
	if dir, err := mygo.App.Path(mygo.PathDownloads); err == nil && dir != "" {
		outDir = filepath.Join(dir, "X-Downloads")
	}

	cfgStore := config.NewStore(cfgPath)
	savedCfg, _ := cfgStore.Load()
	if savedCfg.OutputDir != "" {
		outDir = savedCfg.OutputDir
	}

	application := app.New(app.Options{
		ConfigStore: cfgStore,
		OutputDir:   outDir,
		Platform: app.PlatformHooks{
			SupportsFolder: false,
			OpenPath: func(path string) error {
				return mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			ShowInFolder: func(path string) {
				_ = mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			Notify: func(title, body string) {
				if !mygo.NotificationsSupported() {
					return
				}
				_ = mygo.NewNotification(mygo.NotificationOptions{
					Title: title,
					Body:  body,
				}).Show()
			},
		},
	})

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "X 视频 & GIF 下载器",
			BackgroundColor: "light-dark(#F5F7FA, #0F1218)",
			Content:         ui.View(application.View),
		})
	})

	mygo.App.OnQuit(func() {
		application.SaveConfig()
		application.Close()
	})

	return true
}
