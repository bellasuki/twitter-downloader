package twitter

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// TweetRef represents a parsed reference to a single tweet, an X/Periscope broadcast, or an unexpanded t.co shortlink.
type TweetRef struct {
	RawInput    string
	ScreenName  string
	TweetID     string
	BroadcastID string
	ShortURL    string
}

// HasTarget reports whether the ref already points to a concrete tweet or broadcast ID.
func (r TweetRef) HasTarget() bool {
	return r.TweetID != "" || r.BroadcastID != ""
}

// TargetKey returns a deduplication key identifying this ref.
func (r TweetRef) TargetKey() string {
	if r.TweetID != "" {
		return r.TweetID
	}
	if r.BroadcastID != "" {
		return "broadcast:" + r.BroadcastID
	}
	return r.ShortURL
}

var (
	statusPathRE    = regexp.MustCompile(`^/(?:(?:i/web|i|[^/]+)/)?status(?:es)?/(\d{5,22})(?:/.*)?$`)
	broadcastPathRE = regexp.MustCompile(`^/i/broadcasts/([A-Za-z0-9_-]{6,64})(?:/.*)?$`)
	periscopePathRE = regexp.MustCompile(`^/(?:w|[^/]+)/([A-Za-z0-9_-]{6,64})(?:/.*)?$`)
	rawTweetIDRE    = regexp.MustCompile(`^\d{15,22}$`)
	urlExtractRE    = regexp.MustCompile(`https?://[^\s<>"'\]\)）】，。；]+`)
	// Supported Twitter/X, broadcast/Periscope, and mirror/embed domains.
	allowedTweetHosts = map[string]bool{
		"x.com":              true,
		"www.x.com":          true,
		"mobile.x.com":       true,
		"twitter.com":        true,
		"www.twitter.com":    true,
		"mobile.twitter.com": true,
		"m.twitter.com":      true,
		"fxtwitter.com":      true,
		"www.fxtwitter.com":  true,
		"api.fxtwitter.com":  true,
		"fixupx.com":         true,
		"www.fixupx.com":     true,
		"xfixup.com":         true,
		"twittpr.com":        true,
		"vxtwitter.com":      true,
		"www.vxtwitter.com":  true,
		"api.vxtwitter.com":  true,
		"fixvx.com":          true,
		"www.fixvx.com":      true,
		"xcancel.com":        true,
		"nitter.net":         true,
	}
	periscopeHosts = map[string]bool{
		"pscp.tv":          true,
		"www.pscp.tv":      true,
		"periscope.tv":     true,
		"www.periscope.tv": true,
	}
)

// ParseURL parses a single Twitter/X URL, broadcast URL, mirror URL, t.co shortlink, or numeric tweet ID.
func ParseURL(raw string) (TweetRef, error) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.Trim(trimmed, "<>\"'()[].,;（），。；【】")
	if trimmed == "" {
		return TweetRef{}, fmt.Errorf("链接不能为空")
	}

	if rawTweetIDRE.MatchString(trimmed) {
		return TweetRef{
			RawInput:   trimmed,
			ScreenName: "i",
			TweetID:    trimmed,
		}, nil
	}

	candidate := trimmed
	if !strings.Contains(candidate, "://") && looksLikeTweetDomain(candidate) {
		candidate = "https://" + candidate
	}

	u, err := url.Parse(candidate)
	if err != nil || u.Host == "" {
		return TweetRef{}, fmt.Errorf("无法识别的推文或直播链接: %s", trimmed)
	}

	host := strings.ToLower(u.Hostname())
	if host == "t.co" && len(strings.Trim(u.Path, "/")) > 0 {
		return TweetRef{
			RawInput: trimmed,
			ShortURL: u.String(),
		}, nil
	}

	if periscopeHosts[host] {
		if m := periscopePathRE.FindStringSubmatch(u.Path); len(m) == 2 {
			return TweetRef{
				RawInput:    trimmed,
				ScreenName:  "i",
				BroadcastID: m[1],
			}, nil
		}
		return TweetRef{}, fmt.Errorf("链接中未找到有效的直播 ID: %s", trimmed)
	}

	if !isSupportedHost(host) {
		return TweetRef{}, fmt.Errorf("不支持的域名 %q（仅支持 x.com / twitter.com / pscp.tv / fxtwitter / vxtwitter / t.co）", host)
	}

	if bm := broadcastPathRE.FindStringSubmatch(u.Path); len(bm) == 2 {
		return TweetRef{
			RawInput:    trimmed,
			ScreenName:  "i",
			BroadcastID: bm[1],
		}, nil
	}

	m := statusPathRE.FindStringSubmatch(u.Path)
	if len(m) != 2 {
		return TweetRef{}, fmt.Errorf("链接中未找到有效的推文或直播 ID: %s", trimmed)
	}

	screenName := extractScreenName(u.Path)
	return TweetRef{
		RawInput:   trimmed,
		ScreenName: screenName,
		TweetID:    m[1],
	}, nil
}

// ExtractRefs extracts all unique Twitter/X links, broadcast links, or standalone tweet IDs from multi-line or free-form text.
func ExtractRefs(input string) []TweetRef {
	var refs []TweetRef
	seen := make(map[string]bool)

	addRef := func(ref TweetRef) {
		key := ref.TargetKey()
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		refs = append(refs, ref)
	}

	// First scan explicit http(s) URLs anywhere inside the text.
	for _, match := range urlExtractRE.FindAllString(input, -1) {
		if ref, err := ParseURL(match); err == nil {
			addRef(ref)
		}
	}

	// Also scan whitespace-separated tokens to catch bare domains (x.com/...) or raw tweet IDs.
	for _, field := range strings.Fields(input) {
		if strings.HasPrefix(strings.ToLower(field), "http://") || strings.HasPrefix(strings.ToLower(field), "https://") {
			continue
		}
		if ref, err := ParseURL(field); err == nil {
			addRef(ref)
		}
	}
	return refs
}

func looksLikeTweetDomain(s string) bool {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 {
		return false
	}
	host := strings.ToLower(s[:slash])
	return host == "t.co" || periscopeHosts[host] || isSupportedHost(host)
}

func isSupportedHost(host string) bool {
	if allowedTweetHosts[host] {
		return true
	}
	// Support FxEmbed modifier subdomains such as d.fxtwitter.com / g.fixupx.com.
	for _, suffix := range []string{".fxtwitter.com", ".fixupx.com", ".vxtwitter.com", ".fixvx.com"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func extractScreenName(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 3 && (parts[1] == "status" || parts[1] == "statuses") && parts[0] != "i" {
		return parts[0]
	}
	return "i"
}
