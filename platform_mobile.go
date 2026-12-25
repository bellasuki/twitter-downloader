//go:build android || ios

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/androidbridge"
	"twitter-downloader/internal/app"
	"twitter-downloader/internal/config"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

type mobileVideoHandleAdapter struct {
	*videoplayer.Player
}

func (m *mobileVideoHandleAdapter) NativeView() ui.NativeWebView {
	if m == nil || m.Player == nil {
		return nil
	}
	return m.Player
}

func (m *mobileVideoHandleAdapter) SetMuted(muted bool) {
	if m == nil || m.Player == nil {
		return
	}
	if muted {
		m.Player.SetVolume(0)
	} else {
		m.Player.SetVolume(1)
	}
}

// preparePlatformApp configures the Android / iOS mobile runtime following Google's official
// Android design & engineering standards: Material Design 3 edge-to-edge UI, Scoped Storage
// MediaStore gallery saving, ACTION_SEND share target, hardware MediaPlayer preview,
// MediaMetadataRetriever zero-FFmpeg GIF encoding, haptics, and background KeepRunning service.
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

	// Apply saved Light / Dark / System appearance before the first frame renders to avoid flash.
	applyMobileAppearance(savedCfg.ThemeMode)

	proxyRouter := netutil.NewProxyRouter(netutil.ProxyMode(savedCfg.ProxyMode), savedCfg.ProxyURL)

	var (
		winMu   sync.RWMutex
		mainWin *mygo.Window
	)
	getMainWin := func() *mygo.Window {
		winMu.RLock()
		defer winMu.RUnlock()
		return mainWin
	}

	authSvc := newMobileXAuthService(proxyRouter, getMainWin)

	application := app.New(app.Options{
		ConfigStore: cfgStore,
		ProxyRouter: proxyRouter,
		AuthService: authSvc,
		OutputDir:   outDir,
		Platform: app.PlatformHooks{
			IsMobile:       true,
			SupportsFolder: false,
			OpenPath: func(path string) error {
				if androidbridge.Available() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					return androidbridge.OpenMedia(ctx, "", path, "")
				}
				return mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			OpenMedia: func(uri, path, mimeType string) error {
				if androidbridge.Available() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					return androidbridge.OpenMedia(ctx, uri, path, mimeType)
				}
				return mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			ShareFile: func(path string) error {
				return mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			ShowInFolder: func(path string) {
				_ = mygo.Share(mygo.ShareOptions{Files: []string{path}})
			},
			ExportMedia: func(ctx context.Context, localPath string, mediaType twitter.MediaType, filename string) (string, string, error) {
				if !androidbridge.Available() {
					return "", "", nil
				}
				res, err := androidbridge.SaveToGallery(ctx, localPath, string(mediaType), filename)
				if err != nil {
					return "", "", err
				}
				return res.URI, res.DisplayPath, nil
			},
			KeepRunning: func(reason string) func() {
				return mygo.Power.KeepRunning(reason)
			},
			Haptic: func(kind string) {
				switch kind {
				case "selection":
					mygo.Haptics.Selection()
				case "light":
					mygo.Haptics.Light()
				case "medium":
					mygo.Haptics.Medium()
				case "heavy":
					mygo.Haptics.Heavy()
				case "success":
					mygo.Haptics.Success()
				case "warning":
					mygo.Haptics.Warning()
				case "error":
					mygo.Haptics.Error()
				}
			},
			SetSystemBars: applyMobileAppearance,
			OpenMobilePlayer: func(streamURL string, isGIF bool, onState func(app.MobilePlayerState)) (app.MobileVideoHandle, error) {
				w := getMainWin()
				if w == nil || w.IsDestroyed() {
					return nil, fmt.Errorf("主窗口尚未就绪")
				}
				p, err := videoplayer.New(w, streamURL, videoplayer.Options{
					AutoPlay: true,
					Loop:     isGIF,
					Muted:    isGIF,
				})
				if err != nil {
					return nil, err
				}
				if onState != nil {
					p.OnState(func(st videoplayer.State) {
						onState(app.MobilePlayerState{
							Ready:    st.Ready,
							Playing:  st.Playing,
							Ended:    st.Ended,
							Position: st.Position,
							Duration: st.Duration,
							Width:    st.Width,
							Height:   st.Height,
							Error:    st.Error,
						})
					})
				}
				return &mobileVideoHandleAdapter{Player: p}, nil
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

	var offShare func()

	mygo.App.OnOpenURL(func(rawURL string) {
		application.IngestExternalURLs(rawURL)
	})

	mygo.Power.OnSuspend(func() {
		application.SaveConfig()
	})

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "XFlow",
			BackgroundColor: "light-dark(#F7F6F3, #141413)",
			Content:         ui.View(application.View),
		})
		winMu.Lock()
		mainWin = win
		winMu.Unlock()

		// Subscribe to Android Share Target (ACTION_SEND text/plain) intents and drain any cold-launch share.
		offShare = androidbridge.OnSharedText(func(shared string) {
			application.IngestExternalURLs(shared)
		})
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if shared, err := androidbridge.ConsumePendingShare(ctx); err == nil && shared != "" {
				application.IngestExternalURLs(shared)
			}
		}()

		// Silently restore persisted X WebView login session asynchronously on launch.
		application.RestoreAuthSessionAsync()
	})

	mygo.App.OnQuit(func() {
		if offShare != nil {
			offShare()
		}
		application.SaveConfig()
		application.Close()
	})

	return true
}

func applyMobileAppearance(themeMode int) {
	switch themeMode {
	case 1:
		mygo.Theme.SetSource(mygo.ThemeLight)
		mygo.SystemBars.SetStyle(mygo.BarStyleDark)
	case 2:
		mygo.Theme.SetSource(mygo.ThemeDark)
		mygo.SystemBars.SetStyle(mygo.BarStyleLight)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
		mygo.SystemBars.SetStyle(mygo.BarStyleAuto)
	}
}
