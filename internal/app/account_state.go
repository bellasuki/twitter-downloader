package app

import (
	"context"
	"errors"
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

const accountPageSize = 80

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
	a.fetchAccountPages(c, handle, "", 1)
}

// LoadMoreAccountMedia fetches the next cursor page for the currently loaded account.
func (a *App) LoadMoreAccountMedia() {
	a.LoadMoreAccountPages(1)
}

// LoadMoreAccountPages fetches up to maxPages consecutive cursor pages for the currently loaded account.
func (a *App) LoadMoreAccountPages(maxPages int) {
	c := ui.Current()
	if maxPages < 1 {
		maxPages = 1
	}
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
	a.fetchAccountPages(c, handle, cursor, maxPages)
}

func (a *App) fetchAccountPages(c *ui.Context, handle, startCursor string, maxPages int) {
	seq := a.accountSeq.Add(1)
	isFresh := startCursor == ""
	useAuth := a.AuthLoggedIn.Peek() && a.authService != nil && (isFresh || strings.HasPrefix(startCursor, "wv|"))

	a.accountMu.Lock()
	if a.accountStop != nil {
		a.accountStop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.accountStop = cancel
	a.accountMu.Unlock()

	a.AccountError.Set("")
	if isFresh {
		a.AccountLoading.Set(true)
	} else {
		a.AccountMoreBusy.Set(true)
	}

	defaultMaxH := maxHeightFromQuality(a.DefaultQuality.Peek())
	defaultGIFIdx := 0
	if a.DefaultGIFMode.Peek() == GIFModeMP4 || !a.GIFReady.Peek() {
		defaultGIFIdx = 1
	}

	seenKeys := make(map[string]bool)
	if !isFresh {
		for _, r := range a.AccountRows.Peek() {
			seenKeys[r.Key] = true
		}
	}

	go func() {
		defer cancel()
		cursor := startCursor
		totalAdded := 0
		pagesFetched := 0
		consecutiveEmpty := 0
		fellBackToGuest := false

		for pageIdx := 0; pageIdx < maxPages; pageIdx++ {
			isFirstOfFresh := isFresh && pageIdx == 0
			var (
				page *twitter.AccountMediaPage
				err  error
			)
			if useAuth {
				page, err = a.authService.FetchAccountMedia(ctx, handle, cursor, accountPageSize)
				if errors.Is(err, ErrAuthExpired) {
					c.Post(func() {
						if a.accountSeq.Load() != seq {
							return
						}
						a.AuthLoggedIn.Set(false)
						a.AuthScreenName.Set("")
						a.SaveConfig()
						a.AccountLoading.Set(false)
						a.AccountMoreBusy.Set(false)
						a.AccountError.Set(ErrAuthExpired.Error())
						showErrorToast(c, "X 登录已过期", "请点击顶部「登录 X」一键重新登录")
					})
					return
				}
				if err != nil && isFirstOfFresh && a.accountFetcher != nil {
					if fb, fbErr := a.accountFetcher.FetchAccountMedia(ctx, handle, "", accountPageSize); fbErr == nil {
						page = fb
						err = nil
						useAuth = false
						fellBackToGuest = true
					}
				}
			} else {
				page, err = a.accountFetcher.FetchAccountMedia(ctx, handle, cursor, accountPageSize)
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				errMsg := err.Error()
				c.Post(func() {
					if a.accountSeq.Load() != seq {
						return
					}
					a.AccountLoading.Set(false)
					a.AccountMoreBusy.Set(false)
					if pagesFetched == 0 {
						if isFresh {
							a.AccountError.Set(errMsg)
							showErrorToast(c, "抓取账号失败", errMsg)
						} else {
							// Keep existing AccountCursor intact so the user can retry after rate limit or hiccup.
							showErrorToast(c, "加载下一页暂未成功", errMsg)
						}
					} else {
						showToast(c, fmt.Sprintf("已加载 %d 页共新增 %d 个媒体项（%s）", pagesFetched, totalAdded, errMsg))
					}
				})
				return
			}

			added := make([]*MediaRow, 0, len(page.Tweets)*2)
			for _, tw := range page.Tweets {
				for _, row := range buildMediaRowsForTweet(tw, false, defaultMaxH, defaultGIFIdx, "acc:") {
					if seenKeys[row.Key] {
						continue
					}
					seenKeys[row.Key] = true
					added = append(added, row)
				}
			}
			totalAdded += len(added)
			pagesFetched++
			if len(added) == 0 {
				consecutiveEmpty++
			} else {
				consecutiveEmpty = 0
			}

			nextCursor := strings.TrimSpace(page.NextCursor)
			cursorAdvanced := nextCursor != "" && nextCursor != cursor
			// Allow skipping up to 2 consecutive duplicate/empty pages if X returned a newer cursor.
			canContinue := cursorAdvanced && (len(added) > 0 || consecutiveEmpty < 2)
			isLast := pageIdx == maxPages-1 || !canContinue

			profSnapshot := page.Profile
			addedSnapshot := added
			nextCursorSnapshot := nextCursor
			isLastSnapshot := isLast
			totalAddedSnapshot := totalAdded
			usedAuthSnapshot := useAuth
			fellBackSnapshot := fellBackToGuest

			c.Post(func() {
				if a.accountSeq.Load() != seq {
					return
				}
				if isFirstOfFresh {
					a.AccountProfile.Set(profSnapshot)
					a.AccountAvatar.Set(nil)
					if profSnapshot != nil && profSnapshot.AvatarURL != "" {
						a.fetchAccountAvatarAsync(c, seq, profSnapshot.AvatarURL)
					}
				}

				existing := a.AccountRows.Peek()
				if isFirstOfFresh {
					for _, oldRow := range existing {
						oldRow.Thumb.Set(nil)
					}
					existing = nil
				}
				merged := make([]*MediaRow, 0, len(existing)+len(addedSnapshot))
				merged = append(merged, existing...)
				merged = append(merged, addedSnapshot...)
				a.AccountRows.Set(merged)
				a.AccountCursor.Set(nextCursorSnapshot)
				a.AccountSelRev.Update(func(v int) int { return v + 1 })

				// Thumbnails are intentionally NOT fetched eagerly here: the virtualized ui.GridView
				// loads only visible cells on demand via netimage (128 MB LRU cap, MaxSide 420).

				if isLastSnapshot {
					a.AccountLoading.Set(false)
					a.AccountMoreBusy.Set(false)
					switch {
					case totalAddedSnapshot > 0 && fellBackSnapshot:
						showToast(c, fmt.Sprintf("登录态抓取超时，已暂用免登录模式抓取 %d 项（可重试抓取以恢复登录态）", totalAddedSnapshot))
					case totalAddedSnapshot > 0:
						showToast(c, fmt.Sprintf("已抓取 @%s 新增 %d 个媒体项（当前共 %d 项）", handle, totalAddedSnapshot, len(merged)))
					case isFresh:
						a.AccountError.Set("该账号近期未找到公开的视频、GIF 或图片媒体")
					case usedAuthSnapshot && nextCursorSnapshot == "":
						showToast(c, fmt.Sprintf("已到达 @%s 账号媒体历史末尾（共抓取 %d 项；已删除或不可见推文不会计入）", handle, len(merged)))
					case usedAuthSnapshot:
						showToast(c, "本页未发现新增媒体（已跳过重复项），可继续点击「加载下一页」")
					case nextCursorSnapshot == "":
						showToast(c, fmt.Sprintf("已到达当前免登录可抓取末尾（共 %d 项）；如需加载更多历史，请点击顶部「登录 X」", len(merged)))
					default:
						showToast(c, "本页未发现新增媒体，可继续尝试加载或登录 X 抓取完整历史")
					}
				}
			})

			if isLast {
				return
			}
			cursor = nextCursor
		}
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
	w, h := m.BestDimensions()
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
