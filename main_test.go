package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/app"
	"twitter-downloader/internal/twitter"
)

func TestMainAppViewAndMenu(t *testing.T) {
	var minimized, toggledMax, closed bool
	application := app.New(app.Options{
		OutputDir: t.TempDir(),
		Platform: app.PlatformHooks{
			CustomChrome:   true,
			MinimizeWindow: func() { minimized = true },
			ToggleMaximize: func() bool { toggledMax = true; return true },
			CloseWindow:    func() { closed = true },
		},
	})

	menu := buildMenu(application)
	if menu == nil {
		t.Fatal("buildMenu returned nil")
	}

	tt := ui.NewTester(application.View, 1180, 780)
	defer tt.Close()

	for _, want := range []string{"XFlow", "v2.3.2", "链接解析", "账号抓取", "下载队列", "登录 X", "解析链接"} {
		if !tt.HasText(want) {
			t.Errorf("expected %q in view, got texts: %q", want, tt.Texts())
		}
	}

	// Verify custom frameless window caption buttons dispatch to platform hooks.
	if err := tt.Click("最小化"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("最大化"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("关闭窗口"); err != nil {
		t.Fatal(err)
	}
	if !minimized || !toggledMax || !closed {
		t.Errorf("custom caption hooks not triggered: min=%v max=%v close=%v", minimized, toggledMax, closed)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects detected: %v", se)
	}
}

func TestIsGraphQLRateLimited(t *testing.T) {
	if !isGraphQLRateLimited(`{"errors":[{"message":"Rate limit exceeded","code":88}]}`) {
		t.Error("expected code 88 payload to be detected as rate limited")
	}
	if !isGraphQLRateLimited(`{"errors":[{"code": 88}]}`) {
		t.Error("expected spaced code 88 payload to be detected as rate limited")
	}
	if isGraphQLRateLimited(`{"data":{"user":{"result":{}}}}`) {
		t.Error("normal GraphQL payload should not be flagged as rate limited")
	}
}

func TestFormatFirstPageFailureAndAuthURL(t *testing.T) {
	if isXAuthExpiredURL("about:blank") || isXAuthExpiredURL("") {
		t.Error("about:blank must not be treated as expired auth during initial worker navigation")
	}
	if !isXLoginFlowURL("about:blank") {
		t.Error("about:blank should remain login-flow-pending for OpenLogin polling")
	}
	if !isXAuthExpiredURL("https://x.com/i/flow/login?redirect_after_login=%2FAnaimiya") {
		t.Error("login redirect URL must trigger ErrAuthExpired")
	}

	err := formatFirstPageFailure("anaimiya", nil, pageDiagnosis{
		EmptyHeader: "Age-restricted adult content",
		EmptyBody:   "To view this media, update your settings.",
	})
	if err == nil || !strings.Contains(err.Error(), "敏感/年龄限制") || !strings.Contains(err.Error(), "打开此 X 页面查看") {
		t.Fatalf("unexpected age-restriction error: %v", err)
	}

	err = formatFirstPageFailure("anaimiya", nil, pageDiagnosis{
		SeenOps: []string{"UserByScreenName"},
	})
	if err == nil || !strings.Contains(err.Error(), "UserByScreenName") {
		t.Fatalf("expected seenOps diagnostic hint, got: %v", err)
	}
}

func TestProfileAndDocTargetMatching(t *testing.T) {
	if docURLMatchesTarget("about:blank", "linsivvi303") {
		t.Error("about:blank should not match target doc URL")
	}
	if !docURLMatchesTarget("https://x.com/linsivvi303/media", "linsivvi303") {
		t.Error("expected /linsivvi303/media to match")
	}
	if !docURLMatchesTarget("https://x.com/linsivvi303", "id:123456") {
		t.Error("expected id: handle to match committed x.com URL")
	}
	if !urlTargetsHandle("https://x.com/i/api/graphql/abc/UserByScreenName?variables=%7B%22screen_name%22%3A%22linsivvi303%22%7D", "linsivvi303") {
		t.Error("expected URL-encoded screen_name query to match target handle")
	}
	if urlTargetsHandle("https://x.com/i/api/graphql/abc/UserByScreenName?variables=%7B%22screen_name%22%3A%22other_user%22%7D", "linsivvi303") {
		t.Error("unrelated UserByScreenName URL should not match target handle")
	}
}

func TestAttachConfigAndReferencedMedia(t *testing.T) {
	tw := &twitter.Tweet{
		ID:     "2133821692942463447",
		Author: twitter.Author{ScreenName: "FTWilms"},
	}
	attachConfigMedia(tw, &twitter.MediaItem{
		ID:   "cfg_1",
		Type: twitter.MediaVideo,
		Variants: []twitter.Variant{
			{URL: "https://video.twimg.com/amplify_video/2117546024722157568/vid/avc1/1080x1920/demo.mp4", Container: "mp4"},
		},
	})
	if len(tw.Media) != 1 || tw.Media[0].TweetID != tw.ID || tw.Media[0].AuthorHandle != "FTWilms" || tw.Media[0].Index != 1 {
		t.Fatalf("unexpected attached config media: %+v", tw.Media)
	}

	sub := &twitter.Tweet{
		ID:     "2117546024722157568",
		Author: twitter.Author{ScreenName: "orig_creator"},
		Media: []twitter.MediaItem{
			{
				ID:           "m_orig",
				TweetID:      "2117546024722157568",
				AuthorHandle: "orig_creator",
				Index:        1,
				Type:         twitter.MediaVideo,
				Variants:     []twitter.Variant{{URL: "https://video.twimg.com/amplify_video/2117546024722157568/vid/avc1/1080x1920/demo.mp4"}},
			},
		},
	}

	twEmbed := &twitter.Tweet{ID: "9001", Author: twitter.Author{ScreenName: "reposter"}}
	if !attachReferencedMedia(twEmbed, sub, twitter.TweetRef{RawInput: "https://x.com/orig_creator/status/2117546024722157568/video/1", TweetID: sub.ID}) {
		t.Fatal("expected /video/1 referenced tweet to attach directly to twEmbed.Media")
	}
	if len(twEmbed.Media) != 1 || twEmbed.QuotedTweet != nil {
		t.Fatalf("expected direct media without quote wrapper for /video/1 ref, got media=%d quote=%v", len(twEmbed.Media), twEmbed.QuotedTweet)
	}

	twPlain := &twitter.Tweet{ID: "9002", Author: twitter.Author{ScreenName: "quoter"}}
	if !attachReferencedMedia(twPlain, sub, twitter.TweetRef{RawInput: "https://x.com/orig_creator/status/2117546024722157568", TweetID: sub.ID}) {
		t.Fatal("expected plain /status/ referenced tweet to attach as QuotedTweet")
	}
	if len(twPlain.Media) != 0 || twPlain.QuotedTweet != sub {
		t.Fatalf("expected QuotedTweet attachment for plain status ref, got media=%d quote=%v", len(twPlain.Media), twPlain.QuotedTweet)
	}

	twBC := &twitter.Tweet{ID: "9003", Author: twitter.Author{ScreenName: "host"}}
	bcSub := &twitter.Tweet{
		ID:     "broadcast_2PORONnBBLPAPO",
		Author: twitter.Author{ScreenName: "host"},
		Media: []twitter.MediaItem{{
			ID:       "28_123",
			Type:     twitter.MediaVideo,
			Variants: []twitter.Variant{{URL: "https://prod-fastly-p.video.pscp.tv/master.m3u8", Container: "m3u8"}},
		}},
	}
	if !attachReferencedMedia(twBC, bcSub, twitter.TweetRef{RawInput: "https://x.com/i/broadcasts/2PORONnBBLPAPO", BroadcastID: "2PORONnBBLPAPO"}) {
		t.Fatal("expected broadcast ref to attach directly onto tweet media")
	}
	if len(twBC.Media) != 1 || twBC.QuotedTweet != nil {
		t.Fatalf("expected direct broadcast media attachment without quote wrapper, got media=%d quote=%v", len(twBC.Media), twBC.QuotedTweet)
	}
}

func TestBroadcastSessionHelpersAndPreloadJS(t *testing.T) {
	for _, line := range strings.Split(xPreloadJS, "\n") {
		if strings.Contains(line, "const ignoredOpsRe") {
			if strings.Contains(line, "|Broadcast|") || strings.Contains(line, "|LiveEvent|") {
				t.Fatalf("xPreloadJS ignoredOpsRe must not filter out Broadcast or LiveEvent: %s", line)
			}
		}
	}
	for _, want := range []string{"BroadcastQuery", "/live_video_stream/status/", "fetchLiveStream"} {
		if !strings.Contains(xPreloadJS, want) {
			t.Fatalf("xPreloadJS missing expected broadcast capture hook %q", want)
		}
	}

	pb, st, _ := parseLiveStreamEvent(capturedEvent{
		Kind:   "live_stream",
		Status: 200,
		Body:   `{"source":{"noRedirectPlaybackUrl":"https://prod-fastly-p.video.pscp.tv/a/master.m3u8?type=replay","status":"LIVE_PUBLIC"}}`,
	}, "2PORONnBBLPAPO")
	if st != "LIVE_PUBLIC" || !strings.Contains(pb, "master.m3u8") {
		t.Fatalf("parseLiveStreamEvent unexpected output: pb=%q st=%q", pb, st)
	}
}
