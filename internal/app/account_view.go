package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"twitter-downloader/internal/twitter"
)

// accountWorkspace renders the Account Media Explorer tab:
// account lookup bar, profile banner card, multi-dimensional filter/sort/selection toolbar,
// virtualized media grid (ui.GridView + netimage 128 MB LRU cache) with preview overlays, and pagination.
func (a *App) accountWorkspace(compact bool) {
	filtered := ui.NewMemoFunc(func() []*MediaRow {
		return a.FilteredAccountRows()
	}, slices.Equal)

	selectedCount := ui.NewMemo(func() int {
		_ = a.AccountSelRev.Get()
		n := 0
		for _, r := range filtered.Get() {
			if r.Selected.Get() {
				n++
			}
		}
		return n
	})

	pad := s.Padding(12, 16, 12, 16)
	if compact {
		pad = s.Padding(0)
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), pad, s.Gap(10), s.Overflow(s.Clip)).Children(func() {
		// Account search bar card.
		ui.Column().Style(styleCard).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
				ui.TextInput(a.AccountInput).
					Placeholder("输入 X / Twitter 账号（如 @SpaceX、NASA 或 https://x.com/SpaceX）").
					OnSubmit(func() {
						if !a.AccountLoading.Peek() {
							a.FetchAccount()
						}
					}).
					Style(s.Grow(1), s.MinWidth(220))

				ui.ButtonBase().
					Label("抓取媒体").
					Style(styleActionPrimary).
					Disabled(func() bool {
						return a.AccountLoading.Get() || strings.TrimSpace(a.AccountInput.Get()) == ""
					}).
					OnClick(a.FetchAccount).
					Children(func() {
						ui.Icon(iconSearch).Style(s.Width(14), s.Height(14))
						ui.Text(func() string {
							if a.AccountLoading.Get() {
								return "抓取中…"
							}
							return "抓取媒体"
						})
					})

				ui.Show(a.AccountLoading, func() {
					ui.Spinner().Label("正在抓取账号媒体")
				})
			})

			// Quick suggestion chips + login mode status pill.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
					ui.Text("快速试试").Style(styleMetaText)
					for _, sample := range []string{"@SpaceX", "@NASA", "@golang"} {
						h := sample
						ui.ButtonBase().Label(h).Style(styleChipBtn).OnClick(func() {
							a.QuickFetchAccount(h)
						}).Children(func() { ui.Text(h) })
					}
				})

				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Show(a.AuthLoggedIn, func() {
						ui.Row().Style(stylePill, s.Background(colorOkBg), s.TextColor(colorOkFg), s.Align(s.Center), s.Gap(4)).Children(func() {
							ui.Icon(iconShieldCheck).Style(s.Width(12), s.Height(12))
							ui.Text("登录模式已开启 · 已强制使用登录态抓取")
						})
					}, func() {
						ui.ButtonBase().Label("受限账号抓不全？一键登录 X").Style(styleChipBtn, s.Background(colorBrandSoft), s.BorderColor(colorAccentBorder), s.TextColor(colorBrandFg)).
							OnClick(a.HandleAuthButtonClick).
							Children(func() {
								ui.Icon(iconLogin).Style(s.Width(11), s.Height(11))
								ui.Text("受限账号抓不全？一键登录 X 解锁完整抓取")
							})
					})

					ui.Show(func() bool { return a.AccountError.Get() != "" }, func() {
						ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
							ui.Text(a.AccountError).Style(s.FontSize(11), s.TextColor(colorErrFg))
							ui.Show(a.AuthLoggedIn, func() {
								ui.ButtonBase().Label("在内置 X 打开此页").Style(styleChipBtn).
									Tooltip("用当前登录态打开此账号的 X 页面，直接确认敏感内容提示或查看原因").
									OnClick(a.OpenCurrentAccountInXBrowser).
									Children(func() {
										ui.Icon(iconGlobe).Style(s.Width(11), s.Height(11))
										ui.Text("打开此 X 页面查看")
									})
							})
						})
					})
				})
			})
		})

		// Account profile banner (shown once loaded).
		ui.Show(func() bool { return a.AccountProfile.Get() != nil }, func() {
			a.accountProfileCard()
		})

		// Main account results panel (filter/sort toolbar + virtualized GridView + pinned pagination footer).
		ui.Column().Style(stylePaneCard, s.Grow(1), s.MinHeight(0)).Children(func() {
			// Multi-dimensional filter & sort toolbar.
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(10, 14),
				s.Background(colorCard2),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colorBorder),
				s.Gap(8),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Segmented(a.AccountTypeFlt, "全部", "视频", "GIF", "图片")
						ui.Select(a.AccountDurFlt, []string{DurFilterAll, DurFilterShort, DurFilterMedium, DurFilterLong}).
							Label("按时长筛选")
						ui.Select(a.AccountResFlt, []string{ResFilterAll, ResFilter720, ResFilter1080}).
							Label("按分辨率筛选")
						ui.Select(a.AccountSort, []string{SortNewest, SortLikes, SortViews, SortDuration}).
							Label("排序方式")
					})

					ui.SearchField(a.AccountKeyword).
						Placeholder("按文案关键词筛选…").
						Style(s.Width(190))
				})

				// Batch selection & pagination toolbar.
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("筛选结果 %d / 共 %d 项", len(filtered.Get()), len(a.AccountRows.Get()))
						}).Style(styleCompactLabel)
						ui.ButtonBase().Label("全选当前").Style(styleIconBtn).
							Disabled(func() bool { return len(filtered.Get()) == 0 }).
							OnClick(a.SelectAllAccountVisible).
							Children(func() { ui.Text("全选当前").Style(s.FontSize(11)) })
						ui.ButtonBase().Label("取消全选").Style(styleIconBtn).
							Disabled(func() bool { return selectedCount.Get() == 0 }).
							OnClick(a.ClearAccountSelection).
							Children(func() { ui.Text("取消全选").Style(s.FontSize(11)) })
					})

					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Show(func() bool { return a.AccountCursor.Get() != "" }, func() {
							ui.ButtonBase().Label("加载更多").Style(styleActionGhost).
								Disabled(a.AccountMoreBusy).
								OnClick(a.LoadMoreAccountMedia).
								Children(func() {
									ui.Text(func() string {
										if a.AccountMoreBusy.Get() {
											return "加载中…"
										}
										return "加载更多"
									})
								})
							ui.ButtonBase().Label("多抓 3 页").Style(styleActionGhost).
								Tooltip("连续自动翻页抓取最多 3 页媒体").
								Disabled(a.AccountMoreBusy).
								OnClick(func() { a.LoadMoreAccountPages(3) }).
								Children(func() { ui.Text("多抓 3 页") })
						})

						ui.ButtonBase().Label("批量下载已选").Style(styleActionPrimary).
							Disabled(func() bool { return selectedCount.Get() == 0 }).
							OnClick(a.EnqueueSelectedAccountMedia).
							Children(func() {
								ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
								ui.Text(func() string {
									if n := selectedCount.Get(); n > 0 {
										return fmt.Sprintf("下载已选 (%d)", n)
									}
									return "批量下载已选"
								})
							})
					})
				})
			})

			// Virtualized media grid: only mounts visible viewport rows (+2 overscan), keeping RAM flat even at 500+ items.
			ui.Show(func() bool { return len(filtered.Get()) > 0 }, func() {
				ui.GridView(filtered, func(r *MediaRow) string { return r.Key }, func(r *MediaRow, _ ui.ListRow) {
					a.accountMediaCard(r)
				}).
					CellSize(320, 344).
					Label("账号媒体列表").
					Style(
						s.Width(s.Fill),
						s.Grow(1),
						s.MinHeight(0),
						s.Padding(6),
						s.Gap(0),
					)
			}, func() {
				ui.Column().Style(styleEmptyBox).Children(func() {
					ui.Box().Style(s.Width(46), s.Height(46), s.Radius(12), s.Background(colorBrandSoft), s.TextColor(colorBrandFg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Icon(iconUser).Style(s.Width(22), s.Height(22))
					})
					ui.Text(func() string {
						if len(a.AccountRows.Get()) > 0 {
							return "当前筛选条件下没有匹配的媒体"
						}
						return "按账号批量抓取视频、GIF 与高清图片"
					}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
					ui.Text(func() string {
						if len(a.AccountRows.Get()) > 0 {
							return "尝试放宽类型、时长、分辨率或关键词筛选条件"
						}
						return "输入任意公开 X / Twitter 用户名即可浏览媒体墙、在线播放预览并按筛选条件批量下载"
					}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
				})
			})

			// Pinned pagination footer bar: shows Load More buttons while cursor exists, or clear end-of-history status once reached.
			ui.Show(func() bool { return a.AccountCursor.Get() != "" }, func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 14),
					s.Background(colorCard2),
					s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(colorBorder),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Wrap(true),
					s.Gap(8),
				).Children(func() {
					ui.Text(func() string {
						return fmt.Sprintf("已加载 %d 项（已启用视口虚拟化 + 按需缩略图）· 还有更多历史", len(a.AccountRows.Get()))
					}).Style(styleMetaText)

					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.ButtonBase().Label("加载下一页").Style(styleActionGhost).
							Disabled(a.AccountMoreBusy).
							OnClick(a.LoadMoreAccountMedia).
							Children(func() {
								ui.Text(func() string {
									if a.AccountMoreBusy.Get() {
										return "正在加载下一页…"
									}
									return "加载下一页"
								})
							})
						ui.ButtonBase().Label("连续多抓 3 页").Style(styleActionPrimary).
							Disabled(a.AccountMoreBusy).
							OnClick(func() { a.LoadMoreAccountPages(3) }).
							Children(func() {
								ui.Text(func() string {
									if a.AccountMoreBusy.Get() {
										return "正在连续抓取…"
									}
									return "连续多抓 3 页"
								})
							})
					})
				})
			}, func() {
				ui.Show(func() bool { return len(a.AccountRows.Get()) > 0 }, func() {
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(8, 14),
						s.Background(colorCard2),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(colorBorder),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Wrap(true),
						s.Gap(8),
					).Children(func() {
						ui.Text(func() string {
							n := len(a.AccountRows.Get())
							if a.AuthLoggedIn.Get() {
								return fmt.Sprintf("已加载全部可访问历史媒体（共 %d 项；部分已删除或不可见推文不会计入）", n)
							}
							return fmt.Sprintf("已到达免登录抓取末尾（共 %d 项）· 登录后可解锁完整历史", n)
						}).Style(styleMetaText)

						ui.Show(func() bool { return !a.AuthLoggedIn.Get() }, func() {
							ui.ButtonBase().Label("登录 X 解锁更多").Style(styleChipBtn, s.Background(colorBrandSoft), s.BorderColor(colorAccentBorder), s.TextColor(colorBrandFg)).
								OnClick(a.HandleAuthButtonClick).
								Children(func() {
									ui.Icon(iconLogin).Style(s.Width(11), s.Height(11))
									ui.Text("一键登录 X 解锁更多")
								})
						})
					})
				})
			})
		})
	})
}

func (a *App) accountProfileCard() {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Radius(11),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Wrap(true),
		s.Gap(12),
		s.Enter(s.Opacity(0), s.Y(8)),
		ui.Animate(trMicro),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(11), s.Grow(1), s.Shrink(1), s.MinWidth(220)).Children(func() {
			// Circular avatar.
			ui.Box().Style(
				s.Width(42),
				s.Height(42),
				s.Shrink(0),
				s.Radius(999),
				s.Background(colorBrandSoft),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				ui.Show(func() bool { return a.AccountAvatar.Get() != nil }, func() {
					ui.Image(a.AccountAvatar).Fit(ui.Cover).Style(s.Width(42), s.Height(42))
				}, func() {
					ui.Icon(iconUser).Style(s.Width(18), s.Height(18), s.TextColor(colorBrandFg))
				})
			})

			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
					ui.Text(func() string {
						if p := a.AccountProfile.Get(); p != nil {
							if p.Name != "" {
								return p.Name
							}
							return p.ScreenName
						}
						return ""
					}).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))

					ui.Text(func() string {
						if p := a.AccountProfile.Get(); p != nil && p.ScreenName != "" {
							return "@" + p.ScreenName
						}
						return ""
					}).Style(styleMetaText)

					ui.Show(func() bool {
						p := a.AccountProfile.Get()
						return p != nil && p.Verified
					}, func() {
						ui.Text("已认证").Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
					})
				})

				ui.Show(func() bool {
					p := a.AccountProfile.Get()
					return p != nil && p.Description != ""
				}, func() {
					ui.Text(func() string {
						if p := a.AccountProfile.Get(); p != nil {
							return p.Description
						}
						return ""
					}).Style(styleMetaText, s.MaxLines(1))
				})
			})
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).Children(func() {
			ui.Show(func() bool {
				p := a.AccountProfile.Get()
				return p != nil && p.Followers > 0
			}, func() {
				ui.Text(func() string {
					if p := a.AccountProfile.Get(); p != nil {
						return "粉丝 " + twitter.FormatCount(p.Followers)
					}
					return ""
				}).Style(stylePill, s.Background(colorMutedBg), s.TextColor(colorMutedFg))
			})

			ui.Show(func() bool {
				p := a.AccountProfile.Get()
				return p != nil && p.MediaCount > 0
			}, func() {
				ui.Text(func() string {
					if p := a.AccountProfile.Get(); p != nil {
						return "总媒体 " + twitter.FormatCount(p.MediaCount)
					}
					return ""
				}).Style(stylePill, s.Background(colorVideoBg), s.TextColor(colorVideoFg))
			})
		})
	})
}

func (a *App) accountMediaCard(row *MediaRow) {
	m := row.Item
	pillBg, pillFg := mediaTypeColors(m.Type)

	ui.Column().Style(
		styleAccountMediaCard,
		s.When(row.Selected, s.BorderColor(colorBrandBg)),
	).Children(func() {
		// Upper block: metadata bar, 16:9 bounded thumbnail, and caption snippet.
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			// Top row: selection checkbox + type/resolution pills + engagement stats.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Checkbox(row.Selected, "").Label("选择媒体").OnChange(func() {
						a.AccountSelRev.Update(func(v int) int { return v + 1 })
					})
					ui.Text(m.Type.DisplayLabel()).Style(stylePill, s.Background(pillBg), s.TextColor(pillFg))
					if res := m.ResolutionText(); res != "" {
						ui.Text(res).Style(styleMetaText)
					}
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					if row.Likes > 0 {
						ui.Text("♥ " + twitter.FormatCount(row.Likes)).Style(styleMetaText)
					}
					if row.Views > 0 {
						ui.Text("▶ " + twitter.FormatCount(row.Views)).Style(styleMetaText)
					}
				})
			})

			// Interactive 16:9 preview thumbnail backed by MyGo's LRU-bounded netimage cache
			// (MaxSide 420, 128 MB hard RAM cap, auto-cancels when scrolled offscreen).
			ui.Box().Group().OnClick(func() { a.OpenPreview(row) }).
				Tooltip("点击播放 / 预览").
				Style(
					s.Width(s.Fill),
					s.Height(152),
					s.Radius(9),
					s.Background(colorSubtle),
					s.Overflow(s.Clip),
					s.Position(s.Relative),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				if !a.customThumbLoader && m.ThumbnailURL != "" {
					netimage.Image(thumbnailURLForCard(m.ThumbnailURL), netimage.Options{
						MaxSide:     420,
						Fit:         ui.Cover,
						Placeholder: colorSubtle,
					}).Style(s.Width(s.Fill), s.Height(152), s.Position(s.Relative))
				} else {
					if m.ThumbnailURL != "" {
						a.fetchThumbnailAsync(ui.Current(), row)
					}
					ui.Show(func() bool { return row.Thumb.Get() != nil }, func() {
						ui.Image(row.Thumb).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(152))
					}, func() {
						ui.Text("加载封面中…").Style(styleMetaText)
					})
				}

				// Centered bouncy play overlay.
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					ui.Box().Style(
						s.Width(42),
						s.Height(42),
						s.Radius(999),
						s.Background(colorScrim),
						s.TextColor(colorWhite),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.GroupHover(s.Scale(1.14), s.Background(colorBrandBg), s.TextColor(colorOnBrand)),
						ui.Animate(trBouncy),
					).Children(func() {
						if m.Type == twitter.MediaPhoto {
							ui.Icon(iconEye).Style(s.Width(18), s.Height(18))
						} else {
							ui.Icon(iconPlay).Style(s.Width(17), s.Height(17))
						}
					})
				})

				// Bottom-right duration badge for videos.
				if dur := m.DurationText(); dur != "" {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Bottom(8),
						s.Right(8),
						s.Padding(2, 7),
						s.Radius(6),
						s.Background(colorScrim),
						s.TextColor(colorWhite),
					).Children(func() {
						ui.Text(dur).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(colorWhite))
					})
				}
			})

			// Tweet caption preview (clamped to 2 lines so card height stays deterministic).
			if row.TweetText != "" {
				ui.Text(row.TweetText).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.MaxLines(2))
			}
		})

		// Quality / GIF format selector + action buttons pinned to card bottom.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(6)).Children(func() {
			switch m.Type {
			case twitter.MediaVideo:
				if len(row.VariantLabels) > 1 {
					ui.Select(row.SelectedVariant, row.VariantLabels).Label("视频清晰度")
				} else if len(row.VariantLabels) == 1 {
					ui.Text(row.VariantLabels[0]).Style(styleMetaText)
				}
			case twitter.MediaGIF:
				ui.Segmented(row.GIFModeIdx, "转为 .gif", "原画 MP4")
			default:
				if len(row.VariantLabels) > 0 {
					ui.Text(row.VariantLabels[0]).Style(styleMetaText)
				}
			}

			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.ButtonBase().Label("预览").Style(styleActionGhost).OnClick(func() { a.OpenPreview(row) }).
					Children(func() {
						ui.Icon(iconPlay).Style(s.Width(11), s.Height(11))
						ui.Text("预览")
					})
				ui.ButtonBase().Label("下载").Style(styleActionPrimary).OnClick(func() { a.EnqueueMedia(row) }).
					Children(func() {
						ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
						ui.Text("下载")
					})
			})
		})
	})
}

// previewDialog renders the in-app cinema preview modal using MyGo's native GPU VideoPlayer
// (Windows Media Foundation on Windows) or full-resolution photo viewer.
func (a *App) previewDialog() {
	ui.Dialog(a.PreviewOpen, func(panel ui.Element) {
		panel.Style(stylePreviewPanel)

		// Header row: author + media type badge + close button.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(1)).Children(func() {
				ui.Text("媒体预览").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				ui.Text(func() string {
					if r := a.PreviewRow.Get(); r != nil {
						parts := []string{r.Item.Type.DisplayLabel()}
						if r.Item.AuthorHandle != "" {
							parts = append(parts, "@"+r.Item.AuthorHandle)
						}
						if res := r.Item.ResolutionText(); res != "" {
							parts = append(parts, res)
						}
						return strings.Join(parts, " · ")
					}
					return ""
				}).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
			})

			ui.ButtonBase().Label("关闭预览").Style(styleActionGhost).OnClick(a.ClosePreview).Children(func() {
				ui.Icon(iconClose).Style(s.Width(12), s.Height(12))
				ui.Text("关闭")
			})
		})

		// Cinema stage (16:9 dark container).
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(400),
			s.Radius(11),
			s.Background(s.Hex("#05070B")),
			s.BorderWidth(1),
			s.BorderColor(colorBorder),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Dynamic(func() {
				player := a.PreviewPlayer.Get()
				if player != nil {
					ui.Box().Style(s.Width(s.Fill), s.Height(400), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Video(player).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(400))
						ui.Show(func() bool { return !player.Ready() || player.Buffering() }, func() {
							ui.Box().Style(
								s.Position(s.Absolute),
								s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
								s.Align(s.Center),
								s.Justify(s.Center),
							).Children(func() {
								ui.Show(func() bool { return !player.Ready() && a.PreviewPhoto.Get() != nil }, func() {
									ui.Image(a.PreviewPhoto).Fit(ui.Contain).Style(
										s.Position(s.Absolute),
										s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
										s.Width(s.Fill), s.Height(400),
									)
								})
								ui.Row().Style(
									s.Padding(7, 13),
									s.Radius(999),
									s.Background(colorScrim),
									s.Align(s.Center),
									s.Gap(8),
								).Children(func() {
									ui.Spinner().Label("视频缓冲中")
									ui.Text(func() string {
										if err := player.Err(); err != nil {
											return "播放流加载失败，可直接点击下方下载"
										}
										return "正在缓冲高清视频流…"
									}).Style(s.FontSize(12), s.TextColor(colorWhite))
								})
							})
						})
					})
					return
				}
				if a.PreviewPhoto.Get() != nil {
					ui.Image(a.PreviewPhoto).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(400))
					return
				}
				if a.PreviewLoading.Get() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Spinner().Label("加载预览")
						ui.Text("正在加载高清媒体预览…").Style(s.FontSize(13), s.TextColor(colorWhite))
					})
					return
				}
				ui.Text("暂无可预览画面").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
		})

		// Interactive video playback controls bar (when native GPU player is active).
		ui.Dynamic(func() {
			player := a.PreviewPlayer.Get()
			if player == nil {
				return
			}
			posFrac := ui.NewSignal(0.0)
			ui.Watch(func() float64 {
				pos := player.Position()
				dur := player.Duration()
				if dur <= 0 {
					return 0
				}
				frac := float64(pos) / float64(dur)
				if frac < 0 {
					return 0
				}
				if frac > 1 {
					return 1
				}
				return frac
			}, func(v, _ float64) {
				posFrac.Set(v)
			})

			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(8, 12),
				s.Radius(9),
				s.Background(colorCard2),
				s.BorderWidth(1),
				s.BorderColor(colorBorder),
				s.Align(s.Center),
				s.Gap(10),
			).Children(func() {
				ui.ButtonBase().Label("播放或暂停").Style(styleActionGhost).OnClick(func() {
					if player.Playing() {
						player.Pause()
					} else {
						player.Play()
					}
				}).Children(func() {
					ui.Show(player.Playing, func() {
						ui.Icon(iconPause).Style(s.Width(13), s.Height(13))
					}, func() {
						ui.Icon(iconPlay).Style(s.Width(13), s.Height(13))
					})
				})

				ui.Text(func() string {
					return formatDurationClock(player.Position())
				}).Style(styleMetaText)

				ui.Slider(posFrac, 0, 1).
					Label("播放进度").
					Style(s.Grow(1)).
					OnChange(func() {
						dur := player.Duration()
						if dur > 0 {
							target := time.Duration(posFrac.Peek() * float64(dur))
							player.Seek(target)
						}
					})

				ui.Text(func() string {
					return formatDurationClock(player.Duration())
				}).Style(styleMetaText)

				ui.ButtonBase().Label("静音").Style(styleActionGhost).OnClick(func() {
					player.SetMuted(!player.Muted())
				}).Children(func() {
					ui.Show(player.Muted, func() {
						ui.Icon(iconVolOff).Style(s.Width(14), s.Height(14))
					}, func() {
						ui.Icon(iconVolOn).Style(s.Width(14), s.Height(14))
					})
				})
			})
		})

		// Fallback info message (e.g., if OS has no native codec).
		ui.Show(func() bool { return a.PreviewFallback.Get() != "" }, func() {
			ui.Text(a.PreviewFallback).Style(s.FontSize(11), s.TextColor(colorWarnFg))
		})

		// Tweet text snippet.
		ui.Show(func() bool {
			r := a.PreviewRow.Get()
			return r != nil && r.TweetText != ""
		}, func() {
			ui.Text(func() string {
				if r := a.PreviewRow.Get(); r != nil {
					return r.TweetText
				}
				return ""
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
		})

		// Bottom action bar: variant selector + copy + immediate download.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				r := a.PreviewRow.Get()
				if r == nil {
					return
				}
				switch r.Item.Type {
				case twitter.MediaVideo:
					if len(r.VariantLabels) > 1 {
						ui.Select(a.PreviewVariant, r.VariantLabels).
							Label("切换预览清晰度").
							OnChange(func() { a.SwitchPreviewVariant(a.PreviewVariant.Peek()) })
					}
				case twitter.MediaGIF:
					ui.Segmented(r.GIFModeIdx, "转为 .gif", "原画 MP4")
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.ButtonBase().Label("复制直链").Style(styleActionGhost).OnClick(func() {
					a.CopyMediaURL(a.PreviewRow.Peek())
				}).Children(func() {
					ui.Icon(iconCopy).Style(s.Width(13), s.Height(13))
					ui.Text("复制直链")
				})
				ui.ButtonBase().Label("立即下载").Style(styleActionPrimary).OnClick(func() {
					a.EnqueueMedia(a.PreviewRow.Peek())
				}).Children(func() {
					ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
					ui.Text("立即下载")
				})
			})
		})
	})
}
