package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

func defaultVideoOpener(rawURL string) (*ui.VideoPlayer, error) {
	return video.OpenURL(rawURL)
}

// OpenPreview launches the in-app cinema preview dialog for a video, GIF, or photo.
func (a *App) OpenPreview(row *MediaRow) {
	c := ui.Current()
	if row == nil {
		return
	}
	a.closePreviewPlayer()
	seq := a.previewSeq.Add(1)

	gallery, pageIdx := a.resolvePhotoGallery(row)
	a.PreviewGallery.Set(gallery)
	a.PreviewPage.Set(pageIdx)

	v := row.SelectedVariantValue()
	a.PreviewRow.Set(row)
	a.PreviewVariant.Set(v.Label)
	a.PreviewPhoto.Set(row.Thumb.Peek())
	a.PreviewFallback.Set("")
	a.PreviewLoading.Set(true)
	a.PreviewOpen.Set(true)

	if row.Item.Type == twitter.MediaPhoto {
		urlStr := v.URL
		if urlStr == "" {
			a.PreviewLoading.Set(false)
			return
		}
		a.loadPreviewImageAsync(c, seq, urlStr, true)
		return
	}

	// If the card uses netimage (row.Thumb is nil), load a sharp bounded poster in the background
	// so the cinema stage shows a cover while buffering or when falling back on unsupported codecs.
	if row.Thumb.Peek() == nil && row.Item.ThumbnailURL != "" {
		a.loadPreviewImageAsync(c, seq, row.Item.ThumbnailURL, false)
	}

	// Open live GPU-accelerated native VideoPlayer (Windows Media Foundation on Windows).
	a.loadPreviewStream(c, seq, row, v)
}

// resolvePhotoGallery finds sibling photos belonging to the same tweet so mobile
// preview sheets can let users swipe between all photos in a multi-photo post.
func (a *App) resolvePhotoGallery(target *MediaRow) ([]*MediaRow, int) {
	if target == nil || target.Item.Type != twitter.MediaPhoto {
		return nil, 0
	}
	for _, entry := range a.Tweets.Peek() {
		idx := -1
		var photos []*MediaRow
		for _, r := range entry.Rows {
			if r.Item.Type != twitter.MediaPhoto {
				continue
			}
			if r == target || r.Key == target.Key {
				idx = len(photos)
			}
			photos = append(photos, r)
		}
		if idx >= 0 {
			if len(photos) > 1 {
				return photos, idx
			}
			return nil, 0
		}
	}
	if target.Item.TweetID != "" {
		idx := -1
		var photos []*MediaRow
		for _, r := range a.AccountRows.Peek() {
			if r.Item.Type != twitter.MediaPhoto || r.Item.TweetID != target.Item.TweetID {
				continue
			}
			if r == target || r.Key == target.Key {
				idx = len(photos)
			}
			photos = append(photos, r)
		}
		if idx >= 0 && len(photos) > 1 {
			return photos, idx
		}
	}
	return nil, 0
}

// SelectPreviewGalleryPage switches the active PreviewRow when the user swipes
// across a multi-photo gallery page in mobile.PageView.
func (a *App) SelectPreviewGalleryPage(idx int) {
	gallery := a.PreviewGallery.Peek()
	if idx < 0 || idx >= len(gallery) {
		return
	}
	target := gallery[idx]
	if target == nil || target == a.PreviewRow.Peek() {
		return
	}
	c := ui.Current()
	seq := a.previewSeq.Add(1)
	v := target.SelectedVariantValue()
	a.PreviewRow.Set(target)
	a.PreviewVariant.Set(v.Label)
	a.PreviewPhoto.Set(target.Thumb.Peek())
	a.PreviewFallback.Set("")
	if v.URL == "" {
		a.PreviewLoading.Set(false)
		return
	}
	a.PreviewLoading.Set(true)
	a.loadPreviewImageAsync(c, seq, v.URL, true)
}

func (a *App) loadPreviewImageAsync(c *ui.Context, seq uint64, urlStr string, isPrimaryPhoto bool) {
	ctx := a.thumbCtx
	loader := a.loadPreviewImg
	if loader == nil {
		loader = a.loadThumb
	}
	go func() {
		img, err := loader(ctx, urlStr)
		if ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if a.previewSeq.Load() != seq {
				return
			}
			if isPrimaryPhoto {
				a.PreviewLoading.Set(false)
				if err != nil {
					a.PreviewFallback.Set("原图预览加载失败，仍可直接下载")
					return
				}
			}
			if err == nil && img != nil {
				a.PreviewPhoto.Set(img)
			}
		})
	}()
}

// SwitchPreviewVariant reloads the preview stream when the user selects a different resolution in the modal.
func (a *App) SwitchPreviewVariant(label string) {
	c := ui.Current()
	row := a.PreviewRow.Peek()
	if row == nil || row.Item.Type == twitter.MediaPhoto {
		return
	}
	row.SelectedVariant.Set(label)
	a.PreviewVariant.Set(label)

	a.closePreviewPlayer()
	seq := a.previewSeq.Add(1)
	a.PreviewLoading.Set(true)
	a.PreviewFallback.Set("")
	a.loadPreviewStream(c, seq, row, row.SelectedVariantValue())
}

func (a *App) loadPreviewStream(c *ui.Context, seq uint64, row *MediaRow, v twitter.Variant) {
	if v.URL == "" {
		a.PreviewLoading.Set(false)
		a.PreviewFallback.Set("暂无可播放流地址")
		return
	}

	streamURL := v.URL
	if a.proxyRouter != nil {
		if mode, _ := a.proxyRouter.Settings(); mode == netutil.ProxyCustom {
			if localURL, stopFn, err := a.startPreviewStreamProxy(v.URL); err == nil {
				streamURL = localURL
				a.previewProxyStop = stopFn
			}
		}
	}

	if a.platform.OpenMobilePlayer != nil {
		isGIF := row.Item.Type == twitter.MediaGIF
		a.PreviewMobileMuted.Set(isGIF)
		a.PreviewMobileState.Set(MobilePlayerState{})
		handle, err := a.platform.OpenMobilePlayer(streamURL, isGIF, func(st MobilePlayerState) {
			a.postToUI(func() {
				if a.previewSeq.Load() != seq {
					return
				}
				a.PreviewMobileState.Set(st)
				if st.Ready || st.Error != "" {
					a.PreviewLoading.Set(false)
				}
				if st.Error != "" {
					a.PreviewFallback.Set("视频流加载受限，已显示高清封面，可直接下载")
				}
			})
		})
		if a.previewSeq.Load() != seq {
			if handle != nil {
				handle.Destroy()
			}
			return
		}
		if err == nil && handle != nil {
			a.PreviewMobileView.Set(handle)
			a.PreviewLoading.Set(false)
			return
		}
	}

	player, err := a.openVideo(streamURL)
	if a.previewSeq.Load() != seq {
		if player != nil {
			player.Close()
		}
		return
	}
	a.PreviewLoading.Set(false)
	if err != nil {
		a.stopPreviewProxy()
		if a.platform.IsMobile {
			a.PreviewFallback.Set("暂不支持在线解码此视频流，已显示高清封面，可直接下载至相册")
		} else {
			a.PreviewFallback.Set("当前系统环境不支持内嵌视频播放（Windows 下可原生播放），已显示高清封面，可直接下载")
		}
		return
	}
	if row.Item.Type == twitter.MediaGIF {
		player.SetLoop(true)
		player.SetMuted(true)
	}
	a.PreviewPlayer.Set(player)
	_ = c
}

// startPreviewStreamProxy spins up a single-stream ephemeral 127.0.0.1 HTTP forwarder backed by
// the app's ProxyRouter so OS media players (e.g. Windows Media Foundation) can stream Twitter
// MP4s seamlessly even when the user configures a custom SOCKS5 or HTTP proxy.
func (a *App) startPreviewStreamProxy(targetURL string) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	var tok [8]byte
	_, _ = rand.Read(tok[:])
	path := "/" + hex.EncodeToString(tok[:]) + ".mp4"
	client := a.proxyRouter.NewHTTPClient(0)

	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
		if rng := r.Header.Get("Range"); rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
			if val := resp.Header.Get(h); val != "" {
				w.Header().Set(h, val)
			}
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, resp.Body)
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()

	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = ln.Close()
	}
	return "http://" + ln.Addr().String() + path, stop, nil
}

// ClosePreview closes the preview modal and frees any active video decoder and preview image resources.
func (a *App) ClosePreview() {
	a.PreviewOpen.Set(false)
	a.releasePreviewResources()
}

// releasePreviewResources stops any active video stream and clears the decoded preview bitmap
// so full-res preview memory is returned immediately when the modal closes.
func (a *App) releasePreviewResources() {
	a.closePreviewPlayer()
	a.PreviewPhoto.Set(nil)
	a.PreviewGallery.Set(nil)
	a.PreviewPage.Set(0)
}

func (a *App) closePreviewPlayer() {
	a.previewSeq.Add(1)
	if p := a.PreviewPlayer.Peek(); p != nil {
		a.PreviewPlayer.Set(nil)
		p.Close()
	}
	if mv := a.PreviewMobileView.Peek(); mv != nil {
		a.PreviewMobileView.Set(nil)
		mv.Destroy()
	}
	a.PreviewMobileState.Set(MobilePlayerState{})
	a.stopPreviewProxy()
}

func (a *App) stopPreviewProxy() {
	if a.previewProxyStop != nil {
		fn := a.previewProxyStop
		a.previewProxyStop = nil
		fn()
	}
}

func formatDurationClock(d time.Duration) string {
	if d <= 0 {
		return "00:00"
	}
	sec := int(math.Round(d.Seconds()))
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}
