package twitter

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MediaType classifies an extracted Twitter/X media attachment.
type MediaType string

const (
	MediaVideo MediaType = "video"
	MediaGIF   MediaType = "gif"
	MediaPhoto MediaType = "photo"
)

// DisplayLabel returns a short human-readable Chinese label for the media type.
func (t MediaType) DisplayLabel() string {
	switch t {
	case MediaVideo:
		return "视频"
	case MediaGIF:
		return "GIF"
	case MediaPhoto:
		return "图片"
	default:
		return string(t)
	}
}

// Author holds metadata about the account that posted a tweet.
type Author struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
	AvatarURL  string `json:"avatar_url,omitempty"`
}

// Variant represents a downloadable file variant (e.g. a specific resolution/bitrate MP4 or HLS stream).
type Variant struct {
	URL         string `json:"url"`
	AudioURL    string `json:"audio_url,omitempty"`
	ContentType string `json:"content_type"`
	Container   string `json:"container,omitempty"`
	Codec       string `json:"codec,omitempty"`
	Bitrate     int64  `json:"bitrate,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Size        int64  `json:"size,omitempty"`
	Label       string `json:"label"`
}

// IsHLS reports whether this variant points to an HLS (.m3u8) playlist rather than a single progressive file.
func (v Variant) IsHLS() bool {
	ct := strings.ToLower(v.ContentType)
	c := strings.ToLower(v.Container)
	return strings.Contains(ct, "mpegurl") || c == "m3u8" || strings.Contains(strings.ToLower(v.URL), ".m3u8")
}

// QualityTag returns a short filename-safe quality suffix such as "1080p" or "orig".
func (v Variant) QualityTag() string {
	shortSide := minPositive(v.Width, v.Height)
	if shortSide >= 2160 {
		return "4K"
	}
	if shortSide > 0 {
		return fmt.Sprintf("%dp", shortSide)
	}
	if v.Bitrate > 0 {
		return fmt.Sprintf("%dkbps", v.Bitrate/1000)
	}
	return "orig"
}

// MediaItem represents a single video, GIF, or photo extracted from a tweet.
type MediaItem struct {
	ID           string    `json:"id"`
	TweetID      string    `json:"tweet_id"`
	AuthorHandle string    `json:"author_handle"`
	Index        int       `json:"index"`
	Type         MediaType `json:"type"`
	ThumbnailURL string    `json:"thumbnail_url,omitempty"`
	Width        int       `json:"width,omitempty"`
	Height       int       `json:"height,omitempty"`
	DurationSec  float64   `json:"duration_sec,omitempty"`
	FromQuote    bool      `json:"from_quote,omitempty"`
	QuoteAuthor  string    `json:"quote_author,omitempty"`
	QuoteTweetID string    `json:"quote_tweet_id,omitempty"`
	Variants     []Variant `json:"variants"`
}

// BestVariant returns the highest-quality variant, or the zero Variant if none exist.
func (m MediaItem) BestVariant() Variant {
	if len(m.Variants) == 0 {
		return Variant{}
	}
	return m.Variants[0]
}

// SelectVariantByMaxHeight picks the highest variant whose shorter dimension is <= maxHeight.
// If maxHeight <= 0 or no variant is within the cap, it picks the best or smallest matching variant.
func (m MediaItem) SelectVariantByMaxHeight(maxHeight int) Variant {
	if len(m.Variants) == 0 {
		return Variant{}
	}
	if maxHeight <= 0 || m.Type != MediaVideo {
		return m.Variants[0]
	}
	for _, v := range m.Variants {
		shortSide := minPositive(v.Width, v.Height)
		if shortSide > 0 && shortSide <= maxHeight {
			return v
		}
	}
	// All variants are larger than maxHeight (or lack dimensions); pick lowest-resolution variant.
	return m.Variants[len(m.Variants)-1]
}

// BestDimensions returns the actual pixel dimensions of the highest-quality downloadable variant,
// falling back to original_info metadata only when variant dimensions are unavailable.
func (m MediaItem) BestDimensions() (int, int) {
	if len(m.Variants) > 0 && m.Variants[0].Width > 0 && m.Variants[0].Height > 0 {
		return m.Variants[0].Width, m.Variants[0].Height
	}
	return m.Width, m.Height
}

// ResolutionText returns a formatted dimension string for the best downloadable quality (e.g. "1920×1080" or "1280×720").
func (m MediaItem) ResolutionText() string {
	w, h := m.BestDimensions()
	if w > 0 && h > 0 {
		return fmt.Sprintf("%d×%d", w, h)
	}
	return ""
}

// DurationText formats the clip duration as MM:SS (or H:MM:SS for livestreams >= 1 hour),
// or empty for photos / unknown duration.
func (m MediaItem) DurationText() string {
	if m.DurationSec <= 0 {
		return ""
	}
	total := int(math.Round(m.DurationSec))
	if total < 1 {
		total = 1
	}
	if total >= 3600 {
		hrs := total / 3600
		mins := (total % 3600) / 60
		secs := total % 60
		return fmt.Sprintf("%d:%02d:%02d", hrs, mins, secs)
	}
	mins := total / 60
	secs := total % 60
	return fmt.Sprintf("%02d:%02d", mins, secs)
}

// VMAPRef holds a Twitter Amplify/Card VMAP XML playlist URL that requires a secondary fetch
// to extract direct MP4 variants.
type VMAPRef struct {
	ID           string
	URL          string
	ThumbnailURL string
	Width        int
	Height       int
	DurationSec  float64
}

// BroadcastRef holds metadata from an embedded X Broadcast / Periscope card that requires
// resolving via live_video_stream/status/{media_key} or /i/broadcasts/{id}.
type BroadcastRef struct {
	BroadcastID  string
	MediaKey     string
	Title        string
	ThumbnailURL string
	Width        int
	Height       int
}

// Tweet holds the normalized metadata and extracted media items for one X/Twitter status or broadcast.
type Tweet struct {
	ID                  string         `json:"id"`
	URL                 string         `json:"url"`
	Source              string         `json:"source"`
	Author              Author         `json:"author"`
	Text                string         `json:"text"`
	CreatedAt           string         `json:"created_at,omitempty"`
	CreatedTimestamp    int64          `json:"created_timestamp,omitempty"`
	Likes               int64          `json:"likes,omitempty"`
	Reposts             int64          `json:"reposts,omitempty"`
	Views               int64          `json:"views,omitempty"`
	Media               []MediaItem    `json:"media"`
	QuotedTweet         *Tweet         `json:"quoted_tweet,omitempty"`
	PendingVMAPs        []VMAPRef      `json:"-"`
	PendingBroadcasts   []BroadcastRef `json:"-"`
	ReferencedTweetRefs []TweetRef     `json:"-"`
}

// AccountProfile holds summary metadata for an X/Twitter account.
type AccountProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ScreenName  string `json:"screen_name"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	BannerURL   string `json:"banner_url,omitempty"`
	Description string `json:"description,omitempty"`
	Followers   int64  `json:"followers,omitempty"`
	Following   int64  `json:"following,omitempty"`
	MediaCount  int64  `json:"media_count,omitempty"`
	Statuses    int64  `json:"statuses,omitempty"`
	Verified    bool   `json:"verified,omitempty"`
	Protected   bool   `json:"protected,omitempty"`
}

// AccountMediaPage holds one page of media-bearing tweets fetched from an account timeline.
type AccountMediaPage struct {
	Profile    *AccountProfile
	Tweets     []*Tweet
	NextCursor string
}

// FormatCount formats large engagement counts concisely (e.g. 1.4万 / 240万).
func FormatCount(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 100_000_000 {
		return fmt.Sprintf("%.1f亿", float64(n)/1e8)
	}
	if n >= 10_000 {
		return fmt.Sprintf("%.1f万", float64(n)/1e4)
	}
	return strconv.FormatInt(n, 10)
}

// AllMedia returns the tweet's own media items plus optionally those from its quoted tweet.
func (t *Tweet) AllMedia(includeQuote bool) []MediaItem {
	if t == nil {
		return nil
	}
	out := make([]MediaItem, 0, len(t.Media)+4)
	out = append(out, t.Media...)
	if includeQuote && t.QuotedTweet != nil {
		for _, qm := range t.QuotedTweet.Media {
			qm.FromQuote = true
			qm.QuoteAuthor = t.QuotedTweet.Author.ScreenName
			qm.QuoteTweetID = t.QuotedTweet.ID
			out = append(out, qm)
		}
	}
	return out
}

var urlResolutionRE = regexp.MustCompile(`/(\d{2,4})x(\d{2,4})/`)

// parseResolutionFromURL extracts WxH dimensions encoded in video.twimg.com URLs.
func parseResolutionFromURL(rawURL string) (int, int) {
	m := urlResolutionRE.FindStringSubmatch(rawURL)
	if len(m) != 3 {
		return 0, 0
	}
	w, err1 := strconv.Atoi(m[1])
	h, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return w, h
}

func minPositive(a, b int) int {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

// formatVariantLabel constructs a concise, informative UI label for a video/GIF/photo variant.
func formatVariantLabel(mediaType MediaType, v Variant) string {
	switch mediaType {
	case MediaGIF:
		if v.Width > 0 && v.Height > 0 {
			return fmt.Sprintf("原画 MP4 (%d×%d)", v.Width, v.Height)
		}
		return "原画 MP4"
	case MediaPhoto:
		if v.Width > 0 && v.Height > 0 {
			return fmt.Sprintf("原图 (%d×%d)", v.Width, v.Height)
		}
		return "原图"
	}

	var parts []string
	shortSide := minPositive(v.Width, v.Height)
	if shortSide >= 2160 {
		parts = append(parts, fmt.Sprintf("4K (%d×%d)", v.Width, v.Height))
	} else if v.Width > 0 && v.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dp (%d×%d)", shortSide, v.Width, v.Height))
	} else if v.IsHLS() {
		parts = append(parts, "HLS 直播回放")
	} else {
		parts = append(parts, "MP4")
	}

	if v.Bitrate > 0 {
		mbps := float64(v.Bitrate) / 1_000_000.0
		if mbps >= 1.0 {
			parts = append(parts, fmt.Sprintf("%.1f Mbps", mbps))
		} else {
			parts = append(parts, fmt.Sprintf("%d kbps", v.Bitrate/1000))
		}
	}
	if v.IsHLS() && (v.Width > 0 || v.Bitrate > 0) {
		parts = append(parts, "HLS")
	}
	if v.Size > 0 {
		parts = append(parts, FormatBytes(v.Size))
	}
	return strings.Join(parts, " · ")
}

// normalizeAndSortVariants deduplicates variants, filters out HLS playlists when direct MP4/WebM
// streams exist, fills missing dimensions from URLs, computes labels, and sorts highest quality first.
func normalizeAndSortVariants(mediaType MediaType, raw []Variant, fallbackW, fallbackH int) []Variant {
	direct := make([]Variant, 0, len(raw))
	hls := make([]Variant, 0, 1)

	for _, v := range raw {
		v.URL = strings.TrimSpace(v.URL)
		if v.URL == "" {
			continue
		}
		ct := strings.ToLower(v.ContentType)
		container := strings.ToLower(v.Container)
		isHLS := strings.Contains(ct, "mpegurl") || container == "m3u8" || strings.Contains(strings.ToLower(v.URL), ".m3u8")
		if v.Width == 0 || v.Height == 0 {
			if w, h := parseResolutionFromURL(v.URL); w > 0 && h > 0 {
				v.Width, v.Height = w, h
			}
		}
		if v.Container == "" {
			switch {
			case isHLS:
				v.Container = "m3u8"
			case strings.Contains(ct, "webm") || strings.Contains(strings.ToLower(v.URL), ".webm"):
				v.Container = "webm"
			case mediaType == MediaPhoto:
				v.Container = photoExtFromURL(v.URL)
			default:
				v.Container = "mp4"
			}
		}
		if v.ContentType == "" {
			switch v.Container {
			case "m3u8":
				v.ContentType = "application/x-mpegURL"
			case "webm":
				v.ContentType = "video/webm"
			case "jpg", "jpeg":
				v.ContentType = "image/jpeg"
			case "png":
				v.ContentType = "image/png"
			case "webp":
				v.ContentType = "image/webp"
			default:
				v.ContentType = "video/mp4"
			}
		}
		if isHLS {
			hls = append(hls, v)
		} else {
			direct = append(direct, v)
		}
	}

	selected := direct
	if len(selected) == 0 {
		selected = hls
	}
	if len(selected) == 0 {
		return nil
	}

	// Deduplicate by base URL path, keeping the entry with richer metadata (bitrate/dimensions/query).
	byKey := make(map[string]Variant, len(selected))
	order := make([]string, 0, len(selected))
	for _, v := range selected {
		key := canonicalVariantKey(v.URL)
		existing, ok := byKey[key]
		if !ok {
			byKey[key] = v
			order = append(order, key)
			continue
		}
		if variantRichness(v) > variantRichness(existing) {
			if v.Bitrate == 0 {
				v.Bitrate = existing.Bitrate
			}
			if v.Width == 0 {
				v.Width = existing.Width
			}
			if v.Height == 0 {
				v.Height = existing.Height
			}
			if v.Size == 0 {
				v.Size = existing.Size
			}
			if v.AudioURL == "" {
				v.AudioURL = existing.AudioURL
			}
			byKey[key] = v
		}
	}

	out := make([]Variant, 0, len(order))
	for _, k := range order {
		v := byKey[k]
		if len(order) == 1 && (v.Width == 0 || v.Height == 0) && fallbackW > 0 && fallbackH > 0 {
			v.Width, v.Height = fallbackW, fallbackH
		}
		v.Label = formatVariantLabel(mediaType, v)
		out = append(out, v)
	}

	sort.SliceStable(out, func(i, j int) bool {
		areaI := out[i].Width * out[i].Height
		areaJ := out[j].Width * out[j].Height
		if areaI != areaJ {
			return areaI > areaJ
		}
		hevcI := strings.Contains(strings.ToLower(out[i].URL), "/hevc/")
		hevcJ := strings.Contains(strings.ToLower(out[j].URL), "/hevc/")
		if hevcI != hevcJ {
			return !hevcI
		}
		if out[i].Bitrate != out[j].Bitrate {
			return out[i].Bitrate > out[j].Bitrate
		}
		return out[i].Size > out[j].Size
	})

	// Ensure unique labels when two variants have identical display text.
	seenLabel := make(map[string]int, len(out))
	for i := range out {
		lbl := out[i].Label
		seenLabel[lbl]++
		if seenLabel[lbl] > 1 {
			out[i].Label = fmt.Sprintf("%s #%d", lbl, seenLabel[lbl])
		}
	}
	return out
}

func canonicalVariantKey(rawURL string) string {
	if idx := strings.IndexByte(rawURL, '?'); idx > 0 {
		return rawURL[:idx]
	}
	return rawURL
}

func variantRichness(v Variant) int {
	score := 0
	if v.Bitrate > 0 {
		score += 4
	}
	if v.Width > 0 && v.Height > 0 {
		score += 2
	}
	if v.Size > 0 {
		score += 2
	}
	if strings.Contains(v.URL, "?") {
		score += 1
	}
	return score
}

func photoExtFromURL(rawURL string) string {
	lower := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lower, "format=png") || strings.HasSuffix(canonicalVariantKey(lower), ".png"):
		return "png"
	case strings.Contains(lower, "format=webp") || strings.HasSuffix(canonicalVariantKey(lower), ".webp"):
		return "webp"
	default:
		return "jpg"
	}
}

// FormatBytes formats a byte count into a human-readable string (e.g. "12.4 MB").
func FormatBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	const (
		kb = 1024.0
		mb = 1024.0 * kb
		gb = 1024.0 * mb
	)
	f := float64(n)
	switch {
	case f >= gb:
		return fmt.Sprintf("%.2f GB", f/gb)
	case f >= mb:
		return fmt.Sprintf("%.1f MB", f/mb)
	case f >= kb:
		return fmt.Sprintf("%.0f KB", f/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
