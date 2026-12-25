//go:build android

package androidbridge

import (
	"context"
	"encoding/json"

	"github.com/egoist/mygo"
)

const pluginID = "xflow_android"

// Available reports whether the Android native bridge is active in this binary.
func Available() bool { return true }

// OnSharedText subscribes to live Intent.ACTION_SEND text shares from Android apps (e.g. X).
func OnSharedText(fn func(string)) func() {
	if fn == nil {
		return func() {}
	}
	return mygo.Native(pluginID).On("shared_text", func(data []byte) {
		var txt string
		if err := json.Unmarshal(data, &txt); err == nil && txt != "" {
			fn(txt)
		}
	})
}

// ConsumePendingShare returns and clears any ACTION_SEND shared text captured during cold launch.
func ConsumePendingShare(ctx context.Context) (string, error) {
	var res struct {
		Text string `json:"text"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "consumePendingShare", nil, &res); err != nil {
		return "", err
	}
	return res.Text, nil
}

// SaveToGallery exports a locally downloaded file into Android MediaStore (Movies/XFlow or Pictures/XFlow).
func SaveToGallery(ctx context.Context, srcPath, mediaType, filename string) (GalleryResult, error) {
	var res GalleryResult
	err := mygo.Native(pluginID).Call(ctx, "saveToGallery", map[string]any{
		"path":      srcPath,
		"mediaType": mediaType,
		"filename":  filename,
	}, &res)
	return res, err
}

// OpenMedia launches Android's native ACTION_VIEW viewer for a MediaStore content:// URI or file path.
func OpenMedia(ctx context.Context, uri, path, mimeType string) error {
	return mygo.Native(pluginID).Call(ctx, "openMedia", map[string]any{
		"uri":      uri,
		"path":     path,
		"mimeType": mimeType,
	}, nil)
}

// ExtractFrames decodes video frames from an MP4 file using Android's native MediaMetadataRetriever.
func ExtractFrames(ctx context.Context, inputPath, outDir string, fps, maxWidth, maxFrames int) (FrameExtractResult, error) {
	var res FrameExtractResult
	err := mygo.Native(pluginID).Call(ctx, "extractFrames", map[string]any{
		"inputPath": inputPath,
		"outDir":    outDir,
		"fps":       fps,
		"maxWidth":  maxWidth,
		"maxFrames": maxFrames,
	}, &res)
	return res, err
}

// HasXCookies reports whether Android's shared WebView CookieManager has valid X auth_token + ct0 cookies.
func HasXCookies(ctx context.Context) (bool, error) {
	var res struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "hasXCookies", nil, &res); err != nil {
		return false, err
	}
	return res.LoggedIn, nil
}

// SetXCookies injects auth_token and ct0 into Android's shared WebView CookieManager and flushes to disk.
func SetXCookies(ctx context.Context, authToken, ct0 string) error {
	return mygo.Native(pluginID).Call(ctx, "setXCookies", map[string]any{
		"authToken": authToken,
		"ct0":       ct0,
	}, nil)
}

// ClearXCookies wipes X WebView cookies and site storage on Android.
func ClearXCookies(ctx context.Context) error {
	return mygo.Native(pluginID).Call(ctx, "clearXCookies", nil, nil)
}

// SetWebViewProxy updates AndroidX WebView ProxyController override (empty string clears override).
func SetWebViewProxy(ctx context.Context, proxyURL string) error {
	return mygo.Native(pluginID).Call(ctx, "setWebViewProxy", map[string]any{
		"proxyUrl": proxyURL,
	}, nil)
}

// WorkerLoad navigates an attached offscreen Android WebView slot with preloadJS injected at document start.
func WorkerLoad(ctx context.Context, slot, targetURL, preloadJS string) error {
	return mygo.Native(pluginID).Call(ctx, "workerLoad", map[string]any{
		"slot":      slot,
		"url":       targetURL,
		"preloadJS": preloadJS,
	}, nil)
}

// WorkerEval evaluates JavaScript inside the specified Android offscreen WebView slot and returns the decoded string.
func WorkerEval(ctx context.Context, slot, js string) (string, error) {
	var res struct {
		Value string `json:"value"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "workerEval", map[string]any{
		"slot": slot,
		"js":   js,
	}, &res); err != nil {
		return "", err
	}
	return res.Value, nil
}

// WorkerURL returns the current URL of the specified Android offscreen WebView slot.
func WorkerURL(ctx context.Context, slot string) (string, error) {
	var res struct {
		URL string `json:"url"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "workerURL", map[string]any{
		"slot": slot,
	}, &res); err != nil {
		return "", err
	}
	return res.URL, nil
}

// WorkerDestroy detaches and destroys the specified Android offscreen WebView slot.
func WorkerDestroy(ctx context.Context, slot string) error {
	return mygo.Native(pluginID).Call(ctx, "workerDestroy", map[string]any{
		"slot": slot,
	}, nil)
}
