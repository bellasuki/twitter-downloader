package twitter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	defaultFxBaseURL          = "https://api.fxtwitter.com"
	defaultVxBaseURL          = "https://api.vxtwitter.com"
	defaultSyndicationBaseURL = "https://cdn.syndication.twimg.com/tweet-result"
	defaultUserAgent          = "MyGoTwitterDownloader/1.0 (+https://mygo.run)"
)

// ResolverOption customizes a Resolver.
type ResolverOption func(*Resolver)

// WithHTTPClient overrides the HTTP client used by the Resolver.
func WithHTTPClient(c *http.Client) ResolverOption {
	return func(r *Resolver) {
		if c != nil {
			r.httpClient = c
		}
	}
}

// WithEndpoints overrides the API base URLs (useful for testing or custom mirrors).
func WithEndpoints(fxBase, vxBase, syndicationBase string) ResolverOption {
	return func(r *Resolver) {
		if fxBase != "" {
			r.fxBaseURL = fxBase
		}
		if vxBase != "" {
			r.vxBaseURL = vxBase
		}
		if syndicationBase != "" {
			r.syndicationBaseURL = syndicationBase
		}
	}
}

// Resolver fetches Twitter/X tweet metadata and media URLs using a multi-source fallback chain:
// 1. FxTwitter API (richest multi-resolution video formats, GIFs, photos, quotes)
// 2. vxTwitter API (independent fallback)
// 3. Twitter Syndication API (official auth-free embed endpoint)
type Resolver struct {
	httpClient         *http.Client
	fxBaseURL          string
	vxBaseURL          string
	syndicationBaseURL string
	userAgent          string
}

// NewResolver creates a Resolver with sensible defaults and timeouts.
func NewResolver(opts ...ResolverOption) *Resolver {
	r := &Resolver{
		httpClient: &http.Client{
			Timeout: 20 * time.Second,
		},
		fxBaseURL:          defaultFxBaseURL,
		vxBaseURL:          defaultVxBaseURL,
		syndicationBaseURL: defaultSyndicationBaseURL,
		userAgent:          defaultUserAgent,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// Resolve parses rawInput (a single URL, t.co shortlink, or tweet ID) and retrieves the tweet.
func (r *Resolver) Resolve(ctx context.Context, rawInput string) (*Tweet, error) {
	ref, err := ParseURL(rawInput)
	if err != nil {
		return nil, err
	}
	return r.ResolveRef(ctx, ref)
}

// ResolveRef resolves an already-parsed TweetRef (tweet or broadcast), expanding t.co shortlinks if needed.
func (r *Resolver) ResolveRef(ctx context.Context, ref TweetRef) (*Tweet, error) {
	if !ref.HasTarget() && ref.ShortURL != "" {
		expanded, err := r.expandShortURL(ctx, ref.ShortURL)
		if err != nil {
			return nil, fmt.Errorf("展开短链接失败 (%s): %w", ref.ShortURL, err)
		}
		ref = expanded
	}
	if ref.BroadcastID != "" {
		return ResolveBroadcastPublic(ctx, r.httpClient, ref.BroadcastID)
	}
	if ref.TweetID == "" {
		return nil, fmt.Errorf("缺少有效的推文或直播 ID")
	}

	type provider struct {
		name string
		fn   func(context.Context, TweetRef) (*Tweet, error)
	}
	providers := []provider{
		{name: "FxTwitter", fn: r.fetchFxTwitter},
		{name: "vxTwitter", fn: r.fetchVxTwitter},
		{name: "Syndication", fn: r.fetchSyndication},
	}

	var errs []string
	var bestPartial *Tweet
	for _, p := range providers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tweet, err := p.fn(ctx, ref)
		if err == nil && tweet != nil {
			// If a provider succeeded and returned media (or quoted media), use it immediately.
			if len(tweet.AllMedia(true)) > 0 {
				return tweet, nil
			}
			// Keep the first valid text-only tweet in case fallback providers also have no media.
			if bestPartial == nil {
				bestPartial = tweet
			}
			continue
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			errs = append(errs, err.Error())
		}
	}

	if bestPartial != nil {
		return bestPartial, nil
	}
	return nil, fmt.Errorf("所有解析源均失败：%s", strings.Join(errs, "；"))
}

// ExpandShortURL resolves a t.co shortlink redirect into a TweetRef without invoking guest tweet APIs.
func (r *Resolver) ExpandShortURL(ctx context.Context, shortURL string) (TweetRef, error) {
	return r.expandShortURL(ctx, shortURL)
}

// expandShortURL follows redirects from a t.co shortlink until a supported Twitter/X status or broadcast URL is reached.
func (r *Resolver) expandShortURL(ctx context.Context, shortURL string) (TweetRef, error) {
	client := *r.httpClient
	var resolvedURL string
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return fmt.Errorf("重定向次数过多")
		}
		resolvedURL = req.URL.String()
		if ref, err := ParseURL(resolvedURL); err == nil && ref.HasTarget() {
			return http.ErrUseLastResponse
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shortURL, nil)
	if err != nil {
		return TweetRef{}, err
	}
	req.Header.Set("User-Agent", r.userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return TweetRef{}, err
	}
	defer resp.Body.Close()

	if loc := resp.Header.Get("Location"); loc != "" {
		if ref, err := ParseURL(loc); err == nil && ref.HasTarget() {
			return ref, nil
		}
	}
	if resolvedURL != "" {
		if ref, err := ParseURL(resolvedURL); err == nil && ref.HasTarget() {
			return ref, nil
		}
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if ref, err := ParseURL(resp.Request.URL.String()); err == nil && ref.HasTarget() {
			return ref, nil
		}
	}
	return TweetRef{}, fmt.Errorf("短链接未指向有效的 X/Twitter 推文或直播")
}

func mapAPIStatusError(source string, status int, message string) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s: 推文受保护或需要登录（HTTP %d）", source, status)
	case http.StatusNotFound:
		return fmt.Errorf("%s: 推文不存在或已被删除（HTTP 404）", source)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%s: 请求过于频繁，请稍后重试（HTTP 429）", source)
	default:
		if message != "" {
			return fmt.Errorf("%s: %s（HTTP %d）", source, message, status)
		}
		return fmt.Errorf("%s: 接口返回异常状态码 HTTP %d", source, status)
	}
}
