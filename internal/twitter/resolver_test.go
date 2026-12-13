package twitter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantID    string
		wantUser  string
		wantShort string
		wantErr   bool
	}{
		{
			name:     "x.com standard",
			input:    "https://x.com/SpaceX/status/2121602376532742611?s=20",
			wantID:   "2121602376532742611",
			wantUser: "SpaceX",
		},
		{
			name:     "twitter.com mobile with video suffix",
			input:    "https://mobile.twitter.com/NASA/status/2105698284354367897/video/1",
			wantID:   "2105698284354367897",
			wantUser: "NASA",
		},
		{
			name:     "fxtwitter modifier subdomain",
			input:    "https://d.fxtwitter.com/egoist/status/1900000000000000001",
			wantID:   "1900000000000000001",
			wantUser: "egoist",
		},
		{
			name:     "fixupx bare domain without scheme",
			input:    "fixupx.com/user_1/status/1900000000000000002",
			wantID:   "1900000000000000002",
			wantUser: "user_1",
		},
		{
			name:     "i web status path",
			input:    "https://x.com/i/web/status/1900000000000000003",
			wantID:   "1900000000000000003",
			wantUser: "i",
		},
		{
			name:     "raw numeric tweet id",
			input:    "2121602376532742611",
			wantID:   "2121602376532742611",
			wantUser: "i",
		},
		{
			name:      "t.co shortlink",
			input:     "https://t.co/AbCdEf1234",
			wantShort: "https://t.co/AbCdEf1234",
		},
		{
			name:    "unsupported domain",
			input:   "https://example.com/user/status/2121602376532742611",
			wantErr: true,
		},
		{
			name:    "profile page without status",
			input:   "https://x.com/SpaceX",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := ParseURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %+v", tc.input, ref)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if ref.TweetID != tc.wantID || ref.ScreenName != tc.wantUser || ref.ShortURL != tc.wantShort {
				t.Fatalf("ParseURL(%q) = %+v, want id=%q user=%q short=%q",
					tc.input, ref, tc.wantID, tc.wantUser, tc.wantShort)
			}
		})
	}
}

func TestExtractRefsBatchDedup(t *testing.T) {
	input := `
		看看这个视频 https://x.com/SpaceX/status/2121602376532742611?s=46
		重复链接 https://twitter.com/SpaceX/status/2121602376532742611
		2105698284354367897
		vxtwitter.com/NASA/status/1900000000000000009
		https://t.co/xyz12345
	`
	refs := ExtractRefs(input)
	if len(refs) != 4 {
		t.Fatalf("expected 4 unique refs, got %d: %+v", len(refs), refs)
	}
	if refs[0].TweetID != "2121602376532742611" {
		t.Errorf("refs[0] = %+v", refs[0])
	}
	if refs[1].ShortURL != "https://t.co/xyz12345" {
		t.Errorf("refs[1] = %+v", refs[1])
	}
	if refs[2].TweetID != "2105698284354367897" {
		t.Errorf("refs[2] = %+v", refs[2])
	}
	if refs[3].TweetID != "1900000000000000009" {
		t.Errorf("refs[3] = %+v", refs[3])
	}
}

func TestSyndicationToken(t *testing.T) {
	// Verified against Node.js: ((Number('2105698284354367897') / 1e15) * Math.PI).toString(36).replace(/(0+|\.)/g, '')
	got := SyndicationToken("2105698284354367897")
	if got == "" || strings.ContainsAny(got, "0.") {
		t.Fatalf("invalid token format: %q", got)
	}
	// Prefix must match JS base36 output closely (allow last digit float rounding nuance if any).
	if !strings.HasPrefix(got, "53r8v5jl4") {
		t.Fatalf("SyndicationToken(2105698284354367897) = %q, want prefix 53r8v5jl4", got)
	}
}

func TestResolverFxTwitterMultiVideoGIFQuote(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 200,
			"message": "OK",
			"tweet": {
				"id": "2121602376532742611",
				"url": "https://x.com/SpaceX/status/2121602376532742611",
				"text": "Starship in orbit",
				"author": { "name": "SpaceX", "screen_name": "SpaceX" },
				"media": {
					"all": [
						{
							"id": "vid1",
							"type": "video",
							"url": "https://video.twimg.com/amplify_video/1/vid/avc1/1920x1080/hi.mp4?tag=29",
							"thumbnail_url": "https://pbs.twimg.com/thumb/1.jpg",
							"width": 1920,
							"height": 1080,
							"duration": 82.72,
							"formats": [
								{ "url": "https://video.twimg.com/amplify_video/1/pl/hls.m3u8", "container": "m3u8" },
								{ "url": "https://video.twimg.com/amplify_video/1/vid/avc1/640x360/lo.mp4?tag=29", "bitrate": 832000, "container": "mp4" },
								{ "url": "https://video.twimg.com/amplify_video/1/vid/avc1/1280x720/md.mp4?tag=29", "bitrate": 2176000, "container": "mp4" },
								{ "url": "https://video.twimg.com/amplify_video/1/vid/avc1/1920x1080/hi.mp4?tag=29", "bitrate": 10368000, "container": "mp4" }
							]
						},
						{
							"id": "gif1",
							"type": "gif",
							"url": "https://video.twimg.com/tweet_video/abc.mp4",
							"thumbnail_url": "https://pbs.twimg.com/tweet_video_thumb/abc.jpg",
							"width": 480,
							"height": 270
						}
					]
				},
				"quote": {
					"id": "2121600000000000000",
					"text": "Quoted photo",
					"author": { "name": "NASA", "screen_name": "NASA" },
					"media": {
						"all": [
							{
								"id": "ph1",
								"type": "photo",
								"url": "https://pbs.twimg.com/media/xyz.jpg",
								"width": 2048,
								"height": 1152
							}
						]
					}
				}
			}
		}`))
	}))
	defer fxSrv.Close()

	resolver := NewResolver(WithEndpoints(fxSrv.URL, fxSrv.URL, fxSrv.URL))
	tw, err := resolver.Resolve(context.Background(), "https://x.com/SpaceX/status/2121602376532742611")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if tw.Source != "FxTwitter" {
		t.Errorf("source = %q, want FxTwitter", tw.Source)
	}
	if len(tw.Media) != 2 {
		t.Fatalf("expected 2 direct media items, got %d", len(tw.Media))
	}

	vid := tw.Media[0]
	if vid.Type != MediaVideo || len(vid.Variants) != 3 {
		t.Fatalf("unexpected video item: type=%s variants=%d (%+v)", vid.Type, len(vid.Variants), vid.Variants)
	}
	if vid.Variants[0].Width != 1920 || vid.Variants[0].Height != 1080 {
		t.Errorf("best variant not sorted first: %+v", vid.Variants[0])
	}
	v720 := vid.SelectVariantByMaxHeight(720)
	if v720.Height != 720 {
		t.Errorf("SelectVariantByMaxHeight(720) = %+v, want 720p", v720)
	}
	if vid.DurationText() != "01:23" {
		t.Errorf("DurationText = %q, want 01:23", vid.DurationText())
	}

	gifItem := tw.Media[1]
	if gifItem.Type != MediaGIF {
		t.Errorf("second media type = %s, want gif", gifItem.Type)
	}

	// Verify quote tweet media extraction.
	withoutQuote := tw.AllMedia(false)
	withQuote := tw.AllMedia(true)
	if len(withoutQuote) != 2 || len(withQuote) != 3 {
		t.Fatalf("AllMedia(false)=%d AllMedia(true)=%d, want 2 and 3", len(withoutQuote), len(withQuote))
	}
	quoted := withQuote[2]
	if !quoted.FromQuote || quoted.QuoteAuthor != "NASA" || !strings.Contains(quoted.BestVariant().URL, "name=orig") {
		t.Errorf("unexpected quoted media: %+v", quoted)
	}
}

func TestResolverFallbackChainToSyndication(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":500,"message":"API_FAIL"}`, http.StatusInternalServerError)
	}))
	defer fxSrv.Close()

	vxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate vxTwitter returning HTTP 200 HTML error page.
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>Not found</body></html>"))
	}))
	defer vxSrv.Close()

	synSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == "" {
			http.Error(w, "missing token", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"__typename": "Tweet",
			"id_str": "1900000000000000099",
			"text": "Fallback works!",
			"user": { "name": "Tester", "screen_name": "tester" },
			"mediaDetails": [
				{
					"id_str": "g1",
					"type": "animated_gif",
					"media_url_https": "https://pbs.twimg.com/tweet_video_thumb/g1.jpg",
					"original_info": { "width": 400, "height": 300 },
					"video_info": {
						"variants": [
							{ "bitrate": 0, "content_type": "video/mp4", "url": "https://video.twimg.com/tweet_video/g1.mp4" }
						]
					}
				}
			]
		}`))
	}))
	defer synSrv.Close()

	resolver := NewResolver(WithEndpoints(fxSrv.URL, vxSrv.URL, synSrv.URL))
	tw, err := resolver.Resolve(context.Background(), "https://x.com/tester/status/1900000000000000099")
	if err != nil {
		t.Fatalf("fallback resolution failed: %v", err)
	}
	if tw.Source != "Syndication" {
		t.Fatalf("source = %q, want Syndication", tw.Source)
	}
	if len(tw.Media) != 1 || tw.Media[0].Type != MediaGIF {
		t.Fatalf("unexpected media from syndication: %+v", tw.Media)
	}
}
