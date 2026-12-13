package twitter

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveResolveSpaceXVideo exercises the live FxTwitter/vxTwitter/Syndication chain.
// Run explicitly with LIVE_TWITTER_TEST=1 go test -v ./internal/twitter -run TestLive.
func TestLiveResolveSpaceXVideo(t *testing.T) {
	if os.Getenv("LIVE_TWITTER_TEST") != "1" {
		t.Skip("set LIVE_TWITTER_TEST=1 to run live network resolution tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	resolver := NewResolver()
	tw, err := resolver.Resolve(ctx, "https://x.com/SpaceX/status/2121602376532742611")
	if err != nil {
		t.Fatalf("live resolve failed: %v", err)
	}
	if len(tw.Media) == 0 {
		t.Fatalf("expected media in SpaceX video tweet, got none (source=%s)", tw.Source)
	}
	t.Logf("Resolved via %s: @%s, %d media items, top variant: %s",
		tw.Source, tw.Author.ScreenName, len(tw.Media), tw.Media[0].BestVariant().Label)
}
