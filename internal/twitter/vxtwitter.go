package twitter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type vxTweet struct {
	TweetID        string    `json:"tweetID"`
	TweetURL       string    `json:"tweetURL"`
	Text           string    `json:"text"`
	Date           string    `json:"date"`
	UserName       string    `json:"user_name"`
	UserScreenName string    `json:"user_screen_name"`
	UserProfileImg string    `json:"user_profile_image_url"`
	MediaExtended  []vxMedia `json:"media_extended"`
	QRT            *vxTweet  `json:"qrt"`
}

type vxMedia struct {
	IDStr          string  `json:"id_str"`
	Type           string  `json:"type"`
	URL            string  `json:"url"`
	ThumbnailURL   string  `json:"thumbnail_url"`
	DurationMillis float64 `json:"duration_millis"`
	Size           vxSize  `json:"size"`
}

type vxSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (r *Resolver) fetchVxTwitter(ctx context.Context, ref TweetRef) (*Tweet, error) {
	base := strings.TrimRight(r.vxBaseURL, "/")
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
		return nil, fmt.Errorf("vxTwitter 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 vxTwitter 响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, mapAPIStatusError("vxTwitter", resp.StatusCode, "")
	}

	// vxTwitter may return an HTML error page with HTTP 200 for missing or protected posts.
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("vxTwitter 未返回有效 JSON（推文可能不存在或为私密账号）")
	}

	var parsed vxTweet
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return nil, fmt.Errorf("解析 vxTwitter 响应失败: %w", err)
	}
	if parsed.TweetID == "" {
		return nil, fmt.Errorf("vxTwitter 响应中缺少 tweetID")
	}

	return convertVxTweet(&parsed, "vxTwitter"), nil
}

func convertVxTweet(src *vxTweet, source string) *Tweet {
	if src == nil {
		return nil
	}
	t := &Tweet{
		ID:        src.TweetID,
		URL:       src.TweetURL,
		Source:    source,
		Text:      strings.TrimSpace(src.Text),
		CreatedAt: src.Date,
		Author: Author{
			Name:       src.UserName,
			ScreenName: src.UserScreenName,
			AvatarURL:  src.UserProfileImg,
		},
	}
	if t.URL == "" && t.ID != "" {
		handle := t.Author.ScreenName
		if handle == "" {
			handle = "i"
		}
		t.URL = fmt.Sprintf("https://x.com/%s/status/%s", handle, t.ID)
	}

	idx := 0
	for _, m := range src.MediaExtended {
		var mType MediaType
		switch strings.ToLower(m.Type) {
		case "video":
			mType = MediaVideo
		case "gif", "animated_gif":
			mType = MediaGIF
		case "image", "photo":
			mType = MediaPhoto
		default:
			continue
		}
		mediaURL := m.URL
		if mType == MediaPhoto {
			mediaURL = upgradeTwimgPhotoURL(mediaURL)
		}
		variants := normalizeAndSortVariants(mType, []Variant{{
			URL:    mediaURL,
			Width:  m.Size.Width,
			Height: m.Size.Height,
		}}, m.Size.Width, m.Size.Height)
		if len(variants) == 0 {
			continue
		}
		idx++
		id := m.IDStr
		if id == "" {
			id = fmt.Sprintf("%s_%d", t.ID, idx)
		}
		thumb := m.ThumbnailURL
		if thumb == "" && mType == MediaPhoto {
			thumb = m.URL
		}
		t.Media = append(t.Media, MediaItem{
			ID:           id,
			TweetID:      t.ID,
			AuthorHandle: t.Author.ScreenName,
			Index:        idx,
			Type:         mType,
			ThumbnailURL: thumb,
			Width:        m.Size.Width,
			Height:       m.Size.Height,
			DurationSec:  m.DurationMillis / 1000.0,
			Variants:     variants,
		})
	}

	if src.QRT != nil && src.QRT.TweetID != "" {
		t.QuotedTweet = convertVxTweet(src.QRT, source)
	}
	return t
}
