package twitter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var validHandleRE = regexp.MustCompile(`^(?:id:\d{1,22}|[A-Za-z0-9_]{1,30})$`)

// ParseAccountHandle normalizes a user handle or profile URL (e.g. "@SpaceX", "SpaceX",
// "https://x.com/SpaceX/media", "id:34743251") into a clean handle suitable for FxTwitter v2.
func ParseAccountHandle(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("请输入 X / Twitter 用户名或主页链接")
	}

	if strings.HasPrefix(strings.ToLower(s), "id:") {
		if validHandleRE.MatchString(s) {
			return "id:" + s[3:], nil
		}
		return "", fmt.Errorf("无效的用户 ID: %s", raw)
	}

	// Handle profile URLs with or without scheme.
	if strings.Contains(s, "/") {
		cand := s
		if !strings.Contains(cand, "://") {
			cand = "https://" + cand
		}
		u, err := url.Parse(cand)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("无法识别的主页链接: %s", raw)
		}
		host := strings.ToLower(u.Hostname())
		if !isSupportedHost(host) {
			return "", fmt.Errorf("不支持的域名 %q", host)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 0 || parts[0] == "" {
			return "", fmt.Errorf("链接中未找到用户名: %s", raw)
		}
		handle := strings.TrimPrefix(parts[0], "@")
		if handle == "i" || handle == "home" || handle == "explore" || handle == "search" {
			return "", fmt.Errorf("请提供具体账号主页（例如 @SpaceX 或 x.com/SpaceX）")
		}
		if !validHandleRE.MatchString(handle) {
			return "", fmt.Errorf("无效的用户名: %s", handle)
		}
		return handle, nil
	}

	handle := strings.TrimPrefix(s, "@")
	if !validHandleRE.MatchString(handle) {
		return "", fmt.Errorf("无效的用户名 %q（仅允许字母、数字、下划线或 id:数字）", raw)
	}
	return handle, nil
}

type fxV2ProfileResp struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	User    *fxV2Author `json:"user"`
}

type fxV2Verification struct {
	Verified bool   `json:"verified"`
	Type     string `json:"type"`
}

type fxV2Author struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	ScreenName   string            `json:"screen_name"`
	AvatarURL    string            `json:"avatar_url"`
	BannerURL    string            `json:"banner_url"`
	Description  string            `json:"description"`
	Followers    int64             `json:"followers"`
	Following    int64             `json:"following"`
	MediaCount   int64             `json:"media_count"`
	Statuses     int64             `json:"statuses"`
	Tweets       int64             `json:"tweets"`
	Protected    bool              `json:"protected"`
	Verification *fxV2Verification `json:"verification"`
}

type fxV2Cursor struct {
	Top    string `json:"top"`
	Bottom string `json:"bottom"`
}

type fxV2Status struct {
	Type             string      `json:"type"`
	ID               string      `json:"id"`
	URL              string      `json:"url"`
	Text             string      `json:"text"`
	CreatedAt        string      `json:"created_at"`
	CreatedTimestamp int64       `json:"created_timestamp"`
	Likes            int64       `json:"likes"`
	Reposts          int64       `json:"reposts"`
	Retweets         int64       `json:"retweets"`
	Views            *int64      `json:"views"`
	Author           fxV2Author  `json:"author"`
	Media            *fxMedia    `json:"media"`
	Quote            *fxV2Status `json:"quote"`
}

type fxV2TimelineResp struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Cursor  *fxV2Cursor     `json:"cursor"`
	Results json.RawMessage `json:"results"`
}

// FetchAccountProfile retrieves profile metadata for handle via FxTwitter v2.
func (r *Resolver) FetchAccountProfile(ctx context.Context, rawHandle string) (*AccountProfile, error) {
	handle, err := ParseAccountHandle(rawHandle)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(r.fxBaseURL, "/")
	endpoint := fmt.Sprintf("%s/2/profile/%s", base, url.PathEscape(handle))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", r.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取账号资料失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取账号资料失败: %w", err)
	}

	var parsed fxV2ProfileResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析账号资料失败 (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || (parsed.Code != 0 && parsed.Code != 200) {
		code := parsed.Code
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, mapAPIStatusError("FxTwitter", code, parsed.Message)
	}
	if parsed.User == nil {
		return nil, fmt.Errorf("未找到账号 @%s", handle)
	}
	return convertFxV2Profile(parsed.User), nil
}

const statusesCursorPrefix = "statuses|"

// FetchAccountMedia fetches one paginated batch of media posts for rawHandle via FxTwitter v2.
// Pass cursor == "" for the first page; pass page.NextCursor to load older posts.
func (r *Resolver) FetchAccountMedia(ctx context.Context, rawHandle, cursor string, count int) (*AccountMediaPage, error) {
	handle, err := ParseAccountHandle(rawHandle)
	if err != nil {
		return nil, err
	}
	if count <= 0 {
		count = 80
	} else if count > 100 {
		count = 100
	}

	var profile *AccountProfile
	if cursor == "" {
		// Fetch profile metadata on first page (best-effort; timeline items also carry author).
		if p, perr := r.FetchAccountProfile(ctx, handle); perr == nil {
			profile = p
			if profile.Protected {
				return nil, fmt.Errorf("账号 @%s 为私密账号，无法免登录抓取媒体", profile.ScreenName)
			}
		}
	}

	tab := "media"
	rawCursor := strings.TrimSpace(cursor)
	if strings.HasPrefix(rawCursor, statusesCursorPrefix) {
		tab = "statuses"
		rawCursor = strings.TrimPrefix(rawCursor, statusesCursorPrefix)
	}

	page, err := r.fetchFxV2TimelineWithRetry(ctx, handle, tab, rawCursor, count)
	if (err != nil || len(page.Tweets) == 0) && tab == "media" && rawCursor == "" {
		// Fallback to /statuses on first page if /media fails or yields no posts.
		if fb, fbErr := r.fetchFxV2TimelineWithRetry(ctx, handle, "statuses", "", count); fbErr == nil && (err != nil || len(fb.Tweets) > 0) {
			page = fb
			tab = "statuses"
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}
	if tab == "statuses" && page.NextCursor != "" {
		page.NextCursor = statusesCursorPrefix + page.NextCursor
	}

	if profile == nil && len(page.Tweets) > 0 {
		a := page.Tweets[0].Author
		profile = &AccountProfile{
			Name:       a.Name,
			ScreenName: a.ScreenName,
			AvatarURL:  a.AvatarURL,
		}
	}
	page.Profile = profile
	return page, nil
}

func (r *Resolver) fetchFxV2TimelineWithRetry(ctx context.Context, handle, tab, cursor string, count int) (*AccountMediaPage, error) {
	page, err := r.fetchFxV2Timeline(ctx, handle, tab, cursor, count)
	if err == nil || ctx.Err() != nil {
		return page, err
	}
	// Retry once on transient FxTwitter upstream glitches (e.g. rotated guest token 404/500).
	return r.fetchFxV2Timeline(ctx, handle, tab, cursor, count)
}

func (r *Resolver) fetchFxV2Timeline(ctx context.Context, handle, tab, cursor string, count int) (*AccountMediaPage, error) {
	base := strings.TrimRight(r.fxBaseURL, "/")
	u, err := url.Parse(fmt.Sprintf("%s/2/profile/%s/%s", base, url.PathEscape(handle), tab))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("count", strconv.Itoa(count))
	if strings.TrimSpace(cursor) != "" {
		q.Set("cursor", strings.TrimSpace(cursor))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", r.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("抓取账号媒体失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取账号媒体响应失败: %w", err)
	}

	var parsed fxV2TimelineResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("账号媒体响应 JSON 无效 (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || (parsed.Code != 0 && parsed.Code != 200) {
		code := parsed.Code
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, mapAPIStatusError("FxTwitter", code, parsed.Message)
	}

	tweets := parseFxV2TimelineResults(parsed.Results)
	nextCursor := ""
	if parsed.Cursor != nil && parsed.Cursor.Bottom != "" && parsed.Cursor.Bottom != cursor {
		nextCursor = parsed.Cursor.Bottom
	}

	return &AccountMediaPage{
		Tweets:     tweets,
		NextCursor: nextCursor,
	}, nil
}

// parseFxV2TimelineResults handles both flat status arrays and thread/grouped entries returned by FxTwitter v2.
func parseFxV2TimelineResults(raw json.RawMessage) []*Tweet {
	if len(raw) == 0 {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}

	seen := make(map[string]bool, len(items))
	out := make([]*Tweet, 0, len(items))

	appendStatus := func(st *fxV2Status) {
		if st == nil || st.ID == "" || seen[st.ID] {
			return
		}
		tw := convertFxV2Status(st, "FxTwitter")
		if tw == nil || len(tw.AllMedia(true)) == 0 {
			return
		}
		seen[st.ID] = true
		out = append(out, tw)
	}

	for _, elem := range items {
		var probe struct {
			Type     string        `json:"type"`
			Status   *fxV2Status   `json:"status"`
			Statuses []*fxV2Status `json:"statuses"`
			Items    []*fxV2Status `json:"items"`
		}
		if err := json.Unmarshal(elem, &probe); err != nil {
			continue
		}
		if probe.Status != nil {
			appendStatus(probe.Status)
		}
		for _, s := range probe.Statuses {
			appendStatus(s)
		}
		for _, s := range probe.Items {
			appendStatus(s)
		}

		// Most /2/profile/{handle}/media results are direct status objects.
		var direct fxV2Status
		if err := json.Unmarshal(elem, &direct); err == nil && direct.ID != "" {
			appendStatus(&direct)
		}
	}
	return out
}

func convertFxV2Status(src *fxV2Status, source string) *Tweet {
	if src == nil {
		return nil
	}
	reposts := src.Reposts
	if reposts == 0 {
		reposts = src.Retweets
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
		Reposts:          reposts,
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
		t.QuotedTweet = convertFxV2Status(src.Quote, source)
	}
	return t
}

func convertFxV2Profile(src *fxV2Author) *AccountProfile {
	if src == nil {
		return nil
	}
	statuses := src.Statuses
	if statuses == 0 {
		statuses = src.Tweets
	}
	verified := src.Verification != nil && src.Verification.Verified
	return &AccountProfile{
		ID:          src.ID,
		Name:        src.Name,
		ScreenName:  src.ScreenName,
		AvatarURL:   upgradeAvatarURL(src.AvatarURL),
		BannerURL:   src.BannerURL,
		Description: strings.TrimSpace(src.Description),
		Followers:   src.Followers,
		Following:   src.Following,
		MediaCount:  src.MediaCount,
		Statuses:    statuses,
		Verified:    verified,
		Protected:   src.Protected,
	}
}

func upgradeAvatarURL(u string) string {
	return strings.Replace(u, "_normal.", "_200x200.", 1)
}
