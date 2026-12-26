package twitter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseBroadcastURLsAndExtractRefs(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://x.com/i/broadcasts/2PORONnBBLPAPO", "2PORONnBBLPAPO"},
		{"https://twitter.com/i/broadcasts/1vAxRvQAbCdEf?s=20", "1vAxRvQAbCdEf"},
		{"https://mobile.x.com/i/broadcasts/2PORONnBBLPAPO/", "2PORONnBBLPAPO"},
		{"x.com/i/broadcasts/2PORONnBBLPAPO", "2PORONnBBLPAPO"},
		{"https://www.pscp.tv/w/1LyxBqZ12345", "1LyxBqZ12345"},
		{"https://periscope.tv/w/1LyxBqZ12345", "1LyxBqZ12345"},
	}

	for _, tc := range cases {
		ref, err := ParseURL(tc.raw)
		if err != nil {
			t.Fatalf("ParseURL(%q) returned error: %v", tc.raw, err)
		}
		if ref.BroadcastID != tc.want || ref.TweetID != "" || !ref.HasTarget() {
			t.Fatalf("ParseURL(%q) = %+v, want BroadcastID=%q", tc.raw, ref, tc.want)
		}
	}

	// ExtractRefs deduplicates repeated broadcast URLs and handles Chinese punctuation.
	mixed := "看这个直播回放（https://x.com/i/broadcasts/2PORONnBBLPAPO），还有同场链接 https://www.pscp.tv/w/2PORONnBBLPAPO 和推文 https://x.com/SpaceX/status/2121602376532742611。"
	refs := ExtractRefs(mixed)
	if len(refs) != 2 {
		t.Fatalf("expected 2 unique refs (1 broadcast + 1 tweet), got %d: %+v", len(refs), refs)
	}
	if refs[0].BroadcastID != "2PORONnBBLPAPO" || refs[1].TweetID != "2121602376532742611" {
		t.Fatalf("unexpected ExtractRefs order/values: %+v", refs)
	}
}

func TestParseBroadcastQueryAndLiveVideoStreamStatus(t *testing.T) {
	queryJSON := []byte(`{
		"data": {
			"broadcast": {
				"id": "2PORONnBBLPAPO",
				"media_key": "28_2004512345678901234",
				"status": "Live Q&A Replay",
				"state": "ENDED",
				"available_for_replay": true,
				"image_url": "https://pbs.twimg.com/media/broadcast_cover.jpg",
				"width": 1280,
				"height": 720,
				"start_time": 1766700000000,
				"end_time": 1766704215000,
				"user_results": {
					"result": {
						"legacy": {
							"name": "Demo Host",
							"screen_name": "demohost",
							"profile_image_url_https": "https://pbs.twimg.com/profile_images/1/a.jpg"
						}
					}
				}
			}
		}
	}`)

	info, err := ParseBroadcastQueryJSON(queryJSON, "fallback")
	if err != nil {
		t.Fatalf("ParseBroadcastQueryJSON failed: %v", err)
	}
	if info.BroadcastID != "2PORONnBBLPAPO" || info.MediaKey != "28_2004512345678901234" {
		t.Fatalf("unexpected IDs: %+v", info)
	}
	if !info.AvailableForReplay || info.State != "ENDED" {
		t.Fatalf("unexpected replay/state: %+v", info)
	}
	if info.Author.ScreenName != "demohost" || info.Author.Name != "Demo Host" {
		t.Fatalf("unexpected author: %+v", info.Author)
	}
	if info.DurationSec != 4215 {
		t.Fatalf("expected DurationSec=4215, got %v", info.DurationSec)
	}

	streamJSON := []byte(`{
		"source": {
			"location": "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/master_dynamic_1.m3u8?type=replay",
			"noRedirectPlaybackUrl": "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/master_dynamic_noredir.m3u8?type=replay",
			"status": "LIVE_PUBLIC",
			"streamType": "HLS"
		}
	}`)
	pb, st, err := ParseLiveVideoStreamStatus(streamJSON)
	if err != nil {
		t.Fatalf("ParseLiveVideoStreamStatus failed: %v", err)
	}
	if st != "LIVE_PUBLIC" || !strings.Contains(pb, "master_dynamic_noredir.m3u8") {
		t.Fatalf("unexpected live stream result: url=%q status=%q", pb, st)
	}

	// Verify > 1 hour broadcast duration formats cleanly as H:MM:SS.
	tw := BuildBroadcastTweet(info, nil, "X 登录态 · 直播回放")
	info.PlaybackURL = pb
	tw = BuildBroadcastTweet(info, nil, "X 登录态 · 直播回放")
	if len(tw.Media) != 1 || tw.Media[0].DurationText() != "1:10:15" {
		t.Fatalf("unexpected broadcast tweet media/duration: %+v", tw.Media)
	}
	if !tw.Media[0].Variants[0].IsHLS() {
		t.Fatalf("expected HLS variant, got %+v", tw.Media[0].Variants[0])
	}
}

func TestParseHLSMasterVariantsAndPublicBroadcastResolution(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/accessVideoPublic":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"replay_url": "` + srv.URL + `/Transcoding/v1/hls/abc/master_dynamic.m3u8?type=replay",
				"broadcast": {
					"id": "2PORONnBBLPAPO",
					"status": "Starship Live Replay",
					"state": "ENDED",
					"username": "SpaceX",
					"user_display_name": "SpaceX",
					"image_url": "https://pbs.twimg.com/media/cover.jpg",
					"width": 1920,
					"height": 1080,
					"available_for_replay": true
				}
			}`))
		case "/Transcoding/v1/hls/abc/master_dynamic.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte(`#EXTM3U
#EXT-X-VERSION:3
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud0",NAME="Main",DEFAULT=YES,URI="audio_128k.m3u8?type=replay"
#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=854x480,CODECS="avc1.4d401f,mp4a.40.2"
playlist_480p.m3u8?type=replay
#EXT-X-STREAM-INF:BANDWIDTH=4800000,RESOLUTION=1920x1080,CODECS="avc1.640028,mp4a.40.2",AUDIO="aud0"
playlist_1080p.m3u8?type=replay
#EXT-X-STREAM-INF:BANDWIDTH=2600000,RESOLUTION=1280x720,CODECS="avc1.64001f,mp4a.40.2"
playlist_720p.m3u8?type=replay
`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tw, err := resolveBroadcastPublicWithBase(context.Background(), srv.Client(), srv.URL, "2PORONnBBLPAPO")
	if err != nil {
		t.Fatalf("resolveBroadcastPublicWithBase failed: %v", err)
	}
	if tw.ID != "broadcast_2PORONnBBLPAPO" || tw.Author.ScreenName != "SpaceX" || tw.Text != "Starship Live Replay" {
		t.Fatalf("unexpected broadcast tweet metadata: %+v", tw)
	}
	if len(tw.Media) != 1 || len(tw.Media[0].Variants) != 3 {
		t.Fatalf("expected 3 expanded HLS resolution variants, got %+v", tw.Media)
	}
	top := tw.Media[0].Variants[0]
	if top.Width != 1920 || top.Height != 1080 || !strings.HasSuffix(top.URL, "/playlist_1080p.m3u8?type=replay") {
		t.Fatalf("expected 1080p variant first, got %+v", top)
	}
	if !strings.HasSuffix(top.AudioURL, "/audio_128k.m3u8?type=replay") {
		t.Fatalf("expected separate AUDIO track URI attached, got %q", top.AudioURL)
	}
	if !strings.Contains(top.Label, "1080p") || !strings.Contains(top.Label, "HLS") {
		t.Fatalf("unexpected HLS variant label: %q", top.Label)
	}

	// Verify *.pscp.tv network diagnostic error message.
	diagErr := FormatBroadcastNetworkError("prod-fastly-p.video.pscp.tv", context.DeadlineExceeded)
	if !strings.Contains(diagErr.Error(), "pscp.tv") || !strings.Contains(diagErr.Error(), "代理") {
		t.Fatalf("expected actionable *.pscp.tv proxy diagnostic, got: %v", diagErr)
	}
}

func TestGraphQLBroadcastCardAndURLExtraction(t *testing.T) {
	payload := []byte(`{
		"data": {
			"threaded_conversation_with_injections_v2": {
				"instructions": [{
					"type": "TimelineAddEntries",
					"entries": [{
						"entryId": "tweet-2135000000000000001",
						"content": {
							"itemContent": {
								"tweet_results": {
									"result": {
										"__typename": "Tweet",
										"rest_id": "2135000000000000001",
										"core": {
											"user_results": {
												"result": {
													"legacy": {"name": "LiveHost", "screen_name": "livehost"}
												}
											}
										},
										"legacy": {
											"id_str": "2135000000000000001",
											"full_text": "Watch our live stream replay https://t.co/live123",
											"entities": {
												"urls": [
													{"url": "https://t.co/live123", "expanded_url": "https://x.com/i/broadcasts/2PORONnBBLPAPO"}
												]
											}
										},
										"card": {
											"legacy": {
												"name": "745291183405076480:broadcast",
												"binding_values": [
													{"key": "id", "value": {"string_value": "2PORONnBBLPAPO"}},
													{"key": "broadcast_media_key", "value": {"string_value": "28_9876543210"}},
													{"key": "broadcast_title", "value": {"string_value": "Live Q&A Replay"}},
													{"key": "broadcast_width", "value": {"string_value": "1280"}},
													{"key": "broadcast_height", "value": {"string_value": "720"}},
													{"key": "broadcast_thumbnail_original", "value": {"image_value": {"url": "https://pbs.twimg.com/media/bthumb.jpg", "width": 1280, "height": 720}}}
												]
											}
										}
									}
								}
							}
						}
					}]
				}]
			}
		}
	}`)

	tweets, _, _, err := ParseGraphQLTimeline(payload, true)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if len(tweets) != 1 {
		t.Fatalf("expected 1 tweet, got %d", len(tweets))
	}
	tw := tweets[0]
	if len(tw.PendingBroadcasts) != 1 {
		t.Fatalf("expected 1 PendingBroadcast from card, got %+v", tw.PendingBroadcasts)
	}
	bc := tw.PendingBroadcasts[0]
	if bc.BroadcastID != "2PORONnBBLPAPO" || bc.MediaKey != "28_9876543210" || bc.Width != 1280 || bc.Height != 720 {
		t.Fatalf("unexpected PendingBroadcast: %+v", bc)
	}
	if len(tw.ReferencedTweetRefs) != 1 || tw.ReferencedTweetRefs[0].BroadcastID != "2PORONnBBLPAPO" {
		t.Fatalf("expected referenced broadcast ref from entities.urls, got %+v", tw.ReferencedTweetRefs)
	}
}

func TestParseBroadcastQueryDecodesRelayNodeID(t *testing.T) {
	// Real X GraphQL BroadcastQuery returns Base64 Relay Node ID "Broadcast:2PORONnBBLPAPO" in "id".
	queryJSON := []byte(`{
		"data": {
			"broadcast": {
				"id": "QnJvYWRjYXN0OjJQT1JPTm5CQkxQQVBP",
				"media_key": "28_2004512345678901234",
				"state": "ENDED",
				"available_for_replay": true,
				"username": "rute_la_belle"
			}
		}
	}`)

	// Even without fallbackID, Base64 Relay ID must decode cleanly to "2PORONnBBLPAPO".
	info, err := ParseBroadcastQueryJSON(queryJSON, "")
	if err != nil {
		t.Fatalf("ParseBroadcastQueryJSON failed: %v", err)
	}
	if info.BroadcastID != "2PORONnBBLPAPO" {
		t.Fatalf("BroadcastID = %q, want 2PORONnBBLPAPO", info.BroadcastID)
	}

	// Defense-in-depth: BuildBroadcastTweet also normalizes raw Relay IDs if populated directly.
	tw := BuildBroadcastTweet(&BroadcastInfo{
		BroadcastID: "QnJvYWRjYXN0OjJQT1JPTm5CQkxQQVBP",
		Author:      Author{ScreenName: "rute_la_belle"},
		PlaybackURL: "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/master.m3u8",
	}, nil, "X 登录态 · 直播回放")
	if tw.ID != "broadcast_2PORONnBBLPAPO" || len(tw.Media) != 1 || tw.Media[0].TweetID != "2PORONnBBLPAPO" {
		t.Fatalf("BuildBroadcastTweet did not normalize Relay ID: id=%q media=%+v", tw.ID, tw.Media)
	}
}

func TestParseHLSMasterVariantsRootRelativePeriscopePaths(t *testing.T) {
	masterURL := "https://prod-fastly-p.video.pscp.tv/Transcoding/v1/hls/abc/master_dynamic_1.m3u8?type=replay"
	body := []byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=8000000,RESOLUTION=1920x1080\n/b/Transcoding/v1/hls/abc/playlist_1080p.m3u8?type=replay\n")
	vars := ParseHLSMasterVariants(masterURL, body)
	if len(vars) != 1 {
		t.Fatalf("expected 1 variant, got %d", len(vars))
	}
	want := "https://prod-fastly-p.video.pscp.tv/b/Transcoding/v1/hls/abc/playlist_1080p.m3u8?type=replay"
	if vars[0].URL != want {
		t.Fatalf("root-relative HLS URL = %q, want %q", vars[0].URL, want)
	}
}
