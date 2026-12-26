package twitter

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultPeriscopePublicBase = "https://proxsee.pscp.tv"

// BroadcastInfo holds normalized metadata parsed from X's BroadcastQuery GraphQL response
// or Periscope's accessVideoPublic API.
type BroadcastInfo struct {
	BroadcastID        string
	MediaKey           string
	Title              string
	State              string
	AvailableForReplay bool
	Author             Author
	ThumbnailURL       string
	Width              int
	Height             int
	DurationSec        float64
	CreatedAt          string
	CreatedTimestamp   int64
	PlaybackURL        string
}

// ParseBroadcastQueryJSON extracts BroadcastInfo from X's GraphQL BroadcastQuery response
// (handling data.broadcast, data.broadcast.broadcast_results.result, and data.broadcasts shapes).
func ParseBroadcastQueryJSON(body []byte, fallbackID string) (*BroadcastInfo, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("BroadcastQuery 响应为空")
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("解析 BroadcastQuery 失败: %w", err)
	}
	bObj := findBroadcastObject(root)
	if bObj == nil {
		return nil, fmt.Errorf("响应中未包含直播元数据")
	}
	return parseBroadcastMap(bObj, fallbackID), nil
}

func findBroadcastObject(root map[string]any) map[string]any {
	data, _ := root["data"].(map[string]any)
	if data == nil {
		data = root
	}
	for _, key := range []string{"broadcast", "broadcast_results", "live_event"} {
		if m, ok := data[key].(map[string]any); ok && len(m) > 0 {
			if inner := unwrapBroadcastNode(m); inner != nil {
				return inner
			}
		}
	}
	if list, ok := data["broadcasts"].([]any); ok {
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				if inner := unwrapBroadcastNode(m); inner != nil {
					return inner
				}
			}
		}
	}
	if looksLikeBroadcastMap(data) {
		return data
	}
	return nil
}

func unwrapBroadcastNode(m map[string]any) map[string]any {
	for _, nested := range []string{"broadcast_results", "result", "broadcast"} {
		if sub, ok := m[nested].(map[string]any); ok && len(sub) > 0 {
			if inner := unwrapBroadcastNode(sub); inner != nil {
				return inner
			}
		}
	}
	if looksLikeBroadcastMap(m) {
		return m
	}
	return nil
}

func looksLikeBroadcastMap(m map[string]any) bool {
	if m == nil {
		return false
	}
	for _, k := range []string{"media_key", "media_id", "available_for_replay", "is_available_for_replay", "periscope_user_id", "broadcast_id"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	_, hasID := m["id"]
	_, hasState := m["state"]
	return hasID && hasState
}

// normalizeBroadcastID selects the cleanest public broadcast ID from GraphQL/Periscope
// fields, preferring explicit broadcast_id / rest_id / URL fallbackID over Base64 Relay
// node IDs (e.g. "QnJvYWRjYXN0OjJQT1JPTm5CQkxQQVBP" -> "2PORONnBBLPAPO").
func normalizeBroadcastID(candidates ...string) string {
	var firstRaw string
	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if decoded, ok := decodeRelayBroadcastID(s); ok {
			return decoded
		}
		if firstRaw == "" {
			firstRaw = s
		}
		return s
	}
	return firstRaw
}

func decodeRelayBroadcastID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) < 12 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		dec, err := enc.DecodeString(s)
		if err != nil {
			continue
		}
		text := string(dec)
		for _, prefix := range []string{"Broadcast:", "broadcast:", "Broadcast_"} {
			if strings.HasPrefix(text, prefix) {
				id := strings.TrimSpace(strings.TrimPrefix(text, prefix))
				if id != "" && isSafeBroadcastID(id) {
					return id, true
				}
			}
		}
	}
	return "", false
}

func isSafeBroadcastID(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func parseBroadcastMap(b map[string]any, fallbackID string) *BroadcastInfo {
	info := &BroadcastInfo{
		BroadcastID: normalizeBroadcastID(
			asString(b["broadcast_id"]),
			asString(b["rest_id"]),
			asString(b["id"]),
			fallbackID,
		),
		MediaKey: firstNonEmpty(
			asString(b["media_key"]),
			asString(b["media_id"]),
		),
		Title: firstNonEmpty(
			asString(b["status"]),
			asString(b["title"]),
		),
		State: strings.ToUpper(strings.TrimSpace(asString(b["state"]))),
		ThumbnailURL: firstNonEmpty(
			asString(b["image_url"]),
			asString(b["image_url_medium"]),
			asString(b["image_url_small"]),
		),
		Width:  int(asInt64(b["width"])),
		Height: int(asInt64(b["height"])),
	}

	if v, ok := b["available_for_replay"].(bool); ok {
		info.AvailableForReplay = v
	} else if v, ok := b["is_available_for_replay"].(bool); ok {
		info.AvailableForReplay = v
	} else if info.State == "ENDED" || info.State == "TIMED_OUT" {
		// Default replay-capable if field is omitted on ended broadcasts.
		info.AvailableForReplay = true
	}

	// Extract broadcaster author info from nested user_results / broadcaster_results or flat fields.
	for _, uKey := range []string{"user_results", "broadcaster_results", "creator_results"} {
		if ur, ok := b[uKey].(map[string]any); ok {
			if res, ok := ur["result"].(map[string]any); ok {
				if prof := parseGraphQLUserObject(res); prof != nil {
					info.Author = Author{
						Name:       prof.Name,
						ScreenName: prof.ScreenName,
						AvatarURL:  prof.AvatarURL,
					}
					break
				}
			}
		}
	}
	if info.Author.ScreenName == "" {
		info.Author.ScreenName = firstNonEmpty(
			asString(b["twitter_username"]),
			asString(b["username"]),
		)
	}
	if info.Author.Name == "" {
		info.Author.Name = firstNonEmpty(
			asString(b["user_display_name"]),
			info.Author.ScreenName,
		)
	}
	if info.Author.AvatarURL == "" {
		info.Author.AvatarURL = asString(b["profile_image_url"])
	}

	// Compute duration & creation timestamp from start/end fields (ms epoch or RFC3339).
	startTS := parseFlexibleTimestamp(b["start_time"], b["start_ms"], b["started_at"], b["start"], b["created_at"])
	endTS := parseFlexibleTimestamp(b["end_time"], b["end_ms"], b["ended_at"], b["end"], b["ping_time"])
	if startTS > 0 {
		info.CreatedTimestamp = startTS
		info.CreatedAt = time.Unix(startTS, 0).UTC().Format(time.RFC3339)
		if endTS > startTS {
			info.DurationSec = float64(endTS - startTS)
		}
	}
	return info
}

func parseFlexibleTimestamp(vals ...any) int64 {
	for _, raw := range vals {
		if raw == nil {
			continue
		}
		if n := asInt64(raw); n > 0 {
			// Normalize milliseconds to seconds.
			if n > 1_000_000_000_000 {
				return n / 1000
			}
			return n
		}
		s := strings.TrimSpace(asString(raw))
		if s == "" {
			continue
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			if n > 1_000_000_000_000 {
				return n / 1000
			}
			return n
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, time.RubyDate} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

// ParseLiveVideoStreamStatus extracts the signed HLS playback URL from X's
// /i/api/1.1/live_video_stream/status/{media_key} response JSON.
func ParseLiveVideoStreamStatus(body []byte) (playbackURL, streamStatus string, err error) {
	if len(body) == 0 {
		return "", "", fmt.Errorf("live_video_stream 响应为空")
	}
	var parsed struct {
		Source struct {
			Location              string `json:"location"`
			NoRedirectPlaybackURL string `json:"noRedirectPlaybackUrl"`
			Status                string `json:"status"`
			StreamType            string `json:"streamType"`
		} `json:"source"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", fmt.Errorf("解析 live_video_stream 响应失败: %w", err)
	}
	playbackURL = firstNonEmpty(
		strings.TrimSpace(parsed.Source.NoRedirectPlaybackURL),
		strings.TrimSpace(parsed.Source.Location),
	)
	streamStatus = strings.TrimSpace(parsed.Source.Status)
	if playbackURL == "" {
		return "", streamStatus, fmt.Errorf("直播流状态接口未返回播放地址（status=%s）", streamStatus)
	}
	return playbackURL, streamStatus, nil
}

// ParsePeriscopePublicJSON parses Periscope's /api/v2/accessVideoPublic?broadcast_id=<id> response.
func ParsePeriscopePublicJSON(body []byte, fallbackID string) (*BroadcastInfo, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("Periscope 公开接口响应为空")
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("解析 Periscope 响应失败: %w", err)
	}
	playbackURL := firstNonEmpty(
		asString(root["replay_url"]),
		asString(root["hls_url"]),
		asString(root["https_hls_url"]),
		asString(root["live_hls_url"]),
		asString(root["lhls_url"]),
	)
	var info *BroadcastInfo
	if bMap, ok := root["broadcast"].(map[string]any); ok && len(bMap) > 0 {
		info = parseBroadcastMap(bMap, fallbackID)
	} else {
		info = &BroadcastInfo{BroadcastID: fallbackID}
	}
	info.PlaybackURL = strings.TrimSpace(playbackURL)
	if info.PlaybackURL == "" {
		return info, fmt.Errorf("该直播暂无可用的回放流地址")
	}
	return info, nil
}

// ParseHLSMasterVariants parses an HLS master playlist (#EXT-X-STREAM-INF and optional
// #EXT-X-MEDIA:TYPE=AUDIO) into normalized multi-resolution Variants sorted highest quality first.
// If playlist is already a media playlist (contains #EXTINF and no #EXT-X-STREAM-INF), it returns nil.
func ParseHLSMasterVariants(masterURL string, playlist []byte) []Variant {
	baseURL, err := url.Parse(strings.TrimSpace(masterURL))
	if err != nil {
		return nil
	}

	audioByGroup := make(map[string]string)
	var raw []Variant

	scanner := bufio.NewScanner(strings.NewReader(string(playlist)))
	// Support very long lines (e.g. long signed query tokens on CDN URLs).
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	var pendingAttrs map[string]string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-MEDIA:") {
			attrs := parseHLSAttrList(strings.TrimPrefix(line, "#EXT-X-MEDIA:"))
			if strings.EqualFold(attrs["TYPE"], "AUDIO") && attrs["GROUP-ID"] != "" && attrs["URI"] != "" {
				resolved := resolveHLSURI(baseURL, attrs["URI"])
				groupID := attrs["GROUP-ID"]
				if _, exists := audioByGroup[groupID]; !exists || strings.EqualFold(attrs["DEFAULT"], "YES") {
					audioByGroup[groupID] = resolved
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			pendingAttrs = parseHLSAttrList(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"))
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if pendingAttrs != nil {
			childURL := resolveHLSURI(baseURL, line)
			var v Variant
			v.URL = childURL
			v.Container = "m3u8"
			v.ContentType = "application/x-mpegURL"
			if bw := pendingAttrs["AVERAGE-BANDWIDTH"]; bw != "" {
				v.Bitrate, _ = strconv.ParseInt(bw, 10, 64)
			}
			if v.Bitrate == 0 && pendingAttrs["BANDWIDTH"] != "" {
				v.Bitrate, _ = strconv.ParseInt(pendingAttrs["BANDWIDTH"], 10, 64)
			}
			if res := pendingAttrs["RESOLUTION"]; res != "" {
				if w, h, ok := parseHLSResolution(res); ok {
					v.Width, v.Height = w, h
				}
			}
			v.Codec = pendingAttrs["CODECS"]
			if ag := pendingAttrs["AUDIO"]; ag != "" {
				v.AudioURL = audioByGroup[ag]
			}
			if v.URL != "" {
				raw = append(raw, v)
			}
			pendingAttrs = nil
		}
	}

	if len(raw) == 0 {
		return nil
	}
	// Attach audio track URLs in case #EXT-X-MEDIA appeared after #EXT-X-STREAM-INF.
	// (Already populated if it appeared before, which is standard; normalizeAndSortVariants preserves AudioURL.)
	return normalizeAndSortVariants(MediaVideo, raw, 0, 0)
}

func parseHLSAttrList(s string) map[string]string {
	out := make(map[string]string)
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == ',') {
			i++
		}
		keyStart := i
		for i < n && s[i] != '=' && s[i] != ',' {
			i++
		}
		if i >= n || s[i] != '=' {
			break
		}
		key := strings.ToUpper(strings.TrimSpace(s[keyStart:i]))
		i++ // skip '='
		var val string
		if i < n && s[i] == '"' {
			i++ // skip opening quote
			valStart := i
			for i < n && s[i] != '"' {
				i++
			}
			val = s[valStart:i]
			if i < n && s[i] == '"' {
				i++
			}
		} else {
			valStart := i
			for i < n && s[i] != ',' {
				i++
			}
			val = strings.TrimSpace(s[valStart:i])
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

func parseHLSResolution(res string) (int, int, bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(res)), "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func resolveHLSURI(base *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	resolved := base.ResolveReference(ref)
	return resolved.String()
}

// ResolveHLSVariants fetches an HLS playlist URL. If it is a master playlist, all multi-resolution
// child stream variants are expanded and returned sorted highest quality first. If it is already
// a media playlist, a single normalized HLS variant is returned.
func ResolveHLSVariants(ctx context.Context, client *http.Client, masterURL string, fallbackW, fallbackH int) ([]Variant, error) {
	u, err := url.Parse(strings.TrimSpace(masterURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("无效的 HLS 播放列表地址")
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Origin", "https://x.com")
	req.Header.Set("Referer", "https://x.com/")

	resp, err := client.Do(req)
	if err != nil {
		return nil, FormatBroadcastNetworkError(u.Hostname(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取 HLS 播放列表失败（HTTP %d）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, FormatBroadcastNetworkError(u.Hostname(), err)
	}
	finalURL := u.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	if expanded := ParseHLSMasterVariants(finalURL, body); len(expanded) > 0 {
		return expanded, nil
	}
	// Already a single-bitrate media playlist (or unrecognized non-master m3u8).
	return normalizeAndSortVariants(MediaVideo, []Variant{{
		URL:         finalURL,
		Container:   "m3u8",
		ContentType: "application/x-mpegURL",
		Width:       fallbackW,
		Height:      fallbackH,
	}}, fallbackW, fallbackH), nil
}

// BuildBroadcastTweet converts resolved BroadcastInfo + HLS variants into a normalized Tweet
// so broadcasts flow natively through XFlow's parsed list, preview player, and download queue.
func BuildBroadcastTweet(info *BroadcastInfo, variants []Variant, source string) *Tweet {
	if info == nil {
		info = &BroadcastInfo{}
	}
	bID := normalizeBroadcastID(info.BroadcastID)
	if bID == "" {
		bID = "broadcast"
	}
	if len(variants) == 0 && strings.TrimSpace(info.PlaybackURL) != "" {
		variants = normalizeAndSortVariants(MediaVideo, []Variant{{
			URL:         strings.TrimSpace(info.PlaybackURL),
			Container:   "m3u8",
			ContentType: "application/x-mpegURL",
			Width:       info.Width,
			Height:      info.Height,
		}}, info.Width, info.Height)
	}

	author := info.Author
	if author.ScreenName == "" {
		author.ScreenName = "broadcast"
	}
	if author.Name == "" {
		author.Name = author.ScreenName
	}

	text := strings.TrimSpace(info.Title)
	if text == "" {
		if info.State == "RUNNING" {
			text = "X 直播（进行中）"
		} else {
			text = "X 直播回放"
		}
	}

	w, h := info.Width, info.Height
	if len(variants) > 0 && variants[0].Width > 0 && variants[0].Height > 0 {
		w, h = variants[0].Width, variants[0].Height
	}

	tw := &Tweet{
		ID:               "broadcast_" + bID,
		URL:              "https://x.com/i/broadcasts/" + bID,
		Source:           firstNonEmpty(source, "X 直播回放"),
		Author:           author,
		Text:             text,
		CreatedAt:        info.CreatedAt,
		CreatedTimestamp: info.CreatedTimestamp,
	}
	if len(variants) > 0 {
		tw.Media = []MediaItem{
			{
				ID:           firstNonEmpty(info.MediaKey, "bc_"+bID),
				TweetID:      bID,
				AuthorHandle: author.ScreenName,
				Index:        1,
				Type:         MediaVideo,
				ThumbnailURL: info.ThumbnailURL,
				Width:        w,
				Height:       h,
				DurationSec:  info.DurationSec,
				Variants:     variants,
			},
		}
	}
	return tw
}

// ResolveBroadcastPublic attempts guest-mode resolution of a public X/Periscope broadcast via
// Periscope's accessVideoPublic endpoint, expanding multi-bitrate HLS variants when reachable.
func ResolveBroadcastPublic(ctx context.Context, client *http.Client, broadcastID string) (*Tweet, error) {
	return resolveBroadcastPublicWithBase(ctx, client, defaultPeriscopePublicBase, broadcastID)
}

func resolveBroadcastPublicWithBase(ctx context.Context, client *http.Client, baseURL, broadcastID string) (*Tweet, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 6*time.Second)
	defer cancelProbe()

	endpoint := strings.TrimRight(baseURL, "/") + "/api/v2/accessVideoPublic?broadcast_id=" + url.QueryEscape(broadcastID)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("未登录状态下解析直播回放失败（%v）；建议点击顶部「登录 X」一键登录，并确保代理规则放行 *.pscp.tv", FormatBroadcastNetworkError("proxsee.pscp.tv", err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取直播接口响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("该 X 直播回放需要登录态才能获取（公开接口 HTTP %d），请点击顶部「登录 X」一键登录后重试", resp.StatusCode)
	}

	info, err := ParsePeriscopePublicJSON(body, broadcastID)
	if err != nil {
		return nil, fmt.Errorf("%w；如为仅登录可见回放，请点击顶部「登录 X」后重试", err)
	}

	variants, vErr := ResolveHLSVariants(ctx, client, info.PlaybackURL, info.Width, info.Height)
	source := "X 直播回放"
	if vErr != nil || len(variants) == 0 {
		// Still return the resolved broadcast with master playlist URL so the user can see it or copy the URL.
		variants = nil
		source = "X 直播回放 (HLS)"
	}
	return BuildBroadcastTweet(info, variants, source), nil
}

// IsPeriscopeStreamHost reports whether host belongs to X/Periscope's broadcast streaming domains (*.pscp.tv).
func IsPeriscopeStreamHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "pscp.tv" || strings.HasSuffix(h, ".pscp.tv")
}

// FormatBroadcastNetworkError annotates network/TLS failures on *.pscp.tv with an actionable proxy hint
// because X broadcast HLS playback lives on Fastly/Cloudflare *.pscp.tv domains rather than x.com/twimg.com.
func FormatBroadcastNetworkError(host string, err error) error {
	if err == nil {
		return nil
	}
	if IsPeriscopeStreamHost(host) {
		return fmt.Errorf("连接直播流域名 %s 失败（%w）。X 直播回放流托管在 *.pscp.tv，请确认系统代理或设置中的自定义代理已放行 pscp.tv / video.pscp.tv（仅代理 x.com/twimg.com 无法拉取直播流）", host, err)
	}
	return err
}
