package twitter

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseGraphQLProfile extracts an AccountProfile from an X GraphQL UserByScreenName / UserByRestId
// payload (supporting both legacy and 2025/2026 core/avatar/privacy layouts).
func ParseGraphQLProfile(body []byte) (*AccountProfile, error) {
	prof, reason, err := ParseGraphQLProfileStatus(body)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, fmt.Errorf("账号不可用（%s）", reason)
	}
	if prof == nil {
		return nil, fmt.Errorf("未在 GraphQL 响应中找到用户信息")
	}
	return prof, nil
}

// ParseGraphQLProfileStatus inspects a UserByScreenName / UserByRestId response and returns either
// the parsed AccountProfile or an explicit unavailable reason (e.g. "Suspended", "NotFound",
// "Offboarded", or a GraphQL error message) when X marks the user unavailable.
func ParseGraphQLProfileStatus(body []byte) (*AccountProfile, string, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, "", fmt.Errorf("无效的 X Profile GraphQL JSON: %w", err)
	}
	if userObj := findUserResultObject(root); userObj != nil {
		prof := parseGraphQLUserObject(userObj)
		if prof != nil && (prof.ScreenName != "" || prof.ID != "") {
			return prof, "", nil
		}
	}
	if reason := findUserUnavailableReason(root); reason != "" {
		return nil, reason, nil
	}
	// Empty data.user = {} is X's response when a username does not exist.
	if data, ok := root["data"].(map[string]any); ok {
		if userNode, exists := data["user"]; exists {
			if um, ok := userNode.(map[string]any); ok && len(um) == 0 {
				return nil, "NotFound", nil
			}
		} else if len(data) == 0 {
			return nil, "NotFound", nil
		}
	}
	return nil, "", fmt.Errorf("未在 GraphQL 响应中找到用户信息")
}

func findUserUnavailableReason(node any) string {
	switch v := node.(type) {
	case map[string]any:
		if strings.EqualFold(asString(v["__typename"]), "UserUnavailable") {
			if r := firstNonEmpty(asString(v["reason"]), asString(v["message"])); r != "" {
				return r
			}
			return "Unavailable"
		}
		for _, k := range []string{"data", "user", "user_results", "result"} {
			if child, ok := v[k]; ok {
				if r := findUserUnavailableReason(child); r != "" {
					return r
				}
			}
		}
	case []any:
		for _, elem := range v {
			if r := findUserUnavailableReason(elem); r != "" {
				return r
			}
		}
	}
	return ""
}

// ParseGraphQLTimeline extracts media-bearing tweets, an optional bottom pagination cursor,
// and an optional user profile from an X GraphQL UserMedia / UserTweets / TweetDetail /
// TweetResultByRestId response payload.
func ParseGraphQLTimeline(body []byte, includeNonMedia bool) (tweets []*Tweet, bottomCursor string, profile *AccountProfile, err error) {
	var root any
	if err = json.Unmarshal(body, &root); err != nil {
		return nil, "", nil, fmt.Errorf("无效的 X Timeline GraphQL JSON: %w", err)
	}

	seen := make(map[string]bool)
	var walk func(node any)
	walk = func(node any) {
		switch v := node.(type) {
		case map[string]any:
			// Skip promoted ad entries so ads on profile feeds never pollute account media.
			if eid := strings.ToLower(asString(v["entryId"])); strings.HasPrefix(eid, "promoted-") || strings.HasPrefix(eid, "promotedtweet") {
				return
			}

			// Capture bottom cursor from timeline entries.
			if c := extractBottomCursor(v); c != "" && bottomCursor == "" {
				bottomCursor = c
			}

			// Capture top-level user object if present (e.g. UserByScreenName combined response),
			// merging non-destructively so a slim user stub never wipes out richer profile fields.
			if tn, _ := v["__typename"].(string); tn == "User" {
				if p := parseGraphQLUserObject(v); p != nil && p.ScreenName != "" {
					if profile == nil || strings.EqualFold(profile.ScreenName, p.ScreenName) {
						profile = MergeAccountProfile(profile, p)
					}
				}
			}

			// Capture Tweet nodes (both direct Tweet and TweetWithVisibilityResults wrapper).
			if twObj := unwrapGraphQLTweetObject(v); twObj != nil {
				tw := parseGraphQLTweetObject(twObj)
				if tw != nil && tw.ID != "" && !seen[tw.ID] {
					if includeNonMedia || len(tw.AllMedia(false)) > 0 {
						seen[tw.ID] = true
						tweets = append(tweets, tw)
					}
				}
				// Don't recurse inside quoted tweet as a standalone top-level post.
				return
			}

			// Preserve deterministic order on instructions/entries/moduleItems when recursing.
			for _, key := range []string{"data", "user", "user_result", "result", "timeline_v2", "timeline", "threaded_conversation_with_injections_v2", "instructions", "entries", "entry", "content", "items", "moduleItems", "item", "itemContent", "tweet_results", "tweetResult"} {
				if child, ok := v[key]; ok {
					walk(child)
				}
			}
			for key, child := range v {
				switch key {
				case "data", "user", "user_result", "result", "timeline_v2", "timeline", "threaded_conversation_with_injections_v2", "instructions", "entries", "entry", "content", "items", "moduleItems", "item", "itemContent", "tweet_results", "tweetResult", "quoted_status_result", "retweeted_status_result":
					continue
				default:
					walk(child)
				}
			}
		case []any:
			for _, elem := range v {
				walk(elem)
			}
		}
	}

	walk(root)
	return tweets, bottomCursor, profile, nil
}

// MergeAccountProfile combines two AccountProfile records non-destructively so a slim
// GraphQL user stub (missing bio/followers/media_count) never overwrites richer metadata.
func MergeAccountProfile(base, incoming *AccountProfile) *AccountProfile {
	if incoming == nil {
		return base
	}
	if base == nil {
		cp := *incoming
		return &cp
	}
	out := *base
	if out.ID == "" {
		out.ID = incoming.ID
	}
	if out.Name == "" {
		out.Name = incoming.Name
	}
	if out.ScreenName == "" {
		out.ScreenName = incoming.ScreenName
	}
	if out.AvatarURL == "" {
		out.AvatarURL = incoming.AvatarURL
	}
	if out.BannerURL == "" {
		out.BannerURL = incoming.BannerURL
	}
	if out.Description == "" {
		out.Description = incoming.Description
	}
	if incoming.Followers > out.Followers {
		out.Followers = incoming.Followers
	}
	if incoming.Following > out.Following {
		out.Following = incoming.Following
	}
	if incoming.MediaCount > out.MediaCount {
		out.MediaCount = incoming.MediaCount
	}
	if incoming.Statuses > out.Statuses {
		out.Statuses = incoming.Statuses
	}
	out.Verified = out.Verified || incoming.Verified
	out.Protected = out.Protected || incoming.Protected
	return &out
}

// ParseGraphQLViewerScreenName extracts the logged-in user's screen_name from X's
// Viewer GraphQL or 1.1 account/settings.json / verify_credentials.json payload.
func ParseGraphQLViewerScreenName(body []byte) string {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return ""
	}
	if sn := strings.TrimSpace(asString(root["screen_name"])); sn != "" {
		return sn
	}
	if u := findUserResultObject(root); u != nil {
		if p := parseGraphQLUserObject(u); p != nil && p.ScreenName != "" {
			return p.ScreenName
		}
	}
	return ""
}

func extractBottomCursor(m map[string]any) string {
	ct := strings.ToLower(asString(m["cursorType"]))
	if ct == "bottom" {
		if val := strings.TrimSpace(asString(m["value"])); val != "" {
			return val
		}
	}
	entryID := strings.ToLower(asString(m["entryId"]))
	if strings.HasPrefix(entryID, "cursor-bottom") {
		if content, ok := m["content"].(map[string]any); ok {
			if val := strings.TrimSpace(asString(content["value"])); val != "" {
				return val
			}
		}
	}
	return ""
}

func findUserResultObject(node any) map[string]any {
	switch v := node.(type) {
	case map[string]any:
		if tn, _ := v["__typename"].(string); tn == "User" {
			return v
		}
		if _, hasLegacy := v["legacy"]; hasLegacy {
			if _, hasRest := v["rest_id"]; hasRest {
				if leg, ok := v["legacy"].(map[string]any); ok {
					if _, hasSN := leg["screen_name"]; hasSN {
						return v
					}
				}
			}
		}
		if _, hasCore := v["core"]; hasCore {
			if core, ok := v["core"].(map[string]any); ok {
				if _, hasSN := core["screen_name"]; hasSN {
					return v
				}
			}
		}
		for _, k := range []string{"data", "viewer", "user_results", "user", "result"} {
			if child, ok := v[k]; ok {
				if found := findUserResultObject(child); found != nil {
					return found
				}
			}
		}
	case []any:
		for _, elem := range v {
			if found := findUserResultObject(elem); found != nil {
				return found
			}
		}
	}
	return nil
}

func parseGraphQLUserObject(u map[string]any) *AccountProfile {
	if u == nil {
		return nil
	}
	leg, _ := u["legacy"].(map[string]any)
	core, _ := u["core"].(map[string]any)
	avatarObj, _ := u["avatar"].(map[string]any)
	bannerObj, _ := u["banner"].(map[string]any)
	bioObj, _ := u["profile_bio"].(map[string]any)
	verObj, _ := u["verification"].(map[string]any)
	privacyObj, _ := u["privacy"].(map[string]any)
	relCounts, _ := u["relationship_counts"].(map[string]any)
	profCounts, _ := u["profile_counts"].(map[string]any)
	countsObj, _ := u["counts"].(map[string]any)

	id := asString(u["rest_id"])
	if id == "" {
		id = asString(u["id_str"])
	}
	name := firstNonEmpty(asString(core["name"]), asString(leg["name"]), asString(u["name"]))
	screenName := firstNonEmpty(asString(core["screen_name"]), asString(leg["screen_name"]), asString(u["screen_name"]))
	avatarURL := firstNonEmpty(asString(avatarObj["image_url"]), asString(leg["profile_image_url_https"]))
	bannerURL := firstNonEmpty(asString(bannerObj["image_url"]), asString(bannerObj["profile_banner_url"]), asString(leg["profile_banner_url"]))
	desc := firstNonEmpty(asString(bioObj["description"]), asString(leg["description"]), asString(u["description"]))

	followers := firstPositiveInt64(
		asInt64(leg["followers_count"]),
		asInt64(relCounts["followers"]),
		asInt64(relCounts["followers_count"]),
		asInt64(profCounts["followers_count"]),
		asInt64(countsObj["followers_count"]),
		asInt64(u["followers_count"]),
	)
	following := firstPositiveInt64(
		asInt64(leg["friends_count"]),
		asInt64(leg["following_count"]),
		asInt64(relCounts["following"]),
		asInt64(relCounts["following_count"]),
		asInt64(profCounts["following_count"]),
		asInt64(countsObj["friends_count"]),
		asInt64(u["friends_count"]),
	)
	mediaCount := firstPositiveInt64(
		asInt64(leg["media_count"]),
		asInt64(leg["media_tweets_count"]),
		asInt64(profCounts["media_count"]),
		asInt64(countsObj["media_count"]),
		asInt64(u["media_count"]),
	)
	statuses := firstPositiveInt64(
		asInt64(leg["statuses_count"]),
		asInt64(profCounts["statuses_count"]),
		asInt64(countsObj["statuses_count"]),
		asInt64(u["statuses_count"]),
	)

	verified := asBool(u["is_blue_verified"]) || asBool(verObj["verified"]) || asString(verObj["verified_type"]) != "" || asBool(leg["verified"])
	protected := asBool(privacyObj["protected"]) || asBool(leg["protected"])

	return &AccountProfile{
		ID:          id,
		Name:        name,
		ScreenName:  screenName,
		AvatarURL:   upgradeAvatarURL(avatarURL),
		BannerURL:   bannerURL,
		Description: desc,
		Followers:   followers,
		Following:   following,
		MediaCount:  mediaCount,
		Statuses:    statuses,
		Verified:    verified,
		Protected:   protected,
	}
}

func firstPositiveInt64(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func unwrapGraphQLTweetObject(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	tn := asString(m["__typename"])
	if tn == "TweetWithVisibilityResults" {
		if inner, ok := m["tweet"].(map[string]any); ok {
			return inner
		}
		return nil
	}
	if tn == "Tweet" {
		if _, ok := m["legacy"].(map[string]any); ok {
			return m
		}
	}
	// Fallback structural detection when __typename is omitted.
	if restID := asString(m["rest_id"]); restID != "" {
		if leg, ok := m["legacy"].(map[string]any); ok {
			if _, hasText := leg["full_text"]; hasText {
				return m
			}
			if _, hasExt := leg["extended_entities"]; hasExt {
				return m
			}
		}
	}
	return nil
}

func parseGraphQLTweetObject(obj map[string]any) *Tweet {
	if obj == nil {
		return nil
	}
	leg, _ := obj["legacy"].(map[string]any)
	if leg == nil {
		return nil
	}

	// Unwrap retweets to the underlying media-bearing tweet so attribution & IDs are accurate.
	if rtWrap, ok := leg["retweeted_status_result"].(map[string]any); ok {
		if rtRes, ok := rtWrap["result"].(map[string]any); ok {
			if inner := unwrapGraphQLTweetObject(rtRes); inner != nil {
				if rtTweet := parseGraphQLTweetObject(inner); rtTweet != nil && len(rtTweet.AllMedia(true)) > 0 {
					return rtTweet
				}
			}
		}
	}

	id := firstNonEmpty(asString(obj["rest_id"]), asString(leg["id_str"]))
	if id == "" {
		return nil
	}

	var author Author
	if core, ok := obj["core"].(map[string]any); ok {
		if uRes, ok := core["user_results"].(map[string]any); ok {
			if uObj, ok := uRes["result"].(map[string]any); ok {
				if p := parseGraphQLUserObject(uObj); p != nil {
					author = Author{
						Name:       p.Name,
						ScreenName: p.ScreenName,
						AvatarURL:  p.AvatarURL,
					}
				}
			}
		}
	}

	createdAt := asString(leg["created_at"])
	var createdTS int64
	if createdAt != "" {
		if ts, err := time.Parse(time.RubyDate, createdAt); err == nil {
			createdTS = ts.Unix()
		}
	}

	var views int64
	if viewsObj, ok := obj["views"].(map[string]any); ok {
		views = asInt64(viewsObj["count"])
	}

	handle := author.ScreenName
	if handle == "" {
		handle = "i"
	}

	tw := &Tweet{
		ID:               id,
		URL:              fmt.Sprintf("https://x.com/%s/status/%s", handle, id),
		Source:           "X 登录态",
		Author:           author,
		Text:             strings.TrimSpace(asString(leg["full_text"])),
		CreatedAt:        createdAt,
		CreatedTimestamp: createdTS,
		Likes:            asInt64(leg["favorite_count"]),
		Reposts:          asInt64(leg["retweet_count"]),
		Views:            views,
	}

	// Extract media from legacy.extended_entities.media (preferred) or legacy.entities.media.
	var mediaList []any
	if ext, ok := leg["extended_entities"].(map[string]any); ok {
		mediaList, _ = ext["media"].([]any)
	}
	if len(mediaList) == 0 {
		if ent, ok := leg["entities"].(map[string]any); ok {
			mediaList, _ = ent["media"].([]any)
		}
	}

	idx := 0
	for _, rawM := range mediaList {
		mMap, ok := rawM.(map[string]any)
		if !ok {
			continue
		}
		if item, ok := parseGraphQLMediaItem(tw, mMap, idx+1); ok {
			idx++
			tw.Media = append(tw.Media, item)
		}
	}

	// Extract quoted tweet if present.
	if qWrap, ok := obj["quoted_status_result"].(map[string]any); ok {
		if qRes, ok := qWrap["result"].(map[string]any); ok {
			if qInner := unwrapGraphQLTweetObject(qRes); qInner != nil {
				tw.QuotedTweet = parseGraphQLTweetObject(qInner)
			}
		}
	}

	return tw
}

func parseGraphQLMediaItem(tw *Tweet, m map[string]any, idx int) (MediaItem, bool) {
	var mType MediaType
	switch strings.ToLower(asString(m["type"])) {
	case "video":
		mType = MediaVideo
	case "animated_gif", "gif":
		mType = MediaGIF
	case "photo":
		mType = MediaPhoto
	default:
		return MediaItem{}, false
	}

	var origW, origH int
	if orig, ok := m["original_info"].(map[string]any); ok {
		origW = int(asInt64(orig["width"]))
		origH = int(asInt64(orig["height"]))
	}

	thumbURL := asString(m["media_url_https"])
	var durationSec float64
	var variants []Variant

	if mType == MediaPhoto {
		if thumbURL != "" {
			variants = append(variants, Variant{
				URL:    upgradeTwimgPhotoURL(thumbURL),
				Width:  origW,
				Height: origH,
			})
		}
	} else if vi, ok := m["video_info"].(map[string]any); ok {
		if durMs := asInt64(vi["duration_millis"]); durMs > 0 {
			durationSec = float64(durMs) / 1000.0
		}
		if rawVars, ok := vi["variants"].([]any); ok {
			for _, rv := range rawVars {
				vm, ok := rv.(map[string]any)
				if !ok {
					continue
				}
				variants = append(variants, Variant{
					URL:         asString(vm["url"]),
					ContentType: asString(vm["content_type"]),
					Bitrate:     asInt64(vm["bitrate"]),
				})
			}
		}
	}

	normalized := normalizeAndSortVariants(mType, variants, origW, origH)
	if len(normalized) == 0 {
		return MediaItem{}, false
	}

	id := firstNonEmpty(asString(m["id_str"]), asString(m["media_key"]))
	if id == "" {
		id = fmt.Sprintf("%s_%d", tw.ID, idx)
	}

	return MediaItem{
		ID:           id,
		TweetID:      tw.ID,
		AuthorHandle: tw.Author.ScreenName,
		Index:        idx,
		Type:         mType,
		ThumbnailURL: thumbURL,
		Width:        origW,
		Height:       origH,
		DurationSec:  durationSec,
		Variants:     normalized,
	}, true
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}
