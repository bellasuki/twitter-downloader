package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
)

func main() {
	var mainWin *mygo.Window

	application := app.New(app.Options{
		Platform: app.PlatformHooks{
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

	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(buildMenu(application))
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:     "X / 推特视频 & GIF 下载器",
			Width:     1120,
			Height:    760,
			MinWidth:  860,
			MinHeight: 580,
			StateKey:  "main",
			Content:   ui.View(application.View),
		})
	})

	mygo.App.OnQuit(func() {
		application.Close()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func buildMenu(application *app.App) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{
			Label: "文件",
			Submenu: []*mygo.MenuItem{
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
