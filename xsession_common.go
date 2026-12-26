package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"twitter-downloader/internal/twitter"
)

// xPreloadJS runs before any X script executes (WebView2 AddScriptToExecuteOnDocumentCreated
// on Windows, AndroidX WebViewCompat.addDocumentStartJavaScript on Android, WKUserScript on iOS/macOS).
// It passively captures X's own genuine GraphQL and video-config responses without breaking X's client.
const xPreloadJS = `(function() {
  if (window.__xflow) return;
  const state = {
    docID: Math.random().toString(36).slice(2) + '_' + Date.now(),
    seq: 0,
    events: [],
    seenOps: [],
    me: "",
  };

  function extractOp(url) {
    try {
      const m = url.match(/\/graphql\/[^/]+\/([^/?#]+)/i);
      return m && m[1] ? m[1] : '';
    } catch (_) {
      return '';
    }
  }

  function rememberOp(op) {
    if (!op) return;
    if (!state.seenOps.includes(op)) {
      state.seenOps.push(op);
      if (state.seenOps.length > 20) state.seenOps.shift();
    }
  }

  const ignoredOpsRe = /^(HomeTimeline|HomeLatestTimeline|Explore|Trends|Sidebar|WhoToFollow|ConnectTab|Recommended|Notifications|Inbox|DM|AudioSpace|List|Community|Bookmark|Settings|Subscriptions|Grok|Create|Delete|Favorite|Retweet|Unretweet|Follow|Unfollow|Block|Mute|Report|AboutAccount|UserBusinessProfile|Followers|Following|BlueVerifiedFollowers|VerifiedFollowers|Subscribers|Likes|Favoriters|Retweeters|SearchTypeahead|DataSaver|PinnedTimelines|FetchDraft|FetchScheduled|Onboarding|Auth|Consent|Privacy|Safety|Device|Push|Badge|Unread|Job|Commerce|Shopping|Topic|Place|Geo|Curated|Moment|Poll|Card|AltText|Translate|Birdwatch|CommunityNote|Premium|SuperFollow|TipJar|Affiliate)/i;

  function classify(url) {
    if (!url || typeof url !== 'string') return '';
    if (url.includes('/graphql/')) {
      const op = extractOp(url);
      rememberOp(op);
      if (/^(UserByScreenName|UserByRestId|ProfileSpotlights)/i.test(op)) return 'profile';
      if (/^(TweetDetail|TweetResultByRestId|TweetResultsByRestIds|TweetResultById)/i.test(op)) return 'tweet';
      if (/^(BroadcastQuery|Broadcast|LiveEvent|PeriscopeBroadcast)/i.test(op)) return 'broadcast';
      if (/^Viewer$/i.test(op)) return 'viewer';
      if (/^(UserMedia|UserVideo|UserPhoto|ProfileMedia|ProfileVideo|MediaTimeline|VideoTimeline|UserProfileMedia|UserProfileVideo)/i.test(op)) return 'media';
      if (/^(UserTweets|UserHighlights|ProfileTweets)/i.test(op)) return 'tweets';
      if (op && !ignoredOpsRe.test(op)) return 'maybe_media';
      return '';
    }
    if (url.includes('/live_video_stream/status/') || url.includes('/api/v2/accessVideoPublic')) {
      return 'live_stream';
    }
    if (url.includes('/videos/tweet/config/')) {
      return 'video_config';
    }
    if (url.includes('/i/api/1.1/account/settings.json') || url.includes('/account/verify_credentials.json')) {
      return 'viewer';
    }
    return '';
  }

  function looksLikeMediaTimelineBody(body) {
    if (!body || typeof body !== 'string' || body.length < 40) return false;
    const hasTimeline = body.includes('"TimelineAddEntries"') ||
      body.includes('"TimelineAddToModule"') ||
      body.includes('"tweet_results"') ||
      body.includes('"tweetResult"');
    if (!hasTimeline) return false;
    return body.includes('"extended_entities"') ||
      body.includes('"media_url_https"') ||
      body.includes('"video_info"') ||
      body.includes('"unified_card"') ||
      body.includes('"player_stream_url"') ||
      body.includes('"amplify_url_vmap"') ||
      body.includes('"profile-grid-') ||
      body.includes('"TimelineTimelineItem"');
  }

  function record(kind, url, status, body) {
    if (!kind) return;
    const text = typeof body === 'string' ? body : '';
    if (kind === 'maybe_media') {
      if (status === 401 || status === 429) {
        kind = 'media';
      } else if (looksLikeMediaTimelineBody(text)) {
        kind = 'media';
      } else {
        return;
      }
    }
    if (status < 400 && text.length < 2) return;
    if (kind === 'viewer' && text.length >= 2) {
      try {
        const j = JSON.parse(text);
        if (j && typeof j.screen_name === 'string' && j.screen_name) {
          state.me = j.screen_name;
        }
      } catch (_) {}
    }
    state.seq += 1;
    state.events.push({ seq: state.seq, kind, url, status, body: text });
    if (state.events.length > 80) {
      state.events.splice(0, state.events.length - 80);
    }
  }

  const origFetch = window.fetch;
  if (typeof origFetch === 'function') {
    window.fetch = function(input, init) {
      const reqURL = typeof input === 'string' ? input : (input && (input.url || input.href)) || '';
      const reqKind = classify(reqURL);
      const p = origFetch.apply(this, arguments);
      p.then(function(resp) {
        try {
          const finalURL = (resp && resp.url) || reqURL;
          const kind = reqKind || classify(finalURL);
          if (!kind) return;
          resp.clone().text().then(function(txt) {
            record(kind, finalURL, resp.status || 200, txt);
          }).catch(function() {
            if (resp && resp.status >= 400) {
              record(kind, finalURL, resp.status, '');
            }
          });
        } catch (_) {}
      }).catch(function() {});
      return p;
    };
  }

  const origOpen = XMLHttpRequest.prototype.open;
  const origSend = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function(method, url) {
    this.__xflowURL = typeof url === 'string' ? url : (url && url.href) || '';
    return origOpen.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function() {
    const reqKind = classify(this.__xflowURL);
    this.addEventListener('load', function() {
      try {
        const finalURL = this.responseURL || this.__xflowURL || '';
        const kind = reqKind || classify(finalURL);
        if (!kind) return;
        let txt = '';
        if (this.responseType === '' || this.responseType === 'text') {
          txt = typeof this.responseText === 'string' ? this.responseText : '';
        } else if (this.responseType === 'json' && this.response != null) {
          txt = JSON.stringify(this.response);
        }
        record(kind, finalURL, this.status || 200, txt);
      } catch (_) {}
    });
    return origSend.apply(this, arguments);
  };

  function detectMe() {
    if (state.me) return state.me;
    try {
      const link = document.querySelector('a[data-testid="AppTabBar_Profile_Link"]');
      if (link) {
        const href = (link.getAttribute('href') || '').trim();
        const seg = href.replace(/^\/+/, '').split('/')[0];
        if (seg && /^[A-Za-z0-9_]{1,30}$/.test(seg) && seg !== 'home' && seg !== 'explore' && seg !== 'i') {
          state.me = seg;
          return seg;
        }
      }
    } catch (_) {}
    try {
      const st = window.__INITIAL_STATE__;
      const uid = st && st.session && st.session.user_id;
      const users = st && st.entities && st.entities.users && st.entities.users.entities;
      if (uid && users && users[uid] && users[uid].screen_name) {
        state.me = users[uid].screen_name;
        return state.me;
      }
    } catch (_) {}
    return '';
  }

  function isUnsafeButtonText(txt) {
    return /(log\s*in|sign\s*up|follow|subscribe|settings|learn\s*more|block|mute|report|登录|注册|关注|订阅|设置|了解更多|屏蔽|举报|設定|フォロー|ログイン)/i.test(txt);
  }

  function clickInterstitial() {
    try {
      // Automatically confirm X's sensitive-profile viewing prompt for authenticated users.
      const btnText = document.querySelector('[data-testid="empty_state_button_text"]');
      if (btnText) {
        const txt = (btnText.innerText || '').trim();
        if (txt && !isUnsafeButtonText(txt)) {
          const target = btnText.closest('button, [role="button"]') || btnText;
          target.click();
          return true;
        }
      }
      const candidates = document.querySelectorAll('[data-testid="emptyState"] button, [data-testid="emptyState"] [role="button"], [data-testid="primaryColumn"] button, [data-testid="primaryColumn"] [role="button"]');
      for (const el of candidates) {
        const txt = (el.innerText || '').trim();
        if (!txt || isUnsafeButtonText(txt)) continue;
        if (
          /^(Yes[,\s，]*view\s*profile|View\s*profile|Show|View|Continue|Retry|Try\s*again|是的?[，,\s]*查看(个人资料|简介|主页)|查看(个人资料|简介|内容)|是的?[，,\s]*檢視個人檔案|檢視個人檔案|显示|顯示|继续|繼續|重试|再试一次|はい[、,\s]*プロフィールを表示.*|プロフィールを表示|表示|続行)$/i.test(txt) ||
          /(view\s*profile|查看个人资料|查看简介|檢視個人檔案|プロフィールを表示)/i.test(txt)
        ) {
          el.click();
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function ensureMediaTab(lowerHandle) {
    try {
      const links = document.querySelectorAll('a[role="tab"], [data-testid="primaryColumn"] a');
      for (const a of links) {
        const href = (a.getAttribute('href') || '').toLowerCase();
        if (href === '/' + lowerHandle + '/media' || href.endsWith('/' + lowerHandle + '/media')) {
          if (a.getAttribute('aria-selected') !== 'true') {
            a.click();
            return true;
          }
        }
      }
    } catch (_) {}
    return false;
  }

  function clickRetry() {
    try {
      const candidates = document.querySelectorAll('[data-testid="primaryColumn"] button, [data-testid="primaryColumn"] [role="button"]');
      for (const el of candidates) {
        const txt = (el.innerText || '').trim();
        if (/^(Retry|Try again|重试|再试一次)$/i.test(txt)) {
          el.click();
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function pageHint() {
    try {
      const col = document.querySelector('[data-testid="primaryColumn"]');
      if (!col) return 'idle';
      const buttons = col.querySelectorAll('button, [role="button"]');
      for (const el of buttons) {
        const txt = (el.innerText || '').trim();
        if (/^(Retry|Try again|重试|再试一次)$/i.test(txt)) {
          return 'error';
        }
      }
      if (col.querySelector('[role="progressbar"]')) {
        return 'loading';
      }
    } catch (_) {}
    return 'idle';
  }

  function diagnose() {
    let emptyHeader = '';
    let emptyBody = '';
    let emptyBtn = '';
    let hasSpinner = false;
    try {
      const h = document.querySelector('[data-testid="empty_state_header_text"]');
      if (h) emptyHeader = (h.innerText || '').trim();
      const b = document.querySelector('[data-testid="empty_state_body_text"]');
      if (b) emptyBody = (b.innerText || '').trim();
      const btn = document.querySelector('[data-testid="empty_state_button_text"]');
      if (btn) emptyBtn = (btn.innerText || '').trim();
      const col = document.querySelector('[data-testid="primaryColumn"]');
      if (col) {
        hasSpinner = !!col.querySelector('[role="progressbar"]');
        if (!emptyHeader) {
          const es = col.querySelector('[data-testid="emptyState"]');
          if (es) emptyHeader = (es.innerText || '').trim().slice(0, 140);
        }
      }
    } catch (_) {}
    return JSON.stringify({
      url: location.href,
      emptyHeader: emptyHeader,
      emptyBody: emptyBody,
      emptyBtn: emptyBtn,
      hasSpinner: hasSpinner,
      seenOps: state.seenOps.slice(0, 12),
    });
  }

  function pauseMedia() {
    try {
      document.querySelectorAll('video').forEach(function(v) {
        v.muted = true;
        if (!v.paused) v.pause();
      });
    } catch (_) {}
  }

  window.__xflow = {
    reset: function() {
      state.events = [];
      state.seenOps = [];
      return state.docID;
    },
    drain: function(sinceSeq) {
      pauseMedia();
      let cursor = typeof sinceSeq === 'number' && sinceSeq >= 0 ? sinceSeq : 0;
      if (cursor > state.seq) cursor = 0;
      const out = state.events.filter(function(e) { return e.seq > cursor; });
      const last = out.length > 0 ? out[out.length - 1].seq : cursor;
      if (out.length > 0) {
        state.events = state.events.filter(function(e) { return e.seq > last; });
      }
      return JSON.stringify({
        docID: state.docID,
        seq: last,
        url: location.href,
        me: detectMe(),
        events: out,
      });
    },
    clickInterstitial: clickInterstitial,
    ensureMediaTab: ensureMediaTab,
    clickRetry: clickRetry,
    pageHint: pageHint,
    diagnose: diagnose,
    scrollMore: function() {
      clickInterstitial();
      clickRetry();
      pauseMedia();
      const target = Math.max(document.body.scrollHeight, document.documentElement.scrollHeight);
      const nearBottom = (window.scrollY + window.innerHeight) >= (target - 240);
      if (nearBottom && target > 500) {
        // Briefly nudge upward then return to the bottom so X's IntersectionObserver always re-fires.
        window.scrollTo(0, Math.max(0, target - 600));
        requestAnimationFrame(function() {
          const nextTarget = Math.max(document.body.scrollHeight, document.documentElement.scrollHeight);
          window.scrollTo(0, nextTarget);
          window.scrollBy(0, 1800);
        });
      } else {
        window.scrollTo(0, target);
        window.scrollBy(0, 1800);
      }
      return target;
    },
    detectMe: detectMe,
    fetchLiveStream: function(mediaKey) {
      if (!mediaKey || typeof mediaKey !== 'string') return false;
      try {
        const m = document.cookie.match(/(?:^|;\s*)ct0=([^;]+)/);
        const ct0 = m ? decodeURIComponent(m[1]) : '';
        const target = '/i/api/1.1/live_video_stream/status/' + encodeURIComponent(mediaKey) +
          '?client=web&use_syndication_guest_id=false&cookie_set_host=x.com';
        const headers = {
          'authorization': 'Bearer AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA',
          'x-twitter-active-user': 'yes',
          'x-twitter-auth-type': 'OAuth2Session',
        };
        if (ct0) headers['x-csrf-token'] = ct0;
        window.fetch(target, { credentials: 'include', headers: headers }).catch(function() {});
        return true;
      } catch (_) {
        return false;
      }
    },
  };
})();`

type capturedEvent struct {
	Seq    int    `json:"seq"`
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type drainPayload struct {
	DocID  string          `json:"docID"`
	Seq    int             `json:"seq"`
	URL    string          `json:"url"`
	Me     string          `json:"me"`
	Events []capturedEvent `json:"events"`
}

type pageDiagnosis struct {
	URL         string   `json:"url"`
	EmptyHeader string   `json:"emptyHeader"`
	EmptyBody   string   `json:"emptyBody"`
	EmptyBtn    string   `json:"emptyBtn"`
	HasSpinner  bool     `json:"hasSpinner"`
	SeenOps     []string `json:"seenOps"`
}

func docURLMatchesTarget(docURL, lowerHandle string) bool {
	u := strings.ToLower(strings.TrimSpace(docURL))
	if u == "" || u == "about:blank" {
		return false
	}
	if strings.HasPrefix(lowerHandle, "id:") {
		return strings.Contains(u, "x.com/") || strings.Contains(u, "twitter.com/")
	}
	return strings.Contains(u, "/"+lowerHandle)
}

func profileMatchesTarget(p *twitter.AccountProfile, lowerHandle string) bool {
	if p == nil {
		return false
	}
	if strings.HasPrefix(lowerHandle, "id:") {
		wantID := strings.TrimPrefix(lowerHandle, "id:")
		return p.ID == "" || p.ID == wantID
	}
	return p.ScreenName == "" || strings.EqualFold(p.ScreenName, lowerHandle)
}

func urlTargetsHandle(rawURL, lowerHandle string) bool {
	decoded, err := url.QueryUnescape(rawURL)
	if err != nil {
		decoded = rawURL
	}
	low := strings.ToLower(decoded)
	if strings.HasPrefix(lowerHandle, "id:") {
		return strings.Contains(low, strings.TrimPrefix(lowerHandle, "id:"))
	}
	return strings.Contains(low, lowerHandle)
}

func formatUnavailableProfileError(handle, reason string) error {
	low := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case strings.Contains(low, "suspend"):
		return fmt.Errorf("账号 @%s 已被 X 封禁/冻结", handle)
	case strings.Contains(low, "notfound"), strings.Contains(low, "offboard"):
		return fmt.Errorf("未找到账号 @%s（可能不存在、已改名或已注销）", handle)
	default:
		return fmt.Errorf("账号 @%s 当前不可访问（%s）", handle, reason)
	}
}

func detectTerminalPageError(handle string, prof *twitter.AccountProfile, diag pageDiagnosis) error {
	combined := strings.ToLower(diag.EmptyHeader + " " + diag.EmptyBody)
	if prof != nil && prof.Protected && (strings.Contains(combined, "protected") || strings.Contains(combined, "受保护") || strings.Contains(combined, "保護")) {
		return fmt.Errorf("@%s 为私密受保护账号，需先在 X 关注并获批准后才能抓取", handle)
	}
	if strings.Contains(combined, "account suspended") || strings.Contains(combined, "账号已被冻结") || strings.Contains(combined, "帳戶已被停用") {
		return fmt.Errorf("账号 @%s 已被 X 封禁/冻结", handle)
	}
	if strings.Contains(combined, "doesn’t exist") || strings.Contains(combined, "doesn't exist") || strings.Contains(combined, "此账号不存在") || strings.Contains(combined, "此帳戶不存在") {
		return fmt.Errorf("账号 @%s 不存在或已改名", handle)
	}
	return nil
}

func formatFirstPageFailure(handle string, prof *twitter.AccountProfile, diag pageDiagnosis) error {
	if err := detectTerminalPageError(handle, prof, diag); err != nil {
		return err
	}
	combined := strings.ToLower(diag.EmptyHeader + " " + diag.EmptyBody + " " + diag.EmptyBtn)
	label := strings.TrimSpace(diag.EmptyHeader)
	if label == "" {
		label = strings.TrimSpace(diag.EmptyBody)
	}
	if strings.Contains(combined, "protected") || strings.Contains(combined, "受保护") || strings.Contains(combined, "保護") {
		return fmt.Errorf("@%s 为私密受保护账号，需先在 X 关注并获批准后才能抓取", handle)
	}
	if strings.Contains(combined, "age") || strings.Contains(combined, "年龄") || strings.Contains(combined, "年齡") ||
		strings.Contains(combined, "sensitive") || strings.Contains(combined, "敏感") ||
		strings.Contains(combined, "caution") || strings.Contains(combined, "注意") ||
		strings.Contains(combined, "birth") || strings.Contains(combined, "出生") ||
		strings.Contains(combined, "setting") || strings.Contains(combined, "设置") || strings.Contains(combined, "設定") {
		if label != "" {
			return fmt.Errorf("该账号触发 X 敏感/年龄限制（%s），请点击「打开此 X 页面查看」确认或开启敏感媒体设置后重试", truncateDiag(label, 60))
		}
		return fmt.Errorf("该账号触发 X 敏感/年龄限制，请点击「打开此 X 页面查看」确认查看或开启敏感媒体设置后重试")
	}
	if label != "" {
		return fmt.Errorf("X 页面未返回媒体（%s），可点击「打开此 X 页面查看」确认状态", truncateDiag(label, 70))
	}
	if len(diag.SeenOps) > 0 {
		return fmt.Errorf("等待 X 返回 @%s 媒体超时（已收到 %s，可点击「打开此 X 页面查看」确认是否存在年龄/验证提示）", handle, strings.Join(diag.SeenOps, "/"))
	}
	return fmt.Errorf("等待 X 页面返回媒体数据超时（请确认网络代理正常，或点击「打开此 X 页面查看」排查）")
}

func truncateDiag(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func isGraphQLRateLimited(body string) bool {
	if body == "" {
		return false
	}
	low := strings.ToLower(body)
	return strings.Contains(low, "rate limit exceeded") || strings.Contains(low, `"code":88`) || strings.Contains(low, `"code": 88`)
}

func attachConfigMedia(tw *twitter.Tweet, item *twitter.MediaItem) {
	if tw == nil || item == nil {
		return
	}
	cp := *item
	cp.TweetID = tw.ID
	if tw.Author.ScreenName != "" {
		cp.AuthorHandle = tw.Author.ScreenName
	}
	cp.Index = len(tw.Media) + 1
	tw.Media = append(tw.Media, cp)
}

func attachReferencedMedia(tw, sub *twitter.Tweet, ref twitter.TweetRef) bool {
	if tw == nil || sub == nil || len(sub.AllMedia(true)) == 0 {
		return false
	}
	lowRaw := strings.ToLower(ref.RawInput)
	if ref.BroadcastID != "" || strings.Contains(lowRaw, "/video/") || strings.Contains(lowRaw, "/photo/") {
		for _, m := range sub.AllMedia(true) {
			m.Index = len(tw.Media) + 1
			m.TweetID = tw.ID
			if m.AuthorHandle == "" {
				m.AuthorHandle = tw.Author.ScreenName
			}
			tw.Media = append(tw.Media, m)
		}
		return len(tw.Media) > 0
	}
	if tw.QuotedTweet == nil {
		tw.QuotedTweet = sub
		return true
	}
	return false
}

func mergeBroadcastInfo(dst, src *twitter.BroadcastInfo) *twitter.BroadcastInfo {
	if src == nil {
		return dst
	}
	if dst == nil {
		cp := *src
		return &cp
	}
	cp := *dst
	if src.BroadcastID != "" {
		cp.BroadcastID = src.BroadcastID
	}
	if src.MediaKey != "" {
		cp.MediaKey = src.MediaKey
	}
	if src.Title != "" {
		cp.Title = src.Title
	}
	if src.State != "" {
		cp.State = src.State
	}
	if src.AvailableForReplay {
		cp.AvailableForReplay = true
	}
	if src.Author.ScreenName != "" {
		cp.Author.ScreenName = src.Author.ScreenName
	}
	if src.Author.Name != "" {
		cp.Author.Name = src.Author.Name
	}
	if src.Author.AvatarURL != "" {
		cp.Author.AvatarURL = src.Author.AvatarURL
	}
	if src.ThumbnailURL != "" {
		cp.ThumbnailURL = src.ThumbnailURL
	}
	if src.Width > 0 {
		cp.Width = src.Width
	}
	if src.Height > 0 {
		cp.Height = src.Height
	}
	if src.DurationSec > 0 {
		cp.DurationSec = src.DurationSec
	}
	if src.CreatedTimestamp > 0 {
		cp.CreatedTimestamp = src.CreatedTimestamp
		cp.CreatedAt = src.CreatedAt
	}
	if src.PlaybackURL != "" {
		cp.PlaybackURL = src.PlaybackURL
	}
	return &cp
}

func parseLiveStreamEvent(ev capturedEvent, fallbackBroadcastID string) (playbackURL, streamStatus string, extraInfo *twitter.BroadcastInfo) {
	if ev.Status >= 400 || len(ev.Body) < 2 {
		return "", "", nil
	}
	if pb, st, err := twitter.ParseLiveVideoStreamStatus([]byte(ev.Body)); err == nil && pb != "" {
		return pb, st, nil
	} else if st != "" {
		streamStatus = st
	}
	if info, err := twitter.ParsePeriscopePublicJSON([]byte(ev.Body), fallbackBroadcastID); err == nil && info != nil && info.PlaybackURL != "" {
		return info.PlaybackURL, info.State, info
	}
	return "", streamStatus, nil
}

func buildResolvedBroadcastTweet(ctx context.Context, client *http.Client, broadcastID string, info *twitter.BroadcastInfo, playbackURL string) *twitter.Tweet {
	if info == nil {
		info = &twitter.BroadcastInfo{BroadcastID: broadcastID}
	}
	if info.BroadcastID == "" {
		info.BroadcastID = broadcastID
	}
	if playbackURL != "" {
		info.PlaybackURL = playbackURL
	}
	variants, err := twitter.ResolveHLSVariants(ctx, client, info.PlaybackURL, info.Width, info.Height)
	source := "X 登录态 · 直播回放"
	if err != nil || len(variants) == 0 {
		// Keep the signed master m3u8 URL even if *.pscp.tv is temporarily unreachable so the user
		// still sees the broadcast card, cover image, copyable m3u8 link, and proxy diagnosis on download.
		variants = nil
		source = "X 登录态 · 直播回放 (HLS)"
	}
	return twitter.BuildBroadcastTweet(info, variants, source)
}

func attachBroadcastStreamMedia(ctx context.Context, client *http.Client, tw *twitter.Tweet, bRef twitter.BroadcastRef, playbackURL string) bool {
	if tw == nil || strings.TrimSpace(playbackURL) == "" {
		return false
	}
	variants, err := twitter.ResolveHLSVariants(ctx, client, playbackURL, bRef.Width, bRef.Height)
	if err != nil || len(variants) == 0 {
		info := &twitter.BroadcastInfo{
			BroadcastID:  bRef.BroadcastID,
			MediaKey:     bRef.MediaKey,
			ThumbnailURL: bRef.ThumbnailURL,
			Width:        bRef.Width,
			Height:       bRef.Height,
			PlaybackURL:  playbackURL,
		}
		tmp := twitter.BuildBroadcastTweet(info, nil, "")
		if len(tmp.Media) == 0 {
			return false
		}
		variants = tmp.Media[0].Variants
	}
	if len(variants) == 0 {
		return false
	}
	w, h := bRef.Width, bRef.Height
	if variants[0].Width > 0 && variants[0].Height > 0 {
		w, h = variants[0].Width, variants[0].Height
	}
	id := bRef.MediaKey
	if id == "" {
		id = bRef.BroadcastID
	}
	if id == "" {
		id = fmt.Sprintf("%s_bc_%d", tw.ID, len(tw.Media)+1)
	}
	tw.Media = append(tw.Media, twitter.MediaItem{
		ID:           id,
		TweetID:      tw.ID,
		AuthorHandle: tw.Author.ScreenName,
		Index:        len(tw.Media) + 1,
		Type:         twitter.MediaVideo,
		ThumbnailURL: bRef.ThumbnailURL,
		Width:        w,
		Height:       h,
		Variants:     variants,
	})
	return true
}

func isXLoginFlowURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	if u == "" || u == "about:blank" {
		return true
	}
	return isXAuthExpiredURL(u)
}

func isXAuthExpiredURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	if u == "" || u == "about:blank" {
		return false
	}
	return strings.Contains(u, "/i/flow/login") ||
		strings.Contains(u, "/i/flow/signup") ||
		strings.Contains(u, "/login") ||
		strings.Contains(u, "/account/access") ||
		strings.Contains(u, "accounts.google.com") ||
		strings.Contains(u, "appleid.apple.com")
}
