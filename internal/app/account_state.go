package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/twitter"
)

// Account explorer filter and sort options.
const (
	DurFilterAll    = "全部时长"
	DurFilterShort  = "短视频 ≤30s"
	DurFilterMedium = "中等 30s-2m"
	DurFilterLong   = "长视频 >2m"

	ResFilterAll  = "全部分辨率"
	ResFilter720  = "高清 ≥720p"
	ResFilter1080 = "超清 ≥1080p"

	SortNewest   = "最新发布"
	SortLikes    = "最多点赞"
	SortViews    = "最多播放"
	SortDuration = "最长时长"
)

// QuickFetchAccount fills the handle input and immediately fetches that account's media.
func (a *App) QuickFetchAccount(handle string) {
	a.AccountInput.Set(handle)
	a.FetchAccount()
}

// FetchAccount starts a fresh media scrape for the account entered in AccountInput.
func (a *App) FetchAccount() {
	c := ui.Current()
	raw := strings.TrimSpace(a.AccountInput.Peek())
	handle, err := twitter.ParseAccountHandle(raw)
	if err != nil {
		a.AccountError.Set(err.Error())
		showErrorToast(c, "用户名格式无效", err.Error())
		return
	}
	a.fetchAccountPage(c, handle, "")
}

// LoadMoreAccountMedia fetches the next cursor page for the currently loaded account.
func (a *App) LoadMoreAccountMedia() {
	c := ui.Current()
	cursor := strings.TrimSpace(a.AccountCursor.Peek())
	prof := a.AccountProfile.Peek()
	if cursor == "" || prof == nil {
		return
	}
	handle := prof.ScreenName
	if handle == "" {
		if parsed, err := twitter.ParseAccountHandle(a.AccountInput.Peek()); err == nil {
			handle = parsed
		}
	}
	if handle == "" {
		return
	}
	a.fetchAccountPage(c, handle, cursor)
}

func (a *App) fetchAccountPage(c *ui.Context, handle, cursor string) {
	seq := a.accountSeq.Add(1)
	isFirst := cursor == ""

	a.accountMu.Lock()
	if a.accountStop != nil {
		a.accountStop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.accountStop = cancel
	a.accountMu.Unlock()

	a.AccountError.Set("")
	if isFirst {
		a.AccountLoading.Set(true)
	} else {
		a.AccountMoreBusy.Set(true)
	}

	defaultMaxH := maxHeightFromQuality(a.DefaultQuality.Peek())
	defaultGIFIdx := 0
	if a.DefaultGIFMode.Peek() == GIFModeMP4 || !a.GIFReady.Peek() {
		defaultGIFIdx = 1
	}

	go func() {
		defer cancel()
		page, err := a.accountFetcher.FetchAccountMedia(ctx, handle, cursor, 24)
		if ctx.Err() != nil {
			return
		}

		c.Post(func() {
			if a.accountSeq.Load() != seq {
				return
			}
			a.AccountLoading.Set(false)
			a.AccountMoreBusy.Set(false)

			if err != nil {
				a.AccountError.Set(err.Error())
				showErrorToast(c, "抓取账号失败", err.Error())
				return
			}

			if isFirst {
				a.AccountProfile.Set(page.Profile)
				a.AccountAvatar.Set(nil)
				if page.Profile != nil && page.Profile.AvatarURL != "" {
					a.fetchAccountAvatarAsync(c, seq, page.Profile.AvatarURL)
				}
			}

			existing := a.AccountRows.Peek()
			if isFirst {
				existing = nil
			}
			seen := make(map[string]bool, len(existing))
			for _, r := range existing {
				seen[r.Key] = true
			}

			added := make([]*MediaRow, 0, len(page.Tweets)*2)
			for _, tw := range page.Tweets {
				for _, row := range buildMediaRowsForTweet(tw, false, defaultMaxH, defaultGIFIdx, "acc:") {
					if seen[row.Key] {
						continue
					}
					seen[row.Key] = true
					added = append(added, row)
				}
			}

			merged := make([]*MediaRow, 0, len(existing)+len(added))
			merged = append(merged, existing...)
			merged = append(merged, added...)
			a.AccountRows.Set(merged)
			a.AccountCursor.Set(page.NextCursor)
			a.AccountSelRev.Update(func(v int) int { return v + 1 })

			for _, row := range added {
				a.fetchThumbnailAsync(c, row)
			}

			if len(added) > 0 {
				showToast(c, fmt.Sprintf("已抓取 @%s 的 %d 个媒体项（共 %d 项）", handle, len(added), len(merged)))
			} else if isFirst {
				a.AccountError.Set("该账号近期未找到公开的视频、GIF 或图片媒体")
			} else {
				showToast(c, "没有更多媒体内容了")
			}
		})
	}()
}

func (a *App) fetchAccountAvatarAsync(c *ui.Context, seq uint64, avatarURL string) {
	ctx := a.thumbCtx
	go func() {
		img, err := a.loadThumb(ctx, avatarURL)
		if err != nil || img == nil || ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if a.accountSeq.Load() == seq {
				a.AccountAvatar.Set(img)
			}
		})
	}()
}

// FilteredAccountRows returns the account media rows matching active type, duration,
// resolution, and keyword filters, sorted by AccountSort. Tracks signals when called in view/memo.
func (a *App) FilteredAccountRows() []*MediaRow {
	return a.filterAccountRows(
		a.AccountRows.Get(),
		a.AccountTypeFlt.Get(),
		a.AccountDurFlt.Get(),
		a.AccountResFlt.Get(),
		a.AccountKeyword.Get(),
		a.AccountSort.Get(),
	)
}

// FilteredAccountRowsPeek is the non-tracking version for handlers.
func (a *App) FilteredAccountRowsPeek() []*MediaRow {
	return a.filterAccountRows(
		a.AccountRows.Peek(),
		a.AccountTypeFlt.Peek(),
		a.AccountDurFlt.Peek(),
		a.AccountResFlt.Peek(),
		a.AccountKeyword.Peek(),
		a.AccountSort.Peek(),
	)
}

func (a *App) filterAccountRows(rows []*MediaRow, typeFlt int, durFlt, resFlt, keyword, sortMode string) []*MediaRow {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	out := make([]*MediaRow, 0, len(rows))

	for _, r := range rows {
		if !matchesFilter(r.Item.Type, typeFlt) {
			continue
		}
		if !matchesDurationFilter(r.Item, durFlt) {
			continue
		}
		if !matchesResolutionFilter(r.Item, resFlt) {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(r.TweetText + " " + r.Item.AuthorHandle)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		out = append(out, r)
	}

	switch sortMode {
	case SortLikes:
		sort.SliceStable(out, func(i, j int) bool { return out[i].Likes > out[j].Likes })
	case SortViews:
		sort.SliceStable(out, func(i, j int) bool { return out[i].Views > out[j].Views })
	case SortDuration:
		sort.SliceStable(out, func(i, j int) bool { return out[i].Item.DurationSec > out[j].Item.DurationSec })
	default:
		// SortNewest preserves timeline order (or descending CreatedTS).
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].CreatedTS != out[j].CreatedTS {
				return out[i].CreatedTS > out[j].CreatedTS
			}
			return false
		})
	}
	return out
}

func matchesDurationFilter(m twitter.MediaItem, durFlt string) bool {
	if durFlt == "" || durFlt == DurFilterAll {
		return true
	}
	if m.Type == twitter.MediaPhoto {
		return false
	}
	switch durFlt {
	case DurFilterShort:
		return m.DurationSec <= 30
	case DurFilterMedium:
		return m.DurationSec > 30 && m.DurationSec <= 120
	case DurFilterLong:
		return m.DurationSec > 120
	default:
		return true
	}
}

func matchesResolutionFilter(m twitter.MediaItem, resFlt string) bool {
	if resFlt == "" || resFlt == ResFilterAll {
		return true
	}
	shortSide := mediaShortSide(m)
	switch resFlt {
	case ResFilter720:
		return shortSide >= 720
	case ResFilter1080:
		return shortSide >= 1080
	default:
		return true
	}
}

func mediaShortSide(m twitter.MediaItem) int {
	w, h := m.Width, m.Height
	if (w == 0 || h == 0) && len(m.Variants) > 0 {
		w, h = m.Variants[0].Width, m.Variants[0].Height
	}
	if w <= 0 {
		return h
	}
	if h <= 0 {
		return w
	}
	if w < h {
		return w
	}
	return h
}

// SelectAllAccountVisible selects every media row matching the current account filters.
func (a *App) SelectAllAccountVisible() {
	for _, r := range a.FilteredAccountRowsPeek() {
		r.Selected.Set(true)
	}
	a.AccountSelRev.Update(func(v int) int { return v + 1 })
}

// ClearAccountSelection clears selection across all loaded account media rows.
func (a *App) ClearAccountSelection() {
	for _, r := range a.AccountRows.Peek() {
		r.Selected.Set(false)
	}
	a.AccountSelRev.Update(func(v int) int { return v + 1 })
}

// EnqueueSelectedAccountMedia enqueues all checked items in the Account Explorer (or all visible if none checked).
func (a *App) EnqueueSelectedAccountMedia() {
	c := ui.Current()
	visible := a.FilteredAccountRowsPeek()
	var chosen []*MediaRow
	for _, r := range visible {
		if r.Selected.Peek() {
			chosen = append(chosen, r)
		}
	}
	if len(chosen) == 0 {
		showToast(c, "请先勾选要下载的视频/GIF，或点击「全选当前」")
		return
	}
	a.enqueueRowsBatch(c, chosen)
}
