package twitter

import (
	"encoding/json"
	"fmt"
	"sort"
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

	seenIdx := make(map[string]int)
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
				if tw != nil && tw.ID != "" {
					hasAny := len(tw.AllMedia(false)) > 0 || len(tw.PendingVMAPs) > 0
					if prevIdx, exists := seenIdx[tw.ID]; exists {
						if len(tweets[prevIdx].AllMedia(true)) == 0 && (len(tw.AllMedia(true)) > 0 || len(tw.PendingVMAPs) > 0) {
							tweets[prevIdx] = tw
						}
					} else if includeNonMedia || hasAny {
						seenIdx[tw.ID] = len(tweets)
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
	rtWrap, _ := leg["retweeted_status_result"].(map[string]any)
	if rtWrap == nil {
		rtWrap, _ = obj["retweeted_status_result"].(map[string]any)
	}
	if rtWrap != nil {
		if rtRes, ok := rtWrap["result"].(map[string]any); ok {
			if inner := unwrapGraphQLTweetObject(rtRes); inner != nil {
				if rtTweet := parseGraphQLTweetObject(inner); rtTweet != nil && (len(rtTweet.AllMedia(true)) > 0 || len(rtTweet.PendingVMAPs) > 0) {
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

	fullText := strings.TrimSpace(asString(leg["full_text"]))
	var noteTweetResult map[string]any
	if nt, ok := obj["note_tweet"].(map[string]any); ok {
		if ntRes, ok := nt["note_tweet_results"].(map[string]any); ok {
			if res, ok := ntRes["result"].(map[string]any); ok {
				noteTweetResult = res
				if longTxt := strings.TrimSpace(asString(res["text"])); longTxt != "" {
					fullText = longTxt
				}
			}
		}
	}

	tw := &Tweet{
		ID:               id,
		URL:              fmt.Sprintf("https://x.com/%s/status/%s", handle, id),
		Source:           "X 登录态",
		Author:           author,
		Text:             fullText,
		CreatedAt:        createdAt,
		CreatedTimestamp: createdTS,
		Likes:            asInt64(leg["favorite_count"]),
		Reposts:          asInt64(leg["retweet_count"]),
		Views:            views,
	}

	seenMedia := make(map[string]bool)
	appendMedia := func(item MediaItem) {
		key := item.ID
		if len(item.Variants) > 0 {
			if uk := canonicalVariantKey(item.Variants[0].URL); uk != "" {
				key = uk
			}
		}
		if key != "" && seenMedia[key] {
			return
		}
		if key != "" {
			seenMedia[key] = true
		}
		item.Index = len(tw.Media) + 1
		tw.Media = append(tw.Media, item)
	}

	// 1. Extract standard tweet media from legacy.extended_entities.media (preferred) or legacy.entities.media.
	var mediaList []any
	if ext, ok := leg["extended_entities"].(map[string]any); ok {
		mediaList, _ = ext["media"].([]any)
	}
	if len(mediaList) == 0 {
		if ent, ok := leg["entities"].(map[string]any); ok {
			mediaList, _ = ent["media"].([]any)
		}
	}
	for _, rawM := range mediaList {
		mMap, ok := rawM.(map[string]any)
		if !ok {
			continue
		}
		if item, ok := parseGraphQLMediaItem(tw, mMap, len(tw.Media)+1); ok {
			appendMedia(item)
		}
	}

	// 2. Extract media from X Cards (unified_card video/GIF/carousel cards, player/promo/poll video cards,
	// and Amplify VMAP cards) commonly used for externally linked or reposted videos.
	extractGraphQLCardMedia(tw, obj, leg, appendMedia)

	// 3. Extract media from X Articles (article.article_results.result.media_entities / cover_media).
	extractGraphQLArticleMedia(tw, obj, appendMedia)

	// 4. Extract quoted tweet if present (under obj or legacy).
	qWrap, _ := obj["quoted_status_result"].(map[string]any)
	if qWrap == nil {
		qWrap, _ = leg["quoted_status_result"].(map[string]any)
	}
	if qWrap != nil {
		if qRes, ok := qWrap["result"].(map[string]any); ok {
			if qInner := unwrapGraphQLTweetObject(qRes); qInner != nil {
				tw.QuotedTweet = parseGraphQLTweetObject(qInner)
			}
		}
	}

	// 5. Collect referenced X status/video links from entities.urls (for tweets that embed another
	// tweet's video purely via a status/video URL when GraphQL omits inline media).
	tw.ReferencedTweetRefs = extractReferencedTweetRefs(tw, leg, noteTweetResult)

	return tw
}

func extractGraphQLCardMedia(tw *Tweet, obj, leg map[string]any, appendMedia func(MediaItem)) {
	var cardObj map[string]any
	for _, cand := range []any{obj["card"], obj["tweet_card"], leg["card"]} {
		if m, ok := cand.(map[string]any); ok && len(m) > 0 {
			cardObj = m
			break
		}
	}
	if cardObj == nil {
		return
	}

	cardLegacy, _ := cardObj["legacy"].(map[string]any)
	cardName := strings.ToLower(firstNonEmpty(asString(cardLegacy["name"]), asString(cardObj["name"])))
	bindings := parseCardBindingValues(cardLegacy["binding_values"])
	if len(bindings) == 0 {
		bindings = parseCardBindingValues(cardObj["binding_values"])
	}
	if len(bindings) == 0 {
		return
	}

	// 2a. unified_card (e.g. video_website / video_app / swipeable_media / reused amplify_video cards).
	if ucStr := cardBindingString(bindings, "unified_card"); ucStr != "" {
		var uc map[string]any
		if err := json.Unmarshal([]byte(ucStr), &uc); err == nil {
			if mediaEntities, ok := uc["media_entities"].(map[string]any); ok && len(mediaEntities) > 0 {
				orderedKeys := collectUnifiedCardMediaOrder(uc, mediaEntities)
				hadDirectMedia := len(tw.Media) > 0
				for _, mk := range orderedKeys {
					mMap, ok := mediaEntities[mk].(map[string]any)
					if !ok {
						continue
					}
					item, ok := parseGraphQLMediaItem(tw, mMap, len(tw.Media)+1)
					if !ok {
						continue
					}
					// Always include videos/GIFs; include unified_card photos when tweet has no standard media yet.
					if item.Type == MediaPhoto && hadDirectMedia {
						continue
					}
					appendMedia(item)
				}
			}
		}
	}

	// 2b. Direct video or Amplify VMAP cards (player, promo_video_*, video_direct_message, poll*choice_video, amplify).
	thumbURL, thumbW, thumbH := extractCardImage(bindings,
		"player_image_original", "player_image_x_large", "player_image_large", "player_image", "thumbnail_original",
	)
	width := int(firstPositiveInt64(cardBindingInt(bindings, "player_width"), int64(thumbW)))
	height := int(firstPositiveInt64(cardBindingInt(bindings, "player_height"), int64(thumbH)))
	durSec := float64(cardBindingInt(bindings, "content_duration_seconds"))
	contentID := firstNonEmpty(
		cardBindingString(bindings, "amplify_content_id"),
		cardBindingString(bindings, "player_content_id"),
		cardBindingString(bindings, "media_id"),
	)

	var directVars []Variant
	var vmapURLs []string
	for _, key := range []string{"player_stream_url", "player_hls_url", "amplify_url_vmap"} {
		rawURL := cardBindingString(bindings, key)
		if rawURL == "" {
			continue
		}
		low := strings.ToLower(rawURL)
		if key == "amplify_url_vmap" || strings.Contains(low, ".vmap") || strings.Contains(low, "/vmap/") || strings.HasSuffix(canonicalVariantKey(low), ".xml") {
			vmapURLs = append(vmapURLs, rawURL)
			continue
		}
		if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://") {
			directVars = append(directVars, Variant{
				URL:    rawURL,
				Width:  width,
				Height: height,
			})
		}
	}

	if len(directVars) > 0 {
		normalized := normalizeAndSortVariants(MediaVideo, directVars, width, height)
		if len(normalized) > 0 {
			id := contentID
			if id == "" {
				id = fmt.Sprintf("%s_card_%d", tw.ID, len(tw.Media)+1)
			}
			appendMedia(MediaItem{
				ID:           id,
				TweetID:      tw.ID,
				AuthorHandle: tw.Author.ScreenName,
				Type:         MediaVideo,
				ThumbnailURL: thumbURL,
				Width:        width,
				Height:       height,
				DurationSec:  durSec,
				Variants:     normalized,
			})
		}
	} else if len(vmapURLs) > 0 {
		for _, vURL := range vmapURLs {
			tw.PendingVMAPs = append(tw.PendingVMAPs, VMAPRef{
				ID:           contentID,
				URL:          vURL,
				ThumbnailURL: thumbURL,
				Width:        width,
				Height:       height,
				DurationSec:  durSec,
			})
		}
	}

	// 2c. X / Periscope broadcast cards (745291183405076480:broadcast, periscope_broadcast, live_event).
	isBroadcastCard := strings.Contains(cardName, "broadcast") ||
		strings.Contains(cardName, "periscope") ||
		strings.Contains(cardName, "live_event") ||
		cardBindingString(bindings, "broadcast_media_key") != "" ||
		cardBindingString(bindings, "broadcast_id") != ""
	if isBroadcastCard {
		bID := firstNonEmpty(
			cardBindingString(bindings, "broadcast_id"),
			cardBindingString(bindings, "id"),
		)
		if bID == "" {
			for _, uKey := range []string{"broadcast_url", "card_url", "url"} {
				if ref, err := ParseURL(cardBindingString(bindings, uKey)); err == nil && ref.BroadcastID != "" {
					bID = ref.BroadcastID
					break
				}
			}
		}
		mediaKey := firstNonEmpty(
			cardBindingString(bindings, "broadcast_media_key"),
			cardBindingString(bindings, "broadcast_media_id"),
			cardBindingString(bindings, "media_key"),
		)
		if bID != "" || mediaKey != "" {
			bThumb, bW, bH := extractCardImage(bindings,
				"broadcast_thumbnail_original", "broadcast_thumbnail_x_large", "broadcast_thumbnail_large", "broadcast_thumbnail",
				"player_image_original", "player_image_large", "thumbnail_original",
			)
			if bThumb == "" {
				bThumb = thumbURL
			}
			bw := int(firstPositiveInt64(cardBindingInt(bindings, "broadcast_width"), int64(bW), int64(width)))
			bh := int(firstPositiveInt64(cardBindingInt(bindings, "broadcast_height"), int64(bH), int64(height)))
			bTitle := firstNonEmpty(
				cardBindingString(bindings, "broadcast_title"),
				cardBindingString(bindings, "title"),
			)
			tw.PendingBroadcasts = append(tw.PendingBroadcasts, BroadcastRef{
				BroadcastID:  bID,
				MediaKey:     mediaKey,
				Title:        bTitle,
				ThumbnailURL: bThumb,
				Width:        bw,
				Height:       bh,
			})
		}
	}

	// Avoid pulling webpage preview thumbnails from ordinary summary/summary_large_image link cards.
	_ = cardName
}

func extractGraphQLArticleMedia(tw *Tweet, obj map[string]any, appendMedia func(MediaItem)) {
	art, _ := obj["article"].(map[string]any)
	if art == nil {
		return
	}
	artRes, _ := art["article_results"].(map[string]any)
	res, _ := artRes["result"].(map[string]any)
	if res == nil {
		return
	}

	extractInfo := func(info map[string]any, fallbackID string) {
		if info == nil {
			return
		}
		if _, hasVI := info["video_info"]; hasVI {
			if item, ok := parseGraphQLMediaItem(tw, info, len(tw.Media)+1); ok {
				appendMedia(item)
			}
			return
		}
		if rawVars, ok := info["variants"].([]any); ok && len(rawVars) > 0 {
			wrapped := map[string]any{
				"id_str":          fallbackID,
				"type":            "video",
				"media_url_https": firstNonEmpty(asString(info["preview_image_url"]), asString(info["original_img_url"])),
				"original_info": map[string]any{
					"width":  info["original_img_width"],
					"height": info["original_img_height"],
				},
				"video_info": map[string]any{
					"duration_millis": info["duration_millis"],
					"variants":        rawVars,
				},
			}
			if item, ok := parseGraphQLMediaItem(tw, wrapped, len(tw.Media)+1); ok {
				appendMedia(item)
			}
			return
		}
		if imgURL := asString(info["original_img_url"]); imgURL != "" && len(tw.Media) == 0 {
			w := int(asInt64(info["original_img_width"]))
			h := int(asInt64(info["original_img_height"]))
			variants := normalizeAndSortVariants(MediaPhoto, []Variant{{
				URL:    upgradeTwimgPhotoURL(imgURL),
				Width:  w,
				Height: h,
			}}, w, h)
			if len(variants) > 0 {
				id := firstNonEmpty(fallbackID, fmt.Sprintf("%s_art_%d", tw.ID, len(tw.Media)+1))
				appendMedia(MediaItem{
					ID:           id,
					TweetID:      tw.ID,
					AuthorHandle: tw.Author.ScreenName,
					Type:         MediaPhoto,
					ThumbnailURL: imgURL,
					Width:        w,
					Height:       h,
					Variants:     variants,
				})
			}
		}
	}

	if entities, ok := res["media_entities"].([]any); ok {
		for _, rawE := range entities {
			em, ok := rawE.(map[string]any)
			if !ok {
				continue
			}
			info, _ := em["media_info"].(map[string]any)
			extractInfo(info, firstNonEmpty(asString(em["media_id"]), asString(em["media_key"])))
		}
	}
	if len(tw.Media) == 0 {
		if cov, ok := res["cover_media"].(map[string]any); ok {
			info, _ := cov["media_info"].(map[string]any)
			extractInfo(info, firstNonEmpty(asString(cov["media_id"]), asString(cov["media_key"])))
		}
	}
}

func parseCardBindingValues(raw any) map[string]map[string]any {
	out := make(map[string]map[string]any)
	switch bv := raw.(type) {
	case []any:
		for _, entry := range bv {
			em, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			k := asString(em["key"])
			if k == "" {
				continue
			}
			if val, ok := em["value"].(map[string]any); ok {
				out[k] = val
			}
		}
	case map[string]any:
		for k, v := range bv {
			if vm, ok := v.(map[string]any); ok {
				out[k] = vm
			}
		}
	}
	return out
}

func cardBindingString(bindings map[string]map[string]any, key string) string {
	val, ok := bindings[key]
	if !ok || val == nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(asString(val["string_value"]), asString(val["value"])))
}

func cardBindingInt(bindings map[string]map[string]any, key string) int64 {
	val, ok := bindings[key]
	if !ok || val == nil {
		return 0
	}
	return firstPositiveInt64(asInt64(val["integer_value"]), asInt64(val["string_value"]))
}

func extractCardImage(bindings map[string]map[string]any, keys ...string) (string, int, int) {
	for _, k := range keys {
		val, ok := bindings[k]
		if !ok || val == nil {
			continue
		}
		if img, ok := val["image_value"].(map[string]any); ok {
			u := strings.TrimSpace(asString(img["url"]))
			if u != "" && !strings.Contains(u, "/player-placeholder") {
				return u, int(asInt64(img["width"])), int(asInt64(img["height"]))
			}
		}
	}
	return "", 0, 0
}

func collectUnifiedCardMediaOrder(uc map[string]any, mediaEntities map[string]any) []string {
	var ordered []string
	seen := make(map[string]bool, len(mediaEntities))
	addKey := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			return
		}
		if _, exists := mediaEntities[k]; exists {
			seen[k] = true
			ordered = append(ordered, k)
		}
	}

	if compObjs, ok := uc["component_objects"].(map[string]any); ok {
		visitComp := func(cn string) {
			cm, ok := compObjs[cn].(map[string]any)
			if !ok {
				return
			}
			data, _ := cm["data"].(map[string]any)
			if data == nil {
				return
			}
			addKey(asString(data["id"]))
			if mediaList, ok := data["media_list"].([]any); ok {
				for _, item := range mediaList {
					if im, ok := item.(map[string]any); ok {
						addKey(asString(im["id"]))
					}
				}
			}
		}

		visitedComp := make(map[string]bool, len(compObjs))
		if comps, ok := uc["components"].([]any); ok {
			for _, rawName := range comps {
				if cn := asString(rawName); cn != "" && !visitedComp[cn] {
					visitedComp[cn] = true
					visitComp(cn)
				}
			}
		}

		compNames := make([]string, 0, len(compObjs))
		for k := range compObjs {
			if !visitedComp[k] {
				compNames = append(compNames, k)
			}
		}
		sort.Strings(compNames)
		for _, cn := range compNames {
			visitComp(cn)
		}
	}

	rest := make([]string, 0, len(mediaEntities))
	for k := range mediaEntities {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(ordered, rest...)
}

func extractReferencedTweetRefs(tw *Tweet, leg, noteTweet map[string]any) []TweetRef {
	var mediaURLs []TweetRef
	var otherURLs []TweetRef
	seen := map[string]bool{tw.ID: true}
	if tw.QuotedTweet != nil && tw.QuotedTweet.ID != "" {
		seen[tw.QuotedTweet.ID] = true
	}

	scanURLs := func(raw any) {
		arr, ok := raw.([]any)
		if !ok {
			return
		}
		for _, elem := range arr {
			um, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			expanded := strings.TrimSpace(firstNonEmpty(asString(um["expanded_url"]), asString(um["url"])))
			if expanded == "" {
				continue
			}
			ref, err := ParseURL(expanded)
			if err != nil || !ref.HasTarget() {
				continue
			}
			refKey := ref.TargetKey()
			if seen[refKey] {
				continue
			}
			seen[refKey] = true
			low := strings.ToLower(expanded)
			if ref.BroadcastID != "" || strings.Contains(low, "/video/") || strings.Contains(low, "/photo/") {
				mediaURLs = append(mediaURLs, ref)
			} else {
				otherURLs = append(otherURLs, ref)
			}
		}
	}

	if ent, ok := leg["entities"].(map[string]any); ok {
		scanURLs(ent["urls"])
	}
	if noteTweet != nil {
		if ent, ok := noteTweet["entity_set"].(map[string]any); ok {
			scanURLs(ent["urls"])
		}
	}
	return append(mediaURLs, otherURLs...)
}

func parseGraphQLMediaItem(tw *Tweet, m map[string]any, idx int) (MediaItem, bool) {
	var mType MediaType
	switch strings.ToLower(asString(m["type"])) {
	case "video":
		mType = MediaVideo
	case "animated_gif", "gif":
		mType = MediaGIF
	case "photo", "image":
		mType = MediaPhoto
	default:
		if _, hasVI := m["video_info"].(map[string]any); hasVI {
			mType = MediaVideo
		} else {
			return MediaItem{}, false
		}
	}

	var origW, origH int
	if orig, ok := m["original_info"].(map[string]any); ok {
		origW = int(asInt64(orig["width"]))
		origH = int(asInt64(orig["height"]))
	}
	if origW == 0 || origH == 0 {
		if sizes, ok := m["sizes"].(map[string]any); ok {
			for _, sk := range []string{"large", "medium", "orig"} {
				if sm, ok := sizes[sk].(map[string]any); ok {
					origW = int(firstPositiveInt64(asInt64(sm["w"]), asInt64(sm["width"])))
					origH = int(firstPositiveInt64(asInt64(sm["h"]), asInt64(sm["height"])))
					if origW > 0 && origH > 0 {
						break
					}
				}
			}
		}
	}

	thumbURL := firstNonEmpty(asString(m["media_url_https"]), asString(m["media_url"]))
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
				vURL := asString(vm["url"])
				if mType == MediaVideo && strings.Contains(vURL, "/tweet_video/") && durationSec == 0 {
					mType = MediaGIF
				}
				variants = append(variants, Variant{
					URL:         vURL,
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
