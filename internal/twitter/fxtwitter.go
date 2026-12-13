package twitter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type fxResponse struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
}

type fxTweet struct {
	ID               string   `json:"id"`
	URL              string   `json:"url"`
	Text             string   `json:"text"`
	CreatedAt        string   `json:"created_at"`
	CreatedTimestamp int64    `json:"created_timestamp"`
	Likes            int64    `json:"likes"`
	Retweets         int64    `json:"retweets"`
	Views            *int64   `json:"views"`
	Author           fxAuthor `json:"author"`
	Media            *fxMedia `json:"media"`
	Quote            *fxTweet `json:"quote"`
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
	AvatarURL  string `json:"avatar_url"`
}

type fxMedia struct {
	All    []fxMediaItem `json:"all"`
	Videos []fxMediaItem `json:"videos"`
	Photos []fxMediaItem `json:"photos"`
}

type fxMediaItem struct {
	ID           string      `json:"id"`
	Type         string      `json:"type"`
	URL          string      `json:"url"`
	ThumbnailURL string      `json:"thumbnail_url"`
	Width        int         `json:"width"`
	Height       int         `json:"height"`
	Duration     float64     `json:"duration"`
	Format       string      `json:"format"`
	FileSize     int64       `json:"filesize"`
	Formats      []fxFormat  `json:"formats"`
	Variants     []fxVariant `json:"variants"`
}

type fxFormat struct {
	URL       string `json:"url"`
	Container string `json:"container"`
	Codec     string `json:"codec"`
	Bitrate   int64  `json:"bitrate"`
	Size      int64  `json:"size"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
}

type fxVariant struct {
	URL         string `json:"url"`
	Bitrate     int64  `json:"bitrate"`
	ContentType string `json:"content_type"`
}

func (r *Resolver) fetchFxTwitter(ctx context.Context, ref TweetRef) (*Tweet, error) {
	base := strings.TrimRight(r.fxBaseURL, "/")
	user := ref.ScreenName
	if user == "" {
		user = "i"
	}
	endpoint := fmt.Sprintf("%s/%s/status/%s", base, url.PathEscape(user), url.PathEscape(ref.TweetID))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", r.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("FxTwitter 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 FxTwitter 响应失败: %w", err)
	}

	var parsed fxResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("FxTwitter 返回无效 JSON (HTTP %d): %w", resp.StatusCode, err)
	}

	if resp.StatusCode != http.StatusOK || (parsed.Code != 0 && parsed.Code != 200) {
		code := parsed.Code
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, mapAPIStatusError("FxTwitter", code, parsed.Message)
	}
	if parsed.Tweet == nil {
		return nil, fmt.Errorf("FxTwitter 未返回推文数据")
	}

	return convertFxTweet(parsed.Tweet, "FxTwitter"), nil
}

func convertFxTweet(src *fxTweet, source string) *Tweet {
	if src == nil {
		return nil
	}
	var views int64
	if src.Views != nil {
		views = *src.Views
	}
	t := &Tweet{
		ID:               src.ID,
		URL:              src.URL,
		Source:           source,
		Text:             strings.TrimSpace(src.Text),
		CreatedAt:        src.CreatedAt,
		CreatedTimestamp: src.CreatedTimestamp,
		Likes:            src.Likes,
		Reposts:          src.Retweets,
		Views:            views,
		Author: Author{
			Name:       src.Author.Name,
			ScreenName: src.Author.ScreenName,
			AvatarURL:  upgradeAvatarURL(src.Author.AvatarURL),
		},
	}
	if t.URL == "" && t.ID != "" {
		handle := t.Author.ScreenName
		if handle == "" {
			handle = "i"
		}
		t.URL = fmt.Sprintf("https://x.com/%s/status/%s", handle, t.ID)
	}

	if src.Media != nil {
		items := src.Media.All
		if len(items) == 0 {
			items = make([]fxMediaItem, 0, len(src.Media.Videos)+len(src.Media.Photos))
			items = append(items, src.Media.Videos...)
			items = append(items, src.Media.Photos...)
		}
		idx := 0
		for _, m := range items {
			item, ok := convertFxMediaItem(t, m, idx+1)
			if ok {
				idx++
				t.Media = append(t.Media, item)
			}
		}
	}

	if src.Quote != nil {
		t.QuotedTweet = convertFxTweet(src.Quote, source)
	}
	return t
}

func convertFxMediaItem(tweet *Tweet, m fxMediaItem, idx int) (MediaItem, bool) {
	var mType MediaType
	switch strings.ToLower(m.Type) {
	case "video":
		mType = MediaVideo
	case "gif", "animated_gif":
		mType = MediaGIF
	case "photo", "image":
		mType = MediaPhoto
	default:
		// Skip mosaic_photo or unknown non-media wrappers.
		return MediaItem{}, false
	}

	var variants []Variant
	for _, f := range m.Formats {
		variants = append(variants, Variant{
			URL:       f.URL,
			Container: f.Container,
			Codec:     f.Codec,
			Bitrate:   f.Bitrate,
			Size:      f.Size,
			Width:     f.Width,
			Height:    f.Height,
		})
	}
	for _, v := range m.Variants {
		variants = append(variants, Variant{
			URL:         v.URL,
			Bitrate:     v.Bitrate,
			ContentType: v.ContentType,
		})
	}
	if m.URL != "" {
		primaryURL := m.URL
		if mType == MediaPhoto {
			primaryURL = upgradeTwimgPhotoURL(primaryURL)
		}
		variants = append(variants, Variant{
			URL:         primaryURL,
			ContentType: m.Format,
			Width:       m.Width,
			Height:      m.Height,
			Size:        m.FileSize,
		})
	}

	normalized := normalizeAndSortVariants(mType, variants, m.Width, m.Height)
	if len(normalized) == 0 {
		return MediaItem{}, false
	}

	thumb := m.ThumbnailURL
	if thumb == "" && mType == MediaPhoto {
		thumb = m.URL
	}
	id := m.ID
	if id == "" {
		id = fmt.Sprintf("%s_%d", tweet.ID, idx)
	}

	return MediaItem{
		ID:           id,
		TweetID:      tweet.ID,
		AuthorHandle: tweet.Author.ScreenName,
		Index:        idx,
		Type:         mType,
		ThumbnailURL: thumb,
		Width:        m.Width,
		Height:       m.Height,
		DurationSec:  m.Duration,
		Variants:     normalized,
	}, true
}

// upgradeTwimgPhotoURL ensures pbs.twimg.com photo URLs request the original uncompressed image.
func upgradeTwimgPhotoURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if strings.ToLower(u.Hostname()) != "pbs.twimg.com" || !strings.Contains(u.Path, "/media/") {
		return rawURL
	}
	q := u.Query()
	q.Set("name", "orig")
	u.RawQuery = q.Encode()
	return u.String()
}
