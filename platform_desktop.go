//go:build !android && !ios

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
	"twitter-downloader/internal/config"
	"twitter-downloader/internal/netutil"
)

func preparePlatformApp() bool {
	// Ensure a single desktop instance on Windows/Linux/macOS; launching again focuses the window
	// and forwards any tweet URL passed on the command line.
	if !mygo.App.RequestSingleInstanceLock() {
		return false
	}

	var mainWin *mygo.Window

	cfgPath := resolveConfigPath()
	defaultOut := resolveDefaultDownloadsDir()
	cfgStore := config.NewStore(cfgPath)
	savedCfg, _ := cfgStore.Load()
	proxyRouter := netutil.NewProxyRouter(netutil.ProxyMode(savedCfg.ProxyMode), savedCfg.ProxyURL)
	xAuth := newDesktopXAuthService(proxyRouter, func() *mygo.Window { return mainWin })

	initialOutDir := strings.TrimSpace(savedCfg.OutputDir)
	if initialOutDir == "" {
		initialOutDir = defaultOut
	}

	application := app.New(app.Options{
		ConfigStore: cfgStore,
		ProxyRouter: proxyRouter,
		AuthService: xAuth,
		OutputDir:   initialOutDir,
		Platform: app.PlatformHooks{
			SupportsFolder: true,
			CustomChrome:   true,
			MinimizeWindow: func() {
				if mainWin != nil {
					mainWin.Minimize()
				}
			},
			ToggleMaximize: func() bool {
				if mainWin == nil {
					return false
				}
				if mainWin.IsMaximized() {
					mainWin.Unmaximize()
					return false
				}
				mainWin.Maximize()
				return true
			},
			CloseWindow: func() {
				if mainWin != nil {
					mainWin.Close()
				}
			},
			IsMaximized: func() bool {
				return mainWin != nil && mainWin.IsMaximized()
			},
			PickDirectory: func(current string) (string, error) {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent:            mainWin,
					Title:             "选择视频与 GIF 保存目录",
					DefaultPath:       current,
					Directory:         true,
					CreateDirectories: true,
				})
				if err != nil || len(paths) == 0 {
					return "", err
				}
				return paths[0], nil
			},
			PickFFmpegFile: func(current string) (string, error) {
				var filters []mygo.FileFilter
				if runtime.GOOS == "windows" {
					filters = []mygo.FileFilter{{Name: "FFmpeg 可执行文件", Extensions: []string{"exe"}}}
				}
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent:      mainWin,
					Title:       "选择可选 ffmpeg 可执行文件",
					DefaultPath: current,
					Filters:     filters,
				})
				if err != nil || len(paths) == 0 {
					return "", err
				}
				return paths[0], nil
			},
			OpenPath: func(path string) error {
				return mygo.Shell.OpenPath(path)
			},
			ShowInFolder: func(path string) {
				mygo.Shell.ShowItemInFolder(path)
			},
			Notify: func(title, body string) {
				if !mygo.NotificationsSupported() {
					return
				}
				n := mygo.NewNotification(mygo.NotificationOptions{
					Title: title,
					Body:  body,
				})
				n.OnClick(func() {
					if mainWin != nil {
						mainWin.Focus()
					}
				})
				_ = n.Show()
			},
		},
	})

	mygo.App.OnSecondInstance(func(args []string, _ string) {
		if mainWin != nil {
			if mainWin.IsMinimized() {
				mainWin.Restore()
			}
			mainWin.Show()
			mainWin.Focus()
		}
		if len(args) > 1 {
			application.IngestExternalURLs(strings.Join(args[1:], "\n"))
		}
	})

	var stopClipWatch func()

	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(buildMenu(application))
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:             "XFlow · 推特视频 & GIF 下载器",
			Width:             1180,
			Height:            780,
			MinWidth:          720,
			MinHeight:         560,
			StateKey:          "main",
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			CornerRadius:      12,
			AutoHideMenuBar:   true,
			BackgroundColor:   "light-dark(#F2F5FA, #090C12)",
			Content:           ui.View(application.View),
		})

		// Ensure hidden X WebView worker closes when the main window closes so the process exits cleanly.
		mainWin.OnClosed(func() {
			xAuth.Close()
		})

		stopClipWatch = mygo.Clipboard.OnChanged(func() {
			text := mygo.Clipboard.ReadText()
			application.HandleClipboardChange(text)
		})

		// Silently restore persisted X login session (without popping any window).
		application.RestoreAuthSessionAsync()

		if len(os.Args) > 1 {
			application.IngestExternalURLs(strings.Join(os.Args[1:], "\n"))
		}
	})

	mygo.App.OnQuit(func() {
		if stopClipWatch != nil {
			stopClipWatch()
		}
		xAuth.Close()
		application.SaveConfig()
		application.Close()
	})

	return true
}

func resolveConfigPath() string {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		cfgPath := filepath.Join(dir, "config.json")
		if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
			legacy := filepath.Join(filepath.Dir(dir), "Twitter Downloader", "config.json")
			if data, readErr := os.ReadFile(legacy); readErr == nil && len(data) > 0 {
				if mkErr := os.MkdirAll(dir, 0o755); mkErr == nil {
					_ = os.WriteFile(cfgPath, data, 0o600)
				}
			}
		}
		return cfgPath
	}
	return config.DefaultPath()
}

func resolveDefaultDownloadsDir() string {
	if dir, err := mygo.App.Path(mygo.PathDownloads); err == nil && dir != "" {
		return filepath.Join(dir, "X-Downloads")
	}
	return app.DefaultOutputDir()
}

func buildMenu(application *app.App) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{
			Label: "文件",
			Submenu: []*mygo.MenuItem{
				{
					Label:       "应用设置…",
					Accelerator: "CmdOrCtrl+,",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						if win != nil {
							win.Update(func() { application.OpenSettings() })
						}
					},
				},
				mygo.Separator(),
				{
					Label:       "选择保存目录…",
					Accelerator: "CmdOrCtrl+O",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						if win != nil {
							win.Update(func() { application.ChooseOutputDir() })
						}
					},
				},
				{
					Label:       "打开保存目录",
					Accelerator: "CmdOrCtrl+Shift+O",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						if win != nil {
							win.Update(func() { application.OpenOutputDir() })
						}
					},
				},
				mygo.Separator(),
				{
					Label: "取消所有下载",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						if win != nil {
							win.Update(func() { application.CancelAllJobs() })
						}
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleWindowMenu},
	})
}
