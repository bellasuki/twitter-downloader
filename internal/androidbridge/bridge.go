package androidbridge

import "strings"

// GalleryResult describes the outcome of exporting a downloaded file into Android's MediaStore.
type GalleryResult struct {
	URI            string `json:"uri"`
	DisplayPath    string `json:"displayPath"`
	SavedToGallery bool   `json:"savedToGallery"`
}

// FrameExtractResult holds temporary PNG frame paths decoded by Android MediaCodec / MediaMetadataRetriever.
type FrameExtractResult struct {
	Frames       []string `json:"frames"`
	TimestampsMs []int64  `json:"timestampsMs,omitempty"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	DurationMs   int64    `json:"durationMs"`
}

// HasXAuthCookieString checks whether a raw HTTP Cookie header string contains both auth_token and ct0.
func HasXAuthCookieString(cookieHeader string) bool {
	var hasAuth, hasCt0 bool
	for _, part := range strings.Split(cookieHeader, ";") {
		kv := strings.TrimSpace(part)
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "auth_token" && v != "" {
			hasAuth = true
		}
		if k == "ct0" && v != "" {
			hasCt0 = true
		}
	}
	return hasAuth && hasCt0
}
