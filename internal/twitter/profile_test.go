package twitter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestParseAccountHandle(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"@SpaceX", "SpaceX", false},
		{"SpaceX", "SpaceX", false},
		{"https://x.com/NASA/media", "NASA", false},
		{"https://twitter.com/elonmusk?s=20", "elonmusk", false},
		{"x.com/egoist", "egoist", false},
		{"id:34743251", "id:34743251", false},
		{"", "", true},
		{"https://x.com/home", "", true},
		{"https://example.com/SpaceX", "", true},
	}

	for _, tc := range tests {
		got, err := ParseAccountHandle(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseAccountHandle(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseAccountHandle(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestFetchAccountMediaMock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/2/profile/SpaceX":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"user": {
					"id": "34743251",
					"name": "SpaceX",
					"screen_name": "SpaceX",
					"followers": 41857908,
					"media_count": 4860,
					"description": "Making life multiplanetary",
					"avatar_url": "https://pbs.twimg.com/profile_images/1/a_normal.jpg",
					"verification": { "verified": true }
				}
			}`))
		case "/2/profile/SpaceX/media":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"cursor": { "top": "T1", "bottom": "CURSOR_NEXT_2" },
				"results": [
					{
						"type": "status",
						"id": "2131794819584491979",
						"url": "https://x.com/SpaceX/status/2131794819584491979",
						"text": "Static fire Booster 23",
						"created_timestamp": 1797094466,
						"likes": 14589,
						"reposts": 1791,
						"views": 2396001,
						"author": { "name": "SpaceX", "screen_name": "SpaceX" },
						"media": {
							"all": [
								{
									"id": "m1",
									"type": "video",
									"url": "https://video.twimg.com/amplify_video/1/vid/avc1/1920x1080/v.mp4",
									"thumbnail_url": "https://pbs.twimg.com/thumb/1.jpg",
									"width": 1920,
									"height": 1080,
									"duration": 31.1,
									"formats": [
										{ "url": "https://video.twimg.com/amplify_video/1/vid/avc1/1280x720/v.mp4", "bitrate": 2176000, "container": "mp4" },
										{ "url": "https://video.twimg.com/amplify_video/1/vid/avc1/1920x1080/v.mp4", "bitrate": 10368000, "container": "mp4" }
									]
								}
							]
						}
					}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := NewResolver(WithEndpoints(srv.URL, srv.URL, srv.URL))
	page, err := res.FetchAccountMedia(context.Background(), "@SpaceX", "", 20)
	if err != nil {
		t.Fatalf("FetchAccountMedia failed: %v", err)
	}
	if page.Profile == nil || !page.Profile.Verified || page.Profile.Followers != 41857908 {
		t.Fatalf("unexpected profile: %+v", page.Profile)
	}
	if page.NextCursor != "CURSOR_NEXT_2" {
		t.Fatalf("NextCursor = %q, want CURSOR_NEXT_2", page.NextCursor)
	}
	if len(page.Tweets) != 1 || page.Tweets[0].Likes != 14589 || page.Tweets[0].Views != 2396001 {
		t.Fatalf("unexpected tweets: %+v", page.Tweets)
	}
	if len(page.Tweets[0].Media) != 1 || len(page.Tweets[0].Media[0].Variants) != 2 {
		t.Fatalf("unexpected media variants: %+v", page.Tweets[0].Media)
	}
}

func TestFetchAccountMediaStatusesFallbackPagination(t *testing.T) {
	var seenPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/2/profile/demo":
			_, _ = w.Write([]byte(`{"code":200,"user":{"id":"1","name":"Demo","screen_name":"demo","media_count":99}}`))
		case "/2/profile/demo/media":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":404,"results":[]}`))
		case "/2/profile/demo/statuses":
			if r.URL.Query().Get("cursor") == "" {
				_, _ = w.Write([]byte(`{
					"code": 200,
					"cursor": {"bottom": "ST_CUR_2"},
					"results": [{
						"id": "901",
						"text": "page 1",
						"author": {"name": "Demo", "screen_name": "demo"},
						"media": {"all": [{"id": "m901", "type": "video", "width": 1920, "height": 1080, "formats": [{"url": "https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/1280x720/a.mp4", "bitrate": 2176000, "container": "mp4"}]}]}
					}]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"code": 200,
				"cursor": {"bottom": ""},
				"results": [{
					"id": "902",
					"text": "page 2",
					"author": {"name": "Demo", "screen_name": "demo"},
					"media": {"all": [{"id": "m902", "type": "video", "width": 1920, "height": 1080, "formats": [{"url": "https://video.twimg.com/ext_tw_video/2/pu/vid/avc1/1280x720/b.mp4", "bitrate": 2176000, "container": "mp4"}]}]}
				}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := NewResolver(WithEndpoints(srv.URL, srv.URL, srv.URL))
	p1, err := res.FetchAccountMedia(context.Background(), "demo", "", 80)
	if err != nil {
		t.Fatalf("page 1 failed: %v", err)
	}
	if len(p1.Tweets) != 1 || p1.NextCursor != "statuses|ST_CUR_2" {
		t.Fatalf("unexpected page 1: tweets=%d cursor=%q", len(p1.Tweets), p1.NextCursor)
	}
	// Verify ResolutionText reflects actual downloadable 1280x720 rather than original_info 1920x1080.
	if got := p1.Tweets[0].Media[0].ResolutionText(); got != "1280×720" {
		t.Fatalf("ResolutionText() = %q, want 1280×720", got)
	}

	p2, err := res.FetchAccountMedia(context.Background(), "demo", p1.NextCursor, 80)
	if err != nil {
		t.Fatalf("page 2 statuses pagination failed: %v", err)
	}
	if len(p2.Tweets) != 1 || p2.Tweets[0].ID != "902" {
		t.Fatalf("unexpected page 2: %+v", p2.Tweets)
	}
}

func TestLiveFetchAccountMedia(t *testing.T) {
	if os.Getenv("LIVE_TWITTER_TEST") != "1" {
		t.Skip("set LIVE_TWITTER_TEST=1 to run live account media test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res := NewResolver()
	page, err := res.FetchAccountMedia(ctx, "@SpaceX", "", 10)
	if err != nil {
		t.Fatalf("live FetchAccountMedia failed: %v", err)
	}
	if page.Profile == nil || len(page.Tweets) == 0 {
		t.Fatalf("expected profile and media tweets, got profile=%+v tweets=%d", page.Profile, len(page.Tweets))
	}
	t.Logf("Fetched @%s (%s followers): %d media tweets, nextCursor=%v",
		page.Profile.ScreenName, FormatCount(page.Profile.Followers), len(page.Tweets), page.NextCursor != "")
}
