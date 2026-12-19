package twitter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type syndicationTweet struct {
	TypeName     string               `json:"__typename"`
	IDStr        string               `json:"id_str"`
	Text         string               `json:"text"`
	CreatedAt    string               `json:"created_at"`
	User         syndicationUser      `json:"user"`
	MediaDetails []syndicationMedia   `json:"mediaDetails"`
	Video        *syndicationTopVideo `json:"video"`
	QuotedTweet  *syndicationTweet    `json:"quoted_tweet"`
}

type syndicationTopVideo struct {
	Poster     string               `json:"poster"`
	DurationMs float64              `json:"durationMs"`
	Variants   []syndicationVariant `json:"variants"`
}

type syndicationUser struct {
	Name            string `json:"name"`
	ScreenName      string `json:"screen_name"`
	ProfileImageURL string `json:"profile_image_url_https"`
}

type syndicationMedia struct {
	IDStr         string                `json:"id_str"`
	Type          string                `json:"type"`
	MediaURLHTTPS string                `json:"media_url_https"`
	OriginalInfo  syndicationOrigInfo   `json:"original_info"`
	VideoInfo     *syndicationVideoInfo `json:"video_info"`
}

type syndicationOrigInfo struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type syndicationVideoInfo struct {
	DurationMillis float64              `json:"duration_millis"`
	Variants       []syndicationVariant `json:"variants"`
}

type syndicationVariant struct {
	Bitrate     int64  `json:"bitrate"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
}

// SyndicationToken calculates the token required by cdn.syndication.twimg.com/tweet-result.
// It reproduces JS: ((Number(id) / 1e15) * Math.PI).toString(36).replace(/(0+|\.)/g, ”)
func SyndicationToken(tweetID string) string {
	idFloat, err := strconv.ParseFloat(strings.TrimSpace(tweetID), 64)
	if err != nil || idFloat <= 0 {
		return "0"
	}
	val := (idFloat / 1e15) * math.Pi
	base36 := floatToBase36(val)
	var b strings.Builder
	b.Grow(len(base36))
	for i := 0; i < len(base36); i++ {
		ch := base36[i]
		if ch != '0' && ch != '.' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "1"
	}
	return b.String()
}

// floatToBase36 formats a positive float64 in base 36 using shortest-roundtrip-style ULP bounds,
// matching ECMAScript Number.prototype.toString(36) for typical syndication token values.
func floatToBase36(x float64) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	if x <= 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return "0"
	}

	intPart := math.Floor(x)
	frac := x - intPart

	var b strings.Builder
	b.WriteString(strconv.FormatUint(uint64(intPart), 36))
	if frac == 0 {
		return b.String()
	}

	b.WriteByte('.')
	// Determine half-ULP tolerance so we stop emitting digits once we uniquely identify x.
	delta := math.Max(math.Nextafter(x, math.Inf(1))-x, x-math.Nextafter(x, math.Inf(-1))) / 2
	if delta == 0 {
		delta = math.SmallestNonzeroFloat64
	}

	for i := 0; i < 16 && frac > 0; i++ {
		frac *= 36
		delta *= 36
		d := int(math.Floor(frac))
		rem := frac - float64(d)
		if rem < delta {
			if d > 0 {
				b.WriteByte(digits[d])
			}
			break
		}
		if 1-rem < delta {
			d++
			if d < 36 {
				b.WriteByte(digits[d])
			}
			break
		}
		b.WriteByte(digits[d])
		frac = rem
	}
	return b.String()
}

func (r *Resolver) fetchSyndication(ctx context.Context, ref TweetRef) (*Tweet, error) {
	base := strings.TrimRight(r.syndicationBaseURL, "/")
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("id", ref.TweetID)
	q.Set("token", SyndicationToken(ref.TweetID))
	q.Set("lang", "en")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MyGoTwitterDownloader/1.0)")
	req.Header.Set("Accept", "application/json")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Syndication API 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 Syndication 响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, mapAPIStatusError("Syndication", resp.StatusCode, "")
	}

	var parsed syndicationTweet
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("Syndication 返回无效 JSON: %w", err)
	}
	if parsed.TypeName == "TweetTombstone" || parsed.IDStr == "" {
		return nil, fmt.Errorf("推文不可用（可能已被删除、设为私密或受限）")
	}

	return convertSyndicationTweet(&parsed, "Syndication"), nil
}

func convertSyndicationTweet(src *syndicationTweet, source string) *Tweet {
	if src == nil {
		return nil
	}
	handle := src.User.ScreenName
	if handle == "" {
		handle = "i"
	}
	t := &Tweet{
		ID:        src.IDStr,
		URL:       fmt.Sprintf("https://x.com/%s/status/%s", handle, src.IDStr),
		Source:    source,
		Text:      strings.TrimSpace(src.Text),
		CreatedAt: src.CreatedAt,
		Author: Author{
			Name:       src.User.Name,
			ScreenName: src.User.ScreenName,
			AvatarURL:  src.User.ProfileImageURL,
		},
	}

	idx := 0
	for _, m := range src.MediaDetails {
		var mType MediaType
		switch strings.ToLower(m.Type) {
		case "video":
			mType = MediaVideo
		case "animated_gif", "gif":
			mType = MediaGIF
		case "photo":
			mType = MediaPhoto
		default:
			continue
		}

		var rawVariants []Variant
		var durSec float64
		if m.VideoInfo != nil {
			durSec = m.VideoInfo.DurationMillis / 1000.0
			for _, v := range m.VideoInfo.Variants {
				rawVariants = append(rawVariants, Variant{
					URL:         v.URL,
					Bitrate:     v.Bitrate,
					ContentType: v.ContentType,
				})
			}
		} else if mType == MediaPhoto && m.MediaURLHTTPS != "" {
			rawVariants = append(rawVariants, Variant{
				URL:    upgradeTwimgPhotoURL(m.MediaURLHTTPS),
				Width:  m.OriginalInfo.Width,
				Height: m.OriginalInfo.Height,
			})
		}

		variants := normalizeAndSortVariants(mType, rawVariants, m.OriginalInfo.Width, m.OriginalInfo.Height)
		if len(variants) == 0 {
			continue
		}
		idx++
		id := m.IDStr
		if id == "" {
			id = fmt.Sprintf("%s_%d", t.ID, idx)
		}
		t.Media = append(t.Media, MediaItem{
			ID:           id,
			TweetID:      t.ID,
			AuthorHandle: t.Author.ScreenName,
			Index:        idx,
			Type:         mType,
			ThumbnailURL: m.MediaURLHTTPS,
			Width:        m.OriginalInfo.Width,
			Height:       m.OriginalInfo.Height,
			DurationSec:  durSec,
			Variants:     variants,
		})
	}

	if len(t.Media) == 0 && src.Video != nil && len(src.Video.Variants) > 0 {
		rawVars := make([]Variant, 0, len(src.Video.Variants))
		for _, v := range src.Video.Variants {
			rawVars = append(rawVars, Variant{
				URL:         v.URL,
				Bitrate:     v.Bitrate,
				ContentType: v.ContentType,
			})
		}
		variants := normalizeAndSortVariants(MediaVideo, rawVars, 0, 0)
		if len(variants) > 0 {
			idx++
			t.Media = append(t.Media, MediaItem{
				ID:           fmt.Sprintf("%s_%d", t.ID, idx),
				TweetID:      t.ID,
				AuthorHandle: t.Author.ScreenName,
				Index:        idx,
				Type:         MediaVideo,
				ThumbnailURL: src.Video.Poster,
				Width:        variants[0].Width,
				Height:       variants[0].Height,
				DurationSec:  src.Video.DurationMs / 1000.0,
				Variants:     variants,
			})
		}
	}

	if src.QuotedTweet != nil && src.QuotedTweet.IDStr != "" {
		t.QuotedTweet = convertSyndicationTweet(src.QuotedTweet, source)
	}
	return t
}
