package twitter

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var vmapMediaFileRE = regexp.MustCompile(`(?is)<MediaFile\b[^>]*>(?:\s*<!\[CDATA\[(.*?)\]\]>\s*|([^<]+))</MediaFile>`)

// ParseVMAPVariants extracts MP4/WebM/HLS video variants from a Twitter Amplify VMAP XML document
// (both <tw:videoVariant> elements and <MediaFile> fallbacks).
func ParseVMAPVariants(body []byte) []Variant {
	if len(body) == 0 {
		return nil
	}
	var out []Variant

	// 1. Parse <tw:videoVariant content_type="..." url="..." bit_rate="..."/> tags via XML decoder.
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if strings.EqualFold(se.Name.Local, "videoVariant") {
			var v Variant
			for _, attr := range se.Attr {
				switch strings.ToLower(attr.Name.Local) {
				case "url":
					raw := strings.TrimSpace(attr.Value)
					if unesc, uerr := url.QueryUnescape(raw); uerr == nil && strings.HasPrefix(unesc, "http") {
						raw = unesc
					}
					v.URL = raw
				case "content_type":
					v.ContentType = strings.TrimSpace(attr.Value)
				case "bit_rate", "bitrate":
					v.Bitrate, _ = strconv.ParseInt(strings.TrimSpace(attr.Value), 10, 64)
				}
			}
			if v.URL != "" {
				out = append(out, v)
			}
		}
	}

	// 2. Fallback: extract <MediaFile> CDATA/text URLs (often HLS or single MP4).
	for _, m := range vmapMediaFileRE.FindAllStringSubmatch(string(body), -1) {
		raw := strings.TrimSpace(m[1])
		if raw == "" {
			raw = strings.TrimSpace(html.UnescapeString(m[2]))
		}
		if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
			out = append(out, Variant{URL: raw})
		}
	}
	return out
}

// ResolveVMAPVariants fetches a public Twitter Amplify VMAP XML URL and returns normalized video variants.
func ResolveVMAPVariants(ctx context.Context, client *http.Client, vmapURL string) ([]Variant, error) {
	u, err := url.Parse(strings.TrimSpace(vmapURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("无效的 VMAP URL")
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("VMAP HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	raw := ParseVMAPVariants(body)
	return normalizeAndSortVariants(MediaVideo, raw, 0, 0), nil
}

// EnrichTweetVMAP resolves any PendingVMAPs on tw (and its QuotedTweet) into direct MediaItems.
func EnrichTweetVMAP(ctx context.Context, client *http.Client, tw *Tweet) {
	if tw == nil {
		return
	}
	if len(tw.PendingVMAPs) > 0 {
		seenURL := make(map[string]bool, len(tw.Media))
		for _, m := range tw.Media {
			for _, v := range m.Variants {
				seenURL[canonicalVariantKey(v.URL)] = true
			}
		}
		for _, ref := range tw.PendingVMAPs {
			variants, err := ResolveVMAPVariants(ctx, client, ref.URL)
			if err != nil || len(variants) == 0 {
				continue
			}
			if seenURL[canonicalVariantKey(variants[0].URL)] {
				continue
			}
			seenURL[canonicalVariantKey(variants[0].URL)] = true
			idx := len(tw.Media) + 1
			id := ref.ID
			if id == "" {
				id = fmt.Sprintf("%s_vmap_%d", tw.ID, idx)
			}
			w, h := ref.Width, ref.Height
			if w == 0 || h == 0 {
				w, h = variants[0].Width, variants[0].Height
			}
			tw.Media = append(tw.Media, MediaItem{
				ID:           id,
				TweetID:      tw.ID,
				AuthorHandle: tw.Author.ScreenName,
				Index:        idx,
				Type:         MediaVideo,
				ThumbnailURL: ref.ThumbnailURL,
				Width:        w,
				Height:       h,
				DurationSec:  ref.DurationSec,
				Variants:     variants,
			})
		}
		tw.PendingVMAPs = nil
	}
	if tw.QuotedTweet != nil {
		EnrichTweetVMAP(ctx, client, tw.QuotedTweet)
	}
}

// ParseVideoConfig extracts an optional VMAPRef (vmapUrl) and/or direct MediaItem (playbackUrl)
// from X's /1.1/videos/tweet/config/<id>.json response payload. Callers should prefer resolving
// the VMAPRef first (for multi-resolution MP4 variants) and fall back to the direct MediaItem.
func ParseVideoConfig(body []byte, tweetID, authorHandle string) (*MediaItem, *VMAPRef) {
	var parsed struct {
		Track struct {
			ContentID   string  `json:"contentId"`
			PlaybackURL string  `json:"playbackUrl"`
			VmapURL     string  `json:"vmapUrl"`
			DurationMs  float64 `json:"durationMs"`
		} `json:"track"`
		PosterImage string `json:"posterImage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, nil
	}
	durSec := parsed.Track.DurationMs / 1000.0
	thumb := strings.TrimSpace(parsed.PosterImage)
	itemID := firstNonEmpty(parsed.Track.ContentID, tweetID+"_cfg")

	var vmapRef *VMAPRef
	if vmap := strings.TrimSpace(parsed.Track.VmapURL); vmap != "" {
		vmapRef = &VMAPRef{
			ID:           itemID,
			URL:          vmap,
			ThumbnailURL: thumb,
			DurationSec:  durSec,
		}
	}

	var directItem *MediaItem
	if pb := strings.TrimSpace(parsed.Track.PlaybackURL); pb != "" {
		variants := normalizeAndSortVariants(MediaVideo, []Variant{{URL: pb}}, 0, 0)
		if len(variants) > 0 {
			directItem = &MediaItem{
				ID:           itemID,
				TweetID:      tweetID,
				AuthorHandle: authorHandle,
				Index:        1,
				Type:         MediaVideo,
				ThumbnailURL: thumb,
				Width:        variants[0].Width,
				Height:       variants[0].Height,
				DurationSec:  durSec,
				Variants:     variants,
			}
		}
	}
	return directItem, vmapRef
}
