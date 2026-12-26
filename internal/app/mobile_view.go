package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/egoist/mygo/ui/netimage"

	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

const mobileKeyboardInsetThreshold float32 = 120

// mobileShell renders the Google Material Design 3 (M3) edge-to-edge mobile UI:
// - Edge-to-edge M3 Top App Bar (extends its background up behind the status bar without double padding)
// - Fade-through animated tab views with 48dp touch targets, Material Ink ripples, spring press feedback & haptics
// - M3 Bottom Navigation Bar with matched-geometry sliding active pill, bouncy queue badge, and IME auto-hide
// - M3 Bottom Sheets (Settings, X Login, Account Filters, Media Preview with Android MediaPlayer & Zoomable photo)
func (a *App) mobileShell() {
	a.mobileTopBar()

	// Main tab content area: MyGo's engine root already insets the window for system bars and
	// the soft keyboard, so this container uses Padding(0) and fills 100% of available space above the IME.
	ui.Box().Label("mobile-body").Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(func() bool { return a.ActiveTab.Get() == TabLinks }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.985)),
				s.Exit(s.Opacity(0), s.Y(-6)),
				ui.Animate(trM3Screen),
			).Children(func() {
				a.mobileLinksTab()
			})
		})
		ui.Show(func() bool { return a.ActiveTab.Get() == TabAccount }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.985)),
				s.Exit(s.Opacity(0), s.Y(-6)),
				ui.Animate(trM3Screen),
			).Children(func() {
				a.mobileAccountTab()
			})
		})
		ui.Show(func() bool { return a.ActiveTab.Get() == TabQueue }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.985)),
				s.Exit(s.Opacity(0), s.Y(-6)),
				ui.Animate(trM3Screen),
			).Children(func() {
				a.mobileQueueTab()
			})
		})
	})

	a.mobileBottomNavBar()

	// Material Design 3 Bottom Sheets (swipe-to-dismiss + Android Predictive Back).
	a.mobileSettingsSheet()
	a.mobileAuthSheet()
	a.mobileLinkOptionsSheet()
	a.mobileAccountFilterSheet()
	a.mobilePreviewSheet()
}

// mobileTopBar renders an edge-to-edge Material Design 3 Small Top App Bar (54dp)
// whose surface color extends seamlessly upward behind the Android status bar.
func (a *App) mobileTopBar() {
	c := ui.Current()
	safe := c.SafeArea()

	ui.Column().Label("mobile-topbar").Style(styleM3TopBar).Children(func() {
		// Edge-to-edge backdrop strip extending upward behind the system status bar / cutout.
		ui.Box().Style(s.Dynamic(func() s.Attr {
			in := safe.Get()
			return s.Of(
				s.Position(s.Absolute),
				s.Left(-in.Left),
				s.Right(-in.Right),
				s.Bottom(s.Percent(100)),
				s.Height(in.Top),
				s.Background(colorTitleBar),
			)
		}))

		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(54),
			s.Padding(0, 6, 0, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
		).Children(func() {
			// Leading brand emblem + reactive M3 destination title.
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(
					s.Width(32),
					s.Height(32),
					s.Radius(10),
					s.Background(colorBrandBg),
					s.TextColor(colorOnBrand),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Shrink(0),
					s.Shadow(shadowBrand),
				).Children(func() {
					ui.Icon(iconBrand).Style(s.Width(16), s.Height(16), s.TextColor(colorOnBrand))
				})

				ui.Column().Style(s.Gap(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					ui.Text("XFlow").Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.MaxLines(1))
					ui.Text(func() string {
						switch a.ActiveTab.Get() {
						case TabAccount:
							return "账号媒体抓取"
						case TabQueue:
							return "下载队列"
						default:
							return "X 视频 · GIF · 图片下载"
						}
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MaxLines(1))
				})
			})

			// Trailing actions: X Login status pill + 48dp Settings icon button.
			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
				authBtn := ui.ButtonBase().
					Label("X 账号登录").
					Style(
						s.MinHeight(38),
						s.MaxWidth(158),
						s.Padding(0, 11),
						s.Radius(19),
						s.Position(s.Relative),
						s.Overflow(s.Clip),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(5),
						s.BorderWidth(1),
						s.Cursor(s.CursorPointer),
						s.Pressed(s.Scale(0.93)),
						ui.Animate(trM3Press),
						s.Dynamic(func() s.Attr {
							if a.AuthLoggedIn.Get() {
								return s.Of(s.Background(colorOkBg), s.BorderColor(colorOkBorder), s.TextColor(colorOkFg))
							}
							return s.Of(s.Background(colorBrandSoft), s.BorderColor(colorAccentBorder), s.TextColor(colorBrandFg))
						}),
					).
					OnClick(func() {
						a.Haptic("light")
						a.HandleAuthButtonClick()
					}).
					Children(func() {
						ui.Show(a.AuthLoggedIn, func() {
							ui.Icon(iconShieldCheck).Style(s.Width(14), s.Height(14), s.Shrink(0))
						}, func() {
							ui.Icon(iconLogin).Style(s.Width(14), s.Height(14), s.Shrink(0))
						})
						ui.Text(a.AuthDisplayLabel).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.MaxLines(1), s.Shrink(1), s.Overflow(s.Clip))
					})
				mobile.Ink(authBtn)

				settingsBtn := ui.ButtonBase().
					Label("设置").
					Style(styleM3IconBtn48, s.Pressed(s.Scale(0.88), s.Rotate(24), s.Background(colorSubtle))).
					OnClick(func() {
						a.Haptic("light")
						a.OpenSettings()
					}).
					Children(func() {
						ui.Icon(iconSettings).Style(s.Width(21), s.Height(21))
					})
				mobile.Ink(settingsBtn)
			})
		})
	})
}

// mobileBottomNavBar renders the Material Design 3 Navigation Bar with matched-geometry sliding
// active pill, bouncy live queue badge, edge-to-edge bottom gesture backdrop, and automatic IME hiding.
func (a *App) mobileBottomNavBar() {
	c := ui.Current()
	safe := c.SafeArea()

	activeQueueCount := ui.NewMemo(func() int {
		_ = a.QueueRevision.Get()
		n := 0
		for _, r := range a.QueueRows.Get() {
			if r.Status.Get().IsActive() {
				n++
			}
		}
		return n
	})
	totalQueueCount := ui.NewMemo(func() int {
		_ = a.QueueRevision.Get()
		return len(a.QueueRows.Get())
	})

	bar := ui.Column().
		Role(ui.RoleTabList).
		Label("mobile-bottombar").
		Hidden(func() bool { return safe.Get().Bottom > mobileKeyboardInsetThreshold }).
		Style(styleM3BottomBar)

	bar.Children(func() {
		// Edge-to-edge backdrop strip extending downward under the Android gesture bar.
		ui.Box().Style(s.Dynamic(func() s.Attr {
			in := safe.Get()
			h := in.Bottom
			if h > mobileKeyboardInsetThreshold {
				h = 0
			}
			return s.Of(
				s.Position(s.Absolute),
				s.Left(-in.Left),
				s.Right(-in.Right),
				s.Top(s.Percent(100)),
				s.Height(h),
				s.Background(colorTitleBar),
			)
		}))

		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(64),
			s.Align(s.Center),
		).Children(func() {
			a.mobileNavItem(TabLinks, iconLink, "链接解析", nil)
			a.mobileNavItem(TabAccount, iconUser, "账号抓取", nil)
			a.mobileNavItem(TabQueue, iconDownload, "下载队列", func() string {
				if active := activeQueueCount.Get(); active > 0 {
					return fmt.Sprintf("%d", active)
				}
				if total := totalQueueCount.Get(); total > 0 {
					return fmt.Sprintf("%d", total)
				}
				return ""
			})
		})
	})
}

func (a *App) mobileNavItem(tab int, ic *ui.SVG, label string, badgeFn func() string) {
	isSelected := func() bool { return a.ActiveTab.Get() == tab }
	pressed := ui.NewSignal(false)

	item := ui.Column().
		Role(ui.RoleTab).
		Label(label).
		Checked(isSelected).
		Style(
			s.Grow(1),
			s.Height(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(3),
			s.Cursor(s.CursorPointer),
		).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				pressed.Set(true)
			case ui.PointerRelease, ui.PointerCancel:
				pressed.Set(false)
			}
		}).
		OnClick(func() {
			pressed.Set(false)
			if a.ActiveTab.Peek() != tab {
				a.Haptic("selection")
				a.ActiveTab.Set(tab)
			}
		})

	// Material Design 3 pill-scoped feedback (never draws a sharp rectangular box around the tab cell).
	item.Children(func() {
		// M3 64x32dp rounded pill slot with matched-geometry sliding active indicator & rounded press state.
		ui.Box().Style(
			s.Width(64),
			s.Height(32),
			s.Radius(16),
			s.Position(s.Relative),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if pressed.Get() {
					return s.Scale(0.92)
				}
				return s.Scale(1.0)
			}),
			ui.Animate(trM3Press),
		).Children(func() {
			// Subtle rounded press highlight strictly clipped to the 64x32dp capsule (never a square).
			ui.Show(func() bool { return pressed.Get() && !isSelected() }, func() {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Radius(16),
					s.Background(colorSubtle),
					s.Opacity(0.75),
					s.Enter(s.Scale(0.75), s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					ui.Animate(trM3Press),
				)
			})

			ui.Show(isSelected, func() {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Radius(16),
					s.Background(colorBrandSoft),
					s.Enter(s.Scale(0.72), s.Opacity(0)),
					s.Exit(s.Scale(0.78), s.Opacity(0)),
					ui.Animate(trM3NavPill),
				)
			})

			ui.Box().Style(
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					if isSelected() {
						return s.Of(s.TextColor(colorBrandFg), s.Scale(1.06))
					}
					return s.Of(s.TextColor(s.Palette.TextMuted), s.Scale(1.0))
				}),
				ui.Animate(trM3Pop),
			).Children(func() {
				ui.Icon(ic).Style(s.Width(21), s.Height(21))
			})

			if badgeFn != nil {
				ui.Show(func() bool { return badgeFn() != "" }, func() {
					ui.Text(badgeFn).Style(
						s.Position(s.Absolute),
						s.Top(-2),
						s.Right(6),
						s.Padding(1, 5),
						s.Radius(999),
						s.FontSize(10),
						s.FontWeight(s.Bold),
						s.Background(colorBrandBg),
						s.TextColor(colorOnBrand),
						s.Enter(s.Scale(0.35), s.Opacity(0)),
						s.Exit(s.Scale(0.35), s.Opacity(0)),
						ui.Animate(trM3Pop),
					)
				})
			}
		})

		ui.Text(label).Style(
			s.FontSize(12),
			s.NoWrap(true),
			ui.Animate(trM3Press),
			s.Dynamic(func() s.Attr {
				if isSelected() {
					return s.Of(s.FontWeight(s.Semibold), s.TextColor(colorBrandFg))
				}
				return s.Of(s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
			}),
		)
	})
}

// mobileLinksTab renders the Material Design 3 Link Parser tab with unobstructed top browsing
// and a thumb-friendly bottom composer dock sitting right above the bottom navigation bar / IME keyboard.
func (a *App) mobileLinksTab() {
	visibleMediaCount := ui.NewMemo(func() int {
		n := 0
		for _, entry := range a.Tweets.Get() {
			for _, row := range entry.Rows {
				if a.MediaRowVisible(row) {
					n++
				}
			}
		}
		return n
	})

	hasParsedContent := ui.NewMemo(func() bool {
		return len(a.Tweets.Get()) > 0 || len(a.ParseFailures.Get()) > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
		// Upper unobstructed browsing area (occupies almost the entire viewport).
		ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Show(hasParsedContent, func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14, 16, 14), s.Gap(10)).Children(func() {
					// Compact results header & batch actions.
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text("已解析媒体").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
							ui.Text(func() string {
								return fmt.Sprintf("%d", visibleMediaCount.Get())
							}).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
						})

						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							dlAllBtn := ui.ButtonBase().
								Label("全部下载").
								Style(styleM3TonalBtn, s.MinHeight(36), s.Padding(0, 13)).
								Disabled(func() bool { return visibleMediaCount.Get() == 0 }).
								OnClick(func() {
									a.Haptic("medium")
									a.EnqueueAllVisible()
								}).
								Children(func() {
									ui.Icon(iconDownload).Style(s.Width(14), s.Height(14))
									ui.Text("全部下载")
								})
							mobile.Ink(dlAllBtn)

							clrResBtn := ui.ButtonBase().
								Label("清空列表").
								Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 12)).
								OnClick(func() {
									a.Haptic("light")
									a.ClearParsed()
								}).
								Children(func() { ui.Text("清空") })
							mobile.Ink(clrResBtn)
						})
					})

					// Compact M3 Filter Chips for parsed media type.
					a.mobileMediaTypeChips(a.MediaFilter)

					ui.For(a.ParseFailures, func(f ParseFailure) string { return f.ID }, func(f ParseFailure) {
						a.parseFailureCard(f)
					})
					ui.For(a.Tweets, func(e *ParsedTweetEntry) string { return e.Key }, func(e *ParsedTweetEntry) {
						a.mobileTweetCard(e)
					})
				})
			}, func() {
				// Clean centered empty state with thumb-zone one-tap paste shortcut.
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(80, 22, 24, 22),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(12),
				).Children(func() {
					ui.Box().Style(
						s.Width(54),
						s.Height(54),
						s.Radius(18),
						s.Background(colorBrandSoft),
						s.TextColor(colorBrandFg),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
						ui.Icon(iconShare).Style(s.Width(24), s.Height(24))
					})
					ui.Text("等待解析推文链接").Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
					ui.Text("可在下方直接粘贴 X / Twitter 链接，或在 X App 中点「分享 → 用 XFlow 下载」，视频与 GIF 自动存入系统相册。").
						Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))

					// Convenient thumb-reachable quick actions right above the bottom composer.
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Justify(s.Center), s.Gap(8), s.PaddingTop(6)).Children(func() {
						quickPaste := ui.ButtonBase().
							Label("一键粘贴链接").
							Style(styleM3TonalBtn, s.MinHeight(40), s.Padding(0, 16)).
							OnClick(func() {
								a.Haptic("light")
								a.PasteFromClipboard()
							}).
							Children(func() {
								ui.Icon(iconCopy).Style(s.Width(15), s.Height(15))
								ui.Text("从剪贴板粘贴")
							})
						mobile.Ink(quickPaste)

						prefChip := ui.ButtonBase().
							Label("打开下载偏好").
							Style(styleM3OutlinedBtn, s.MinHeight(40), s.Padding(0, 14)).
							OnClick(func() {
								a.Haptic("light")
								a.LinkOptionsOpen.Set(true)
							}).
							Children(func() {
								ui.Icon(iconFilter).Style(s.Width(14), s.Height(14))
								ui.Text(func() string {
									return a.DefaultQuality.Get() + " · " + a.DefaultGIFMode.Get()
								}).Style(s.FontSize(12))
							})
						mobile.Ink(prefChip)
					})
				})
			})
		})

		// Bottom thumb-friendly composer dock: always within effortless thumb reach and floats directly above IME keyboard.
		ui.Column().Label("mobile-links-dock").Style(
			s.Width(s.Fill),
			s.Padding(8, 12, 10, 12),
			s.Background(colorTitleBar),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colorBorder),
			s.Gap(6),
			s.Shrink(0),
		).Children(func() {
			ui.Show(func() bool { return a.Parsing.Get() && a.ParseProgress.Get() != "" }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, 6)).Children(func() {
					ui.Spinner().Label("正在解析推文")
					ui.Text(a.ParseProgress).Style(styleMetaText, s.MaxLines(1))
				})
			})

			ui.Row().Style(
				s.Width(s.Fill),
				s.MinHeight(48),
				s.Padding(4, 6, 4, 6),
				s.Radius(24),
				s.Background(colorCard),
				s.BorderWidth(1),
				s.BorderColor(colorBorderStrong),
				s.Shadow(shadowSoft),
				s.Align(s.Center),
				s.Gap(5),
			).Children(func() {
				pasteBtn := ui.ButtonBase().
					Label("剪贴板粘贴").
					Style(
						s.Width(36),
						s.Height(36),
						s.Radius(18),
						s.Position(s.Relative),
						s.Overflow(s.Clip),
						s.Background(colorSubtle),
						s.TextColor(s.Palette.Text),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Shrink(0),
						s.HitSlop(4),
						s.Pressed(s.Scale(0.90)),
						ui.Animate(trM3Press),
					).
					OnClick(func() {
						a.Haptic("light")
						a.PasteFromClipboard()
					}).
					Children(func() {
						ui.Icon(iconCopy).Style(s.Width(16), s.Height(16))
					})
				mobile.Ink(pasteBtn)

				ui.TextInputBase(a.InputText).
					Keyboard(ui.KeyboardURL).
					ReturnKey(ui.ReturnGo).
					Placeholder("粘贴 X 推文或直播链接…").
					OnSubmit(func() {
						if !a.Parsing.Peek() {
							a.Haptic("light")
							a.ParseInput()
						}
					}).
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.MinHeight(36),
						s.Padding(8, 4),
						s.Overflow(s.Clip),
						s.FontSize(14),
						s.TextColor(s.Palette.Text),
					)

				ui.Show(func() bool { return a.InputText.Get() != "" }, func() {
					clrBtn := ui.ButtonBase().
						Label("清空").
						Style(
							s.Width(28),
							s.Height(28),
							s.Radius(14),
							s.Background(colorSubtle),
							s.TextColor(s.Palette.TextMuted),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Shrink(0),
							s.HitSlop(5),
							s.Pressed(s.Scale(0.88)),
							ui.Animate(trM3Press),
						).
						OnClick(func() {
							a.Haptic("light")
							a.ClearInput()
						}).
						Children(func() {
							ui.Icon(iconClose).Style(s.Width(12), s.Height(12))
						})
					mobile.Ink(clrBtn)
				})

				optBtn := ui.ButtonBase().
					Label("下载选项").
					Style(
						s.Width(36),
						s.Height(36),
						s.Radius(18),
						s.Position(s.Relative),
						s.Overflow(s.Clip),
						s.Background(colorSubtle),
						s.TextColor(s.Palette.Text),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Shrink(0),
						s.HitSlop(4),
						s.Pressed(s.Scale(0.90)),
						ui.Animate(trM3Press),
					).
					OnClick(func() {
						a.Haptic("light")
						a.LinkOptionsOpen.Set(true)
					}).
					Children(func() {
						ui.Icon(iconFilter).Style(s.Width(16), s.Height(16))
					})
				mobile.Ink(optBtn)

				parseBtn := ui.ButtonBase().
					Label("解析链接").
					Style(styleM3FilledBtn, s.MinHeight(38), s.Padding(0, 14), s.Radius(19), s.Shrink(0)).
					Disabled(func() bool {
						return a.Parsing.Get() || strings.TrimSpace(a.InputText.Get()) == ""
					}).
					OnClick(func() {
						a.Haptic("light")
						a.ParseInput()
					}).
					Children(func() {
						ui.Show(a.Parsing, func() {
							ui.Spinner().Label("正在解析推文")
						}, func() {
							ui.Icon(iconSparkles).Style(s.Width(15), s.Height(15))
						})
						ui.Text(func() string {
							if a.Parsing.Get() {
								return "解析中"
							}
							return "解析"
						}).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					})
				mobile.Ink(parseBtn)
			})
		})
	})
}

func (a *App) mobileMediaTypeChips(sig *ui.Signal[int]) {
	labels := []string{"全部", "视频", "GIF", "图片"}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
		for idx, lbl := range labels {
			i := idx
			text := lbl
			active := func() bool { return sig.Get() == i }
			chip := ui.ButtonBase().
				Label(text).
				Style(
					styleM3FilterChip,
					s.When(active, styleM3FilterChipActive),
				).
				OnClick(func() {
					a.Haptic("selection")
					sig.Set(i)
				}).
				Children(func() {
					ui.Show(active, func() {
						ui.Box().Style(
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Enter(s.Scale(0.3), s.Opacity(0)),
							s.Exit(s.Scale(0.3), s.Opacity(0)),
							ui.Animate(trM3Pop),
						).Children(func() {
							ui.Icon(iconCheck).Style(s.Width(13), s.Height(13))
						})
					})
					ui.Text(text)
				})
			mobile.Ink(chip)
		}
	})
}

func (a *App) mobileTweetCard(entry *ParsedTweetEntry) {
	hasVisibleRows := ui.NewMemo(func() bool {
		for _, row := range entry.Rows {
			if a.MediaRowVisible(row) {
				return true
			}
		}
		return false
	})

	ui.Show(hasVisibleRows, func() {
		tw := entry.Tweet
		authorTitle := tw.Author.Name
		if authorTitle == "" {
			authorTitle = tw.Author.ScreenName
		}
		handle := ""
		if tw.Author.ScreenName != "" {
			handle = "@" + tw.Author.ScreenName
		}

		ui.Column().Style(styleM3Card, s.Padding(14), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
						ui.Text(authorTitle).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.MaxLines(1))
						if handle != "" {
							ui.Text(handle).Style(styleMetaText, s.MaxLines(1))
						}
					})
					if tw.Source != "" || tw.Likes > 0 {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							if tw.Source != "" {
								ui.Text(tw.Source).Style(stylePill, s.Background(colorMutedBg), s.TextColor(colorMutedFg))
							}
							if tw.Likes > 0 {
								ui.Text("♥ " + twitter.FormatCount(tw.Likes)).Style(styleMetaText)
							}
						})
					}
				})

				rmBtn := ui.ButtonBase().
					Label("移除").
					Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 12), s.HitSlop(4)).
					OnClick(func() {
						a.Haptic("light")
						a.RemoveTweet(entry.Key)
					}).
					Children(func() { ui.Text("移除").Style(s.FontSize(12)) })
				mobile.Ink(rmBtn)
			})

			if tw.Text != "" {
				ui.Text(tw.Text).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.MaxLines(3))
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				for _, row := range entry.Rows {
					a.mobileMediaItemCard(row)
				}
			})
		})
	})
}

func (a *App) mobileMediaItemCard(row *MediaRow) {
	c := ui.Current()
	ui.Show(func() bool { return a.MediaRowVisible(row) }, func() {
		m := row.Item
		pillBg, pillFg := mediaTypeColors(m.Type)

		justQueued := ui.NewSignal(false)
		justCopied := ui.NewSignal(false)
		stopQueueFlash := func() {}
		stopCopyFlash := func() {}
		ui.OnCleanup(func() {
			stopQueueFlash()
			stopCopyFlash()
		})

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12),
			s.Radius(14),
			s.Background(colorCard2),
			s.BorderWidth(1),
			s.BorderColor(colorBorder),
			s.Gap(10),
			s.Enter(s.Opacity(0), s.Y(10), s.Scale(0.98)),
			ui.Animate(trM3Card),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				// Touch-friendly 96x64 thumbnail with spring press scale & play/inspect badge.
				thumbBox := ui.Box().OnClick(func() {
					a.Haptic("light")
					a.OpenPreview(row)
				}).Style(
					s.Width(96),
					s.Height(64),
					s.Shrink(0),
					s.Radius(10),
					s.Background(colorSubtle),
					s.Overflow(s.Clip),
					s.Position(s.Relative),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Pressed(s.Scale(0.94)),
					ui.Animate(trM3Press),
				).Children(func() {
					ui.Show(func() bool { return row.Thumb.Get() != nil }, func() {
						ui.Image(row.Thumb).Fit(ui.Cover).Style(s.Width(96), s.Height(64))
					}, func() {
						ui.Text(m.Type.DisplayLabel()).Style(styleMetaText)
					})
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
						ui.Box().Style(
							s.Width(32),
							s.Height(32),
							s.Radius(16),
							s.Background(colorScrim),
							s.TextColor(colorWhite),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
							if m.Type == twitter.MediaPhoto {
								ui.Icon(iconEye).Style(s.Width(15), s.Height(15))
							} else {
								ui.Icon(iconPlay).Style(s.Width(14), s.Height(14))
							}
						})
					})
				})
				mobile.Ink(thumbBox)

				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
						ui.Text(m.Type.DisplayLabel()).Style(stylePill, s.Background(pillBg), s.TextColor(pillFg))
						if m.FromQuote {
							qLabel := "引用推文"
							if m.QuoteAuthor != "" {
								qLabel = "引用 @" + m.QuoteAuthor
							}
							ui.Text(qLabel).Style(stylePill, s.Background(colorQuoteBg), s.TextColor(colorQuoteFg))
						}
					})
					var meta []string
					if res := m.ResolutionText(); res != "" {
						meta = append(meta, res)
					}
					if dur := m.DurationText(); dur != "" {
						meta = append(meta, dur)
					}
					if len(meta) > 0 {
						ui.Text(strings.Join(meta, " · ")).Style(styleCompactLabel)
					}
				})
			})

			// Resolution or GIF format selector.
			switch m.Type {
			case twitter.MediaVideo:
				if len(row.VariantLabels) > 1 {
					ui.Select(row.SelectedVariant, row.VariantLabels).Label("视频清晰度").Style(s.Width(s.Fill))
				} else if len(row.VariantLabels) == 1 {
					ui.Text(row.VariantLabels[0]).Style(styleCompactLabel)
				}
			case twitter.MediaGIF:
				ui.Segmented(row.GIFModeIdx, "转为 .gif", "原画 MP4").Style(s.Width(s.Fill))
			default:
				if len(row.VariantLabels) > 0 {
					ui.Text(row.VariantLabels[0]).Style(styleCompactLabel)
				}
			}

			// 44-48dp M3 action buttons with live animated confirmation feedback.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				dlBtn := ui.ButtonBase().
					Label("下载").
					Style(
						styleM3FilledBtn,
						s.MinHeight(44),
						s.Grow(1),
						s.When(justQueued, s.Of(s.Background(colorOkFg), s.TextColor(colorOnOk))),
					).
					OnClick(func() {
						a.Haptic("medium")
						a.EnqueueMedia(row)
						justQueued.Set(true)
						stopQueueFlash()
						stopQueueFlash = c.After(1100*time.Millisecond, func() {
							justQueued.Set(false)
						})
					}).
					Children(func() {
						ui.Show(justQueued, func() {
							ui.Box().Style(s.Enter(s.Scale(0.4), s.Opacity(0)), ui.Animate(trM3Pop)).Children(func() {
								ui.Icon(iconCheck).Style(s.Width(16), s.Height(16))
							})
						}, func() {
							ui.Icon(iconDownload).Style(s.Width(15), s.Height(15))
						})
						ui.Text(func() string {
							if justQueued.Get() {
								return "已加入队列"
							}
							return "下载"
						})
					})
				mobile.Ink(dlBtn)

				prevBtn := ui.ButtonBase().
					Label("预览").
					Style(styleM3TonalBtn, s.MinHeight(44), s.Padding(0, 14)).
					OnClick(func() {
						a.Haptic("light")
						a.OpenPreview(row)
					}).
					Children(func() { ui.Text("预览") })
				mobile.Ink(prevBtn)

				copyBtn := ui.ButtonBase().
					Label("复制直链").
					Style(
						styleM3OutlinedBtn,
						s.MinHeight(44),
						s.Padding(0, 12),
						s.When(justCopied, s.Of(s.Background(colorOkBg), s.BorderColor(colorOkFg), s.TextColor(colorOkFg))),
					).
					OnClick(func() {
						a.Haptic("light")
						a.CopyMediaURL(row)
						justCopied.Set(true)
						stopCopyFlash()
						stopCopyFlash = c.After(1100*time.Millisecond, func() {
							justCopied.Set(false)
						})
					}).
					Children(func() {
						ui.Show(justCopied, func() {
							ui.Box().Style(s.Enter(s.Scale(0.4), s.Opacity(0)), ui.Animate(trM3Pop)).Children(func() {
								ui.Icon(iconCheck).Style(s.Width(15), s.Height(15))
							})
						}, func() {
							ui.Icon(iconCopy).Style(s.Width(15), s.Height(15))
						})
					})
				mobile.Ink(copyBtn)
			})
		})
	})
}

// mobileAccountTab renders the Material Design 3 Account Media Explorer with unobstructed top media browsing
// and a thumb-friendly bottom search & filter dock sitting right above the bottom nav bar / IME keyboard.
func (a *App) mobileAccountTab() {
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

	activeAdvancedFilters := ui.NewMemo(func() int {
		n := 0
		if a.AccountDurFlt.Get() != DurFilterAll {
			n++
		}
		if a.AccountResFlt.Get() != ResFilterAll {
			n++
		}
		if a.AccountSort.Get() != SortNewest {
			n++
		}
		if strings.TrimSpace(a.AccountKeyword.Get()) != "" {
			n++
		}
		return n
	})

	hasAccountContext := ui.NewMemo(func() bool {
		return a.AccountProfile.Get() != nil || len(a.AccountRows.Get()) > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
		// Ultra-compact top context strip: only shown once a profile or media list is loaded so empty state stays clean
		// and active browsing maximizes vertical space for works.
		ui.Show(hasAccountContext, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12, 6, 12), s.Gap(6), s.Shrink(0)).Children(func() {
				ui.Show(func() bool { return a.AccountProfile.Get() != nil }, func() {
					a.mobileAccountProfileBanner()
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(5)).Children(func() {
						for idx, lbl := range []string{"全部", "视频", "GIF", "图片"} {
							i := idx
							text := lbl
							active := func() bool { return a.AccountTypeFlt.Get() == i }
							chip := ui.ButtonBase().
								Label("账号类型:"+text).
								Style(
									styleM3FilterChip,
									s.MinHeight(30),
									s.Padding(0, 10),
									s.When(active, styleM3FilterChipActive),
								).
								OnClick(func() {
									a.Haptic("selection")
									a.AccountTypeFlt.Set(i)
								}).
								Children(func() { ui.Text(text).Style(s.FontSize(12)) })
							mobile.Ink(chip)
						}
					})

					ui.Show(func() bool { return len(a.AccountRows.Get()) > 0 }, func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(func() string {
								return fmt.Sprintf("显示 %d / 共 %d 项", len(filtered.Get()), len(a.AccountRows.Get()))
							}).Style(styleMetaText)

							selAll := ui.ButtonBase().
								Label("全选当前").
								Style(styleM3OutlinedBtn, s.MinHeight(30), s.Padding(0, 10)).
								Disabled(func() bool { return len(filtered.Get()) == 0 }).
								OnClick(func() {
									a.Haptic("selection")
									a.SelectAllAccountVisible()
								}).
								Children(func() { ui.Text("全选").Style(s.FontSize(11)) })
							mobile.Ink(selAll)
						})
					})
				})
			})
		})

		// Responsive virtualized media grid (2 columns on portrait phone, 3-4 on tablets) with Android Pull-to-Refresh.
		ui.Show(func() bool { return len(filtered.Get()) > 0 }, func() {
			grid := ui.GridView(filtered, func(r *MediaRow) string { return r.Key }, func(r *MediaRow, _ ui.ListRow) {
				a.mobileAccountMediaCard(r)
			}).
				CellSize(172, 268).
				Label("账号媒体网格").
				KeyboardDismiss().
				Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.Padding(4, 8, 8, 8),
					s.Gap(0),
				)
			grid.PullToRefresh(a.AccountLoading, func() {
				raw := strings.TrimSpace(a.AccountInput.Peek())
				if raw == "" {
					if prof := a.AccountProfile.Peek(); prof != nil && prof.ScreenName != "" {
						a.AccountInput.Set("@" + prof.ScreenName)
						raw = "@" + prof.ScreenName
					}
				}
				if raw == "" {
					a.AccountLoading.Set(false)
					return
				}
				a.FetchAccount()
			})
		}, func() {
			ui.ScrollView().
				KeyboardDismiss().
				Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).
				PullToRefresh(a.AccountLoading, func() {
					if strings.TrimSpace(a.AccountInput.Peek()) == "" {
						a.AccountLoading.Set(false)
						return
					}
					a.FetchAccount()
				}).
				Children(func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(80, 22, 24, 22),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(12),
					).Children(func() {
						ui.Box().Style(
							s.Width(54),
							s.Height(54),
							s.Radius(18),
							s.Background(colorBrandSoft),
							s.TextColor(colorBrandFg),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
							ui.Icon(iconUser).Style(s.Width(24), s.Height(24))
						})
						ui.Text(func() string {
							if len(a.AccountRows.Get()) > 0 {
								return "当前筛选条件下无匹配媒体"
							}
							return "按账号浏览并批量下载媒体"
						}).Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
						ui.Text(func() string {
							if len(a.AccountRows.Get()) > 0 {
								return "点击下方筛选按钮放宽时长、分辨率或关键词条件"
							}
							return "在下方输入任意 X 用户名，或从 X App 分享主页链接过来，支持下拉刷新与一键预览"
						}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))

						ui.Show(func() bool { return len(a.AccountRows.Get()) > 0 }, func() {
							resetBtn := ui.ButtonBase().
								Label("重置筛选").
								Style(styleM3TonalBtn, s.MinHeight(38), s.Padding(0, 16)).
								OnClick(func() {
									a.Haptic("light")
									a.AccountTypeFlt.Set(FilterAll)
									a.AccountDurFlt.Set(DurFilterAll)
									a.AccountResFlt.Set(ResFilterAll)
									a.AccountSort.Set(SortNewest)
									a.AccountKeyword.Set("")
								}).
								Children(func() { ui.Text("重置所有筛选") })
							mobile.Ink(resetBtn)
						}, func() {
							// Thumb-reachable quick sample accounts + login status pill hovering cleanly above the bottom dock.
							ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Justify(s.Center), s.Gap(6), s.PaddingTop(6)).Children(func() {
								for _, sample := range []string{"@SpaceX", "@NASA", "@golang"} {
									h := sample
									chip := ui.ButtonBase().
										Label(h).
										Style(styleM3FilterChip, s.MinHeight(34), s.Padding(0, 12), s.Radius(17)).
										OnClick(func() {
											a.Haptic("selection")
											a.QuickFetchAccount(h)
										}).
										Children(func() { ui.Text(h).Style(s.FontSize(12)) })
									mobile.Ink(chip)
								}
							})

							ui.Box().Style(s.PaddingTop(2)).Children(func() {
								ui.Show(a.AuthLoggedIn, func() {
									ui.Row().Style(stylePill, s.Background(colorOkBg), s.TextColor(colorOkFg), s.Align(s.Center), s.Gap(4)).Children(func() {
										ui.Icon(iconShieldCheck).Style(s.Width(11), s.Height(11))
										ui.Text("已强制登录态抓取")
									})
								}, func() {
									loginHint := ui.ButtonBase().
										Label("一键登录 X 解锁完整抓取").
										Style(styleM3FilterChip, styleM3FilterChipActive, s.MinHeight(34), s.Padding(0, 12), s.Radius(17)).
										OnClick(func() {
											a.Haptic("light")
											a.HandleAuthButtonClick()
										}).
										Children(func() {
											ui.Icon(iconLogin).Style(s.Width(12), s.Height(12))
											ui.Text("登录解锁完整历史").Style(s.FontSize(12))
										})
									mobile.Ink(loginHint)
								})
							})
						})
					})
				})
		})

		// Bottom thumb-friendly dock: hosts fetch errors, batch selection OR pagination + floating search capsule.
		// Sits right above the bottom nav bar for effortless one-hand reach and floats above the soft keyboard when typing.
		ui.Column().Label("mobile-account-dock").Style(
			s.Width(s.Fill),
			s.Padding(8, 12, 10, 12),
			s.Background(colorTitleBar),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colorBorder),
			s.Gap(6),
			s.Shrink(0),
		).Children(func() {
			// Account fetch error banner with direct X browser inspect button when logged in.
			ui.Show(func() bool { return a.AccountError.Get() != "" }, func() {
				ui.Column().Style(styleErrorCard, s.Align(s.Start), s.Gap(6)).Children(func() {
					ui.Text(a.AccountError).Style(s.FontSize(12), s.TextColor(colorErrFg), s.MaxLines(3))
					ui.Show(a.AuthLoggedIn, func() {
						openXBtn := ui.ButtonBase().
							Label("打开此 X 页面查看").
							Style(styleM3OutlinedBtn, s.MinHeight(34), s.Padding(0, 12)).
							OnClick(func() {
								a.Haptic("light")
								a.OpenCurrentAccountInXBrowser()
							}).
							Children(func() {
								ui.Icon(iconGlobe).Style(s.Width(13), s.Height(13))
								ui.Text("在内置 X 打开此页").Style(s.FontSize(12))
							})
						mobile.Ink(openXBtn)
					})
				})
			})

			ui.Show(func() bool { return selectedCount.Get() > 0 }, func() {
				// Batch selection action bar in thumb zone.
				ui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
					s.Enter(s.Opacity(0), s.Y(14)),
					s.Exit(s.Opacity(0), s.Y(14)),
					ui.Animate(trM3Bar),
				).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("已选择 %d 项", selectedCount.Get())
						}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))

						clrSel := ui.ButtonBase().
							Label("取消全选").
							Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 12)).
							OnClick(func() {
								a.Haptic("light")
								a.ClearAccountSelection()
							}).
							Children(func() { ui.Text("清空选区").Style(s.FontSize(12)) })
						mobile.Ink(clrSel)
					})

					dlSelBtn := ui.ButtonBase().
						Label("批量下载已选").
						Style(styleM3FilledBtn, s.MinHeight(42), s.Padding(0, 16)).
						OnClick(func() {
							a.Haptic("medium")
							a.EnqueueSelectedAccountMedia()
						}).
						Children(func() {
							ui.Icon(iconDownload).Style(s.Width(15), s.Height(15))
							ui.Text(func() string {
								return fmt.Sprintf("批量下载 (%d)", selectedCount.Get())
							})
						})
					mobile.Ink(dlSelBtn)
				})
			}, func() {
				// Optional slim pagination strip right above the bottom search capsule.
				ui.Show(func() bool { return a.AccountCursor.Get() != "" }, func() {
					ui.Row().Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Gap(8),
						s.Enter(s.Opacity(0), s.Y(10)),
						s.Exit(s.Opacity(0), s.Y(10)),
						ui.Animate(trM3Bar),
					).Children(func() {
						moreBtn := ui.ButtonBase().
							Label("加载下一页").
							Style(styleM3OutlinedBtn, s.MinHeight(34), s.Grow(1)).
							Disabled(a.AccountMoreBusy).
							OnClick(func() {
								a.Haptic("light")
								a.LoadMoreAccountMedia()
							}).
							Children(func() {
								ui.Text(func() string {
									if a.AccountMoreBusy.Get() {
										return "加载中…"
									}
									return "加载下一页"
								}).Style(s.FontSize(12))
							})
						mobile.Ink(moreBtn)

						more3Btn := ui.ButtonBase().
							Label("连续多抓 3 页").
							Style(styleM3TonalBtn, s.MinHeight(34), s.Grow(1)).
							Disabled(a.AccountMoreBusy).
							OnClick(func() {
								a.Haptic("light")
								a.LoadMoreAccountPages(3)
							}).
							Children(func() {
								ui.Text(func() string {
									if a.AccountMoreBusy.Get() {
										return "抓取中…"
									}
									return "多抓 3 页"
								}).Style(s.FontSize(12))
							})
						mobile.Ink(more3Btn)
					})
				})

				// Sleek thumb-zone M3 Search Capsule: Filter button + @handle input + Fetch pill.
				ui.Row().Style(
					s.Width(s.Fill),
					s.MinHeight(48),
					s.Padding(4, 6, 4, 6),
					s.Radius(24),
					s.Background(colorCard),
					s.BorderWidth(1),
					s.BorderColor(colorBorderStrong),
					s.Shadow(shadowSoft),
					s.Align(s.Center),
					s.Gap(6),
				).Children(func() {
					fltBtn := ui.ButtonBase().
						Label("筛选与排序").
						Style(
							s.Width(36),
							s.Height(36),
							s.Radius(18),
							s.Position(s.Relative),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Shrink(0),
							s.HitSlop(4),
							s.Pressed(s.Scale(0.90)),
							ui.Animate(trM3Press),
							s.Dynamic(func() s.Attr {
								if activeAdvancedFilters.Get() > 0 {
									return s.Of(s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
								}
								return s.Of(s.Background(colorSubtle), s.TextColor(s.Palette.Text))
							}),
						).
						OnClick(func() {
							a.Haptic("light")
							a.AccountFilterOpen.Set(true)
						}).
						Children(func() {
							ui.Icon(iconFilter).Style(s.Width(16), s.Height(16))
							ui.Show(func() bool { return activeAdvancedFilters.Get() > 0 }, func() {
								ui.Text(func() string {
									return fmt.Sprintf("%d", activeAdvancedFilters.Get())
								}).Style(
									s.Position(s.Absolute),
									s.Top(-3),
									s.Right(-3),
									s.Padding(0, 4),
									s.Radius(999),
									s.FontSize(9),
									s.FontWeight(s.Bold),
									s.Background(colorBrandBg),
									s.TextColor(colorOnBrand),
								)
							})
						})
					mobile.Ink(fltBtn)

					ui.TextInputBase(a.AccountInput).
						Keyboard(ui.KeyboardURL).
						ReturnKey(ui.ReturnSearch).
						Placeholder("输入 @账号 或主页链接…").
						OnSubmit(func() {
							if !a.AccountLoading.Peek() {
								a.Haptic("light")
								a.FetchAccount()
							}
						}).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.MinHeight(36),
							s.Padding(8, 4),
							s.Overflow(s.Clip),
							s.FontSize(14),
							s.TextColor(s.Palette.Text),
						)

					ui.Show(func() bool { return a.AccountInput.Get() != "" }, func() {
						clrInput := ui.ButtonBase().
							Label("清空账号输入").
							Style(
								s.Width(28),
								s.Height(28),
								s.Radius(14),
								s.Background(colorSubtle),
								s.TextColor(s.Palette.TextMuted),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Shrink(0),
								s.HitSlop(5),
								s.Pressed(s.Scale(0.88)),
								ui.Animate(trM3Press),
							).
							OnClick(func() {
								a.Haptic("light")
								a.AccountInput.Set("")
							}).
							Children(func() {
								ui.Icon(iconClose).Style(s.Width(12), s.Height(12))
							})
						mobile.Ink(clrInput)
					})

					fetchBtn := ui.ButtonBase().
						Label("抓取媒体").
						Style(styleM3FilledBtn, s.MinHeight(38), s.Padding(0, 14), s.Radius(19), s.Shrink(0)).
						Disabled(func() bool {
							return a.AccountLoading.Get() || strings.TrimSpace(a.AccountInput.Get()) == ""
						}).
						OnClick(func() {
							a.Haptic("light")
							a.FetchAccount()
						}).
						Children(func() {
							ui.Show(a.AccountLoading, func() {
								ui.Spinner().Label("正在抓取账号媒体")
							}, func() {
								ui.Icon(iconSearch).Style(s.Width(14), s.Height(14))
							})
							ui.Text(func() string {
								if a.AccountLoading.Get() {
									return "抓取中"
								}
								return "抓取"
							}).Style(s.FontSize(13), s.FontWeight(s.Semibold))
						})
					mobile.Ink(fetchBtn)
				})
			})
		})
	})
}

func (a *App) mobileAccountProfileBanner() {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(8, 10),
		s.Radius(12),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Gap(10),
		s.Enter(s.Opacity(0), s.Y(8), s.Scale(0.98)),
		ui.Animate(trM3Card),
	).Children(func() {
		ui.Box().Style(
			s.Width(34),
			s.Height(34),
			s.Shrink(0),
			s.Radius(17),
			s.Background(colorBrandSoft),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Show(func() bool { return a.AccountAvatar.Get() != nil }, func() {
				ui.Image(a.AccountAvatar).Fit(ui.Cover).Style(s.Width(34), s.Height(34))
			}, func() {
				ui.Icon(iconUser).Style(s.Width(16), s.Height(16), s.TextColor(colorBrandFg))
			})
		})

		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string {
					if p := a.AccountProfile.Get(); p != nil {
						if p.Name != "" {
							return p.Name
						}
						return p.ScreenName
					}
					return ""
				}).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.MaxLines(1))
				ui.Text(func() string {
					if p := a.AccountProfile.Get(); p != nil && p.ScreenName != "" {
						return "@" + p.ScreenName
					}
					return ""
				}).Style(styleMetaText, s.MaxLines(1))
			})
			ui.Text(func() string {
				p := a.AccountProfile.Get()
				if p == nil {
					return ""
				}
				var parts []string
				if p.Followers > 0 {
					parts = append(parts, "粉丝 "+twitter.FormatCount(p.Followers))
				}
				if p.MediaCount > 0 {
					parts = append(parts, "总媒体 "+twitter.FormatCount(p.MediaCount))
				}
				return strings.Join(parts, " · ")
			}).Style(styleMetaText, s.MaxLines(1))
		})
	})
}

func (a *App) mobileAccountMediaCard(row *MediaRow) {
	c := ui.Current()
	m := row.Item
	pillBg, pillFg := mediaTypeColors(m.Type)

	justQueued := ui.NewSignal(false)
	stopQueueFlash := func() {}
	ui.OnCleanup(func() { stopQueueFlash() })

	ui.Column().Style(
		styleM3AccountMediaCard,
		s.When(row.Selected, s.Of(s.BorderColor(colorBrandBg), s.BorderWidth(1.5), s.Scale(0.985))),
	).Children(func() {
		// Upper thumbnail + overlays.
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			thumb := ui.Box().OnClick(func() {
				a.Haptic("light")
				a.OpenPreview(row)
			}).Style(
				s.Width(s.Fill),
				s.Height(138),
				s.Radius(12),
				s.Background(colorSubtle),
				s.Overflow(s.Clip),
				s.Position(s.Relative),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Pressed(s.Scale(0.96)),
				ui.Animate(trM3Press),
			).Children(func() {
				if !a.customThumbLoader && m.ThumbnailURL != "" {
					netimage.Image(thumbnailURLForCard(m.ThumbnailURL), netimage.Options{
						MaxSide:     360,
						Fit:         ui.Cover,
						Placeholder: colorSubtle,
					}).Style(s.Width(s.Fill), s.Height(138), s.Position(s.Relative))
				} else {
					if m.ThumbnailURL != "" {
						a.fetchThumbnailAsync(ui.Current(), row)
					}
					ui.Show(func() bool { return row.Thumb.Get() != nil }, func() {
						ui.Image(row.Thumb).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(138))
					}, func() {
						ui.Text("加载封面…").Style(styleMetaText)
					})
				}

				// Top-left media type pill.
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Top(6),
					s.Left(6),
					s.Padding(2, 7),
					s.Radius(999),
					s.Background(pillBg),
				).Children(func() {
					ui.Text(m.Type.DisplayLabel()).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(pillFg))
				})

				// Top-right selection toggle with expanded HitSlop(6) touch target.
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Top(4),
					s.Right(4),
					s.Padding(2),
					s.Radius(999),
					s.Background(s.RGBA(0, 0, 0, 0.45)),
				).Children(func() {
					ui.Checkbox(row.Selected, "").Label("选择媒体").Style(s.HitSlop(6)).OnChange(func() {
						a.Haptic("selection")
						a.AccountSelRev.Update(func(v int) int { return v + 1 })
					})
				})

				// Center play/view icon badge.
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					ui.Box().Style(
						s.Width(36),
						s.Height(36),
						s.Radius(18),
						s.Background(colorScrim),
						s.TextColor(colorWhite),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
						if m.Type == twitter.MediaPhoto {
							ui.Icon(iconEye).Style(s.Width(16), s.Height(16))
						} else {
							ui.Icon(iconPlay).Style(s.Width(15), s.Height(15))
						}
					})
				})

				// Bottom-right duration badge.
				if dur := m.DurationText(); dur != "" {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Bottom(6),
						s.Right(6),
						s.Padding(2, 6),
						s.Radius(6),
						s.Background(colorScrim),
					).Children(func() {
						ui.Text(dur).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(colorWhite))
					})
				}
			})
			mobile.Ink(thumb)

			// Compact metadata + 2-line caption.
			var metaParts []string
			if res := m.ResolutionText(); res != "" {
				metaParts = append(metaParts, res)
			}
			if row.Likes > 0 {
				metaParts = append(metaParts, "♥ "+twitter.FormatCount(row.Likes))
			}
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MaxLines(1))
			}
			if row.TweetText != "" {
				ui.Text(row.TweetText).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.MaxLines(2))
			}
		})

		// Bottom touch-friendly actions with animated confirmation state.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			prevBtn := ui.ButtonBase().
				Label("预览").
				Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 10), s.Radius(18)).
				OnClick(func() {
					a.Haptic("light")
					a.OpenPreview(row)
				}).
				Children(func() {
					ui.Icon(iconPlay).Style(s.Width(11), s.Height(11))
					ui.Text("预览").Style(s.FontSize(12))
				})
			mobile.Ink(prevBtn)

			dlBtn := ui.ButtonBase().
				Label("下载").
				Style(
					styleM3FilledBtn,
					s.MinHeight(36),
					s.Padding(0, 10),
					s.Radius(18),
					s.Grow(1),
					s.When(justQueued, s.Of(s.Background(colorOkFg), s.TextColor(colorOnOk))),
				).
				OnClick(func() {
					a.Haptic("medium")
					a.EnqueueMedia(row)
					justQueued.Set(true)
					stopQueueFlash()
					stopQueueFlash = c.After(1100*time.Millisecond, func() {
						justQueued.Set(false)
					})
				}).
				Children(func() {
					ui.Show(justQueued, func() {
						ui.Box().Style(s.Enter(s.Scale(0.4), s.Opacity(0)), ui.Animate(trM3Pop)).Children(func() {
							ui.Icon(iconCheck).Style(s.Width(13), s.Height(13))
						})
					}, func() {
						ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
					})
					ui.Text(func() string {
						if justQueued.Get() {
							return "已入队"
						}
						return "下载"
					}).Style(s.FontSize(12))
				})
			mobile.Ink(dlBtn)
		})
	})
}

// mobileQueueTab renders the Material Design 3 Download Queue tab with MediaStore gallery badges
// and native Open / Share touch buttons.
func (a *App) mobileQueueTab() {
	activeCount := ui.NewMemo(func() int {
		_ = a.QueueRevision.Get()
		n := 0
		for _, r := range a.QueueRows.Get() {
			if r.Status.Get().IsActive() {
				n++
			}
		}
		return n
	})
	doneCount := ui.NewMemo(func() int {
		_ = a.QueueRevision.Get()
		n := 0
		for _, r := range a.QueueRows.Get() {
			if r.Status.Get() == downloader.StatusDone {
				n++
			}
		}
		return n
	})
	hasFinished := ui.NewMemo(func() bool {
		_ = a.QueueRevision.Get()
		for _, r := range a.QueueRows.Get() {
			if !r.Status.Get().IsActive() {
				return true
			}
		}
		return false
	})
	hasQueue := ui.NewMemo(func() bool {
		return len(a.QueueRows.Get()) > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
		// Queue action summary header.
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 14, 8, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Wrap(true),
			s.Gap(8),
			s.Shrink(0),
		).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("进行中 %d · 已完成 %d", activeCount.Get(), doneCount.Get())
			}).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				cancelAll := ui.ButtonBase().
					Label("全部取消").
					Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 12)).
					Disabled(func() bool { return activeCount.Get() == 0 }).
					OnClick(func() {
						a.Haptic("warning")
						a.CancelAllJobs()
					}).
					Children(func() { ui.Text("全部取消").Style(s.FontSize(12)) })
				mobile.Ink(cancelAll)

				clrDone := ui.ButtonBase().
					Label("清除已完成").
					Style(styleM3OutlinedBtn, s.MinHeight(36), s.Padding(0, 12)).
					Disabled(func() bool { return !hasFinished.Get() }).
					OnClick(func() {
						a.Haptic("light")
						a.ClearFinishedJobs()
					}).
					Children(func() { ui.Text("清除已完成").Style(s.FontSize(12)) })
				mobile.Ink(clrDone)
			})
		})

		ui.Show(hasQueue, func() {
			ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 14, 24, 14), s.Gap(10)).Children(func() {
					ui.For(a.QueueRows, func(r *QueueRow) string { return r.ID }, func(r *QueueRow) {
						a.mobileQueueItemCard(r)
					})
				})
			})
		}, func() {
			ui.Column().Style(styleEmptyBox, s.Padding(32, 20)).Children(func() {
				ui.Box().Style(
					s.Width(52),
					s.Height(52),
					s.Radius(16),
					s.Background(colorSubtle),
					s.TextColor(s.Palette.TextMuted),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					ui.Icon(iconDownload).Style(s.Width(24), s.Height(24))
				})
				ui.Text("下载队列为空").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				ui.Text("解析推文链接或抓取账号媒体后点击下载，完成后将自动同步至系统相册（Movies/XFlow 与 Pictures/XFlow）。").
					Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
			})
		})
	})
}

func (a *App) mobileQueueItemCard(row *QueueRow) {
	isActive := ui.NewMemo(func() bool { return row.Status.Get().IsActive() })
	isDone := ui.NewMemo(func() bool { return row.Status.Get() == downloader.StatusDone })
	canRetry := ui.NewMemo(func() bool {
		st := row.Status.Get()
		return st == downloader.StatusFailed || st == downloader.StatusCanceled
	})

	swipeNeutralBg := s.LightDark(s.Hex("#3E3B36"), s.Hex("#474540"))

	// Rebuild SwipeRow action tiles only when coarse job status transitions (never on progress ticks).
	ui.Dynamic(func() {
		st := row.Status.Get()
		var trailing []mobile.SwipeAction
		switch {
		case st.IsActive():
			trailing = []mobile.SwipeAction{
				{
					Label:       "取消",
					Icon:        iconClose,
					Destructive: true,
					OnTap: func() {
						a.Haptic("warning")
						a.CancelJob(row.ID)
					},
				},
			}
		case st == downloader.StatusDone:
			if a.platform.ShareFile != nil || a.platform.ShowInFolder != nil {
				trailing = append(trailing, mobile.SwipeAction{
					Label: "分享",
					Icon:  iconShare,
					Color: swipeNeutralBg,
					OnTap: func() {
						a.Haptic("light")
						a.ShareDownloadedFile(row)
					},
				})
			}
			trailing = append(trailing, mobile.SwipeAction{
				Label:       "移除",
				Icon:        iconTrash,
				Destructive: true,
				OnTap: func() {
					a.Haptic("light")
					a.RemoveJob(row.ID)
				},
			})
		default:
			trailing = []mobile.SwipeAction{
				{
					Label: "重试",
					Icon:  iconRefresh,
					Color: swipeNeutralBg,
					OnTap: func() {
						a.Haptic("light")
						a.RetryJob(row.ID)
					},
				},
				{
					Label:       "移除",
					Icon:        iconTrash,
					Destructive: true,
					OnTap: func() {
						a.Haptic("light")
						a.RemoveJob(row.ID)
					},
				},
			}
		}

		mobile.SwipeRow(nil, mobile.SwipeOptions{
			Rounded:  true,
			Trailing: trailing,
		}, func() {
			ui.Column().Style(styleM3QueueCard).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					ui.Text(row.Filename).
						Style(
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.TextColor(s.Palette.Text),
							s.Width(0),
							s.Grow(1),
							s.Shrink(1),
							s.Overflow(s.Clip),
							s.MaxLines(1),
						).
						TruncateMiddle()

					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0)).Children(func() {
						ui.Show(row.GallerySaved, func() {
							ui.Row().Style(
								stylePill,
								s.Background(colorOkBg),
								s.TextColor(colorOkFg),
								s.Align(s.Center),
								s.Gap(3),
								s.Enter(s.Scale(0.5), s.Opacity(0)),
								ui.Animate(trM3Pop),
							).Children(func() {
								ui.Icon(iconGallery).Style(s.Width(11), s.Height(11))
								ui.Text("已存入相册")
							})
						})
						ui.Text(func() string {
							return row.Status.Get().DisplayLabel()
						}).Style(stylePill, ui.Animate(trM3Press), s.Dynamic(func() s.Attr {
							bg, fg := statusColors(row.Status.Get())
							return s.Of(s.Background(bg), s.TextColor(fg))
						}))
					})
				})

				ui.ProgressBar(row.Progress).Style(
					s.Width(s.Fill),
					s.Height(6),
					s.Dynamic(func() s.Attr {
						switch row.Status.Get() {
						case downloader.StatusDone:
							return s.TextColor(s.Palette.Success)
						case downloader.StatusFailed:
							return s.TextColor(s.Palette.Danger)
						case downloader.StatusMuxing, downloader.StatusConverting:
							return s.TextColor(colorGIFFg)
						default:
							return s.TextColor(colorBrandBg)
						}
					}),
				)

				ui.Text(row.DetailText).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr {
						if row.Status.Get() == downloader.StatusFailed {
							return s.Of(s.TextColor(colorErrFg), s.MaxLines(4))
						}
						return s.Of(s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
					}),
				)

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
					ui.Show(isActive, func() {
						cancelBtn := ui.ButtonBase().
							Label("取消").
							Style(styleM3OutlinedBtn, s.MinHeight(40), s.Padding(0, 16)).
							OnClick(func() {
								a.Haptic("warning")
								a.CancelJob(row.ID)
							}).
							Children(func() { ui.Text("取消") })
						mobile.Ink(cancelBtn)
					})

					ui.Show(isDone, func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							if a.platform.ShareFile != nil || a.platform.ShowInFolder != nil {
								shareBtn := ui.ButtonBase().
									Label("分享").
									Style(styleM3OutlinedBtn, s.MinHeight(40), s.Padding(0, 14)).
									OnClick(func() { a.ShareDownloadedFile(row) }).
									Children(func() {
										ui.Icon(iconShare).Style(s.Width(14), s.Height(14))
										ui.Text("分享")
									})
								mobile.Ink(shareBtn)
							}
							if a.platform.OpenMedia != nil || a.platform.OpenPath != nil {
								openBtn := ui.ButtonBase().
									Label("打开").
									Style(styleM3TonalBtn, s.MinHeight(40), s.Padding(0, 16)).
									OnClick(func() { a.OpenDownloadedFile(row) }).
									Children(func() {
										ui.Icon(iconPlay).Style(s.Width(12), s.Height(12))
										ui.Text("打开")
									})
								mobile.Ink(openBtn)
							}
						})
					})

					ui.Show(canRetry, func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							retryBtn := ui.ButtonBase().
								Label("重试").
								Style(styleM3TonalBtn, s.MinHeight(40), s.Padding(0, 16)).
								OnClick(func() {
									a.Haptic("light")
									a.RetryJob(row.ID)
								}).
								Children(func() { ui.Text("重试") })
							mobile.Ink(retryBtn)

							rmBtn := ui.ButtonBase().
								Label("移除").
								Style(styleM3OutlinedBtn, s.MinHeight(40), s.Padding(0, 14)).
								OnClick(func() {
									a.Haptic("light")
									a.RemoveJob(row.ID)
								}).
								Children(func() { ui.Text("移除") })
							mobile.Ink(rmBtn)
						})
					})
				})
			})
		})
	})
}

// adaptiveSheetDetents computes responsive M3 Bottom Sheet detents based on window height
// (and tracks c.Size() reactively so mobile.Sheet's internal height style never triggers static effects).
func adaptiveSheetDetents(c *ui.Context, portrait []float32) func() []float32 {
	return func() []float32 {
		if c.Size().Get().Height < 640 {
			return []float32{0.94}
		}
		return portrait
	}
}

// mobileSettingsSheet renders the Material Design 3 Settings Bottom Sheet.
func (a *App) mobileSettingsSheet() {
	c := ui.Current()
	mobile.Sheet(a.SettingsOpen, mobile.SheetOptions{
		DetentsFunc: adaptiveSheetDetents(c, []float32{0.84, 0.96}),
		Background:  colorCard,
		Label:       "应用设置",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			// Sheet Header.
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(6, 16, 12, 16),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colorBorder),
				s.Shrink(0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Icon(iconSettings).Style(s.Width(18), s.Height(18), s.TextColor(colorBrandFg))
					ui.Text("应用设置").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				})
				doneBtn := ui.ButtonBase().
					Label("完成").
					Style(styleM3TonalBtn, s.MinHeight(38), s.Padding(0, 16)).
					OnClick(func() {
						a.Haptic("light")
						a.SettingsOpen.Set(false)
					}).
					Children(func() { ui.Text("完成") })
				mobile.Ink(doneBtn)
			})

			ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(14, 0, 24, 0), s.Gap(16)).Children(func() {
					// Section 1: Theme appearance (System / Light / Dark).
					mobile.Section("外观与主题", func() {
						ui.Row().Style(s.Width(s.Fill), s.Padding(4, 16), s.Gap(8)).Children(func() {
							for _, opt := range []struct {
								mode  int
								label string
							}{
								{0, "跟随系统"},
								{1, "浅色模式"},
								{2, "深色模式"},
							} {
								m := opt.mode
								lbl := opt.label
								active := func() bool { return a.DarkMode.Get() == m }
								btn := ui.ButtonBase().
									Label(lbl).
									Style(
										styleM3FilterChip,
										s.Grow(1),
										s.MinHeight(42),
										s.Radius(12),
										s.When(active, styleM3FilterChipActive),
									).
									OnClick(func() { a.SetThemeMode(m) }).
									Children(func() { ui.Text(lbl) })
								mobile.Ink(btn)
							}
						})
					})

					// Section 2: Storage / Android Scoped Storage MediaStore.
					mobile.Section("存储与系统相册", func() {
						if a.IsMobile() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(4, 16), s.Gap(6)).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
									ui.Icon(iconGallery).Style(s.Width(16), s.Height(16), s.TextColor(colorOkFg))
									ui.Text("Android MediaStore 分区存储已启用").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
								})
								ui.Text("视频自动保存到 Movies/XFlow，图片与 GIF 自动保存到 Pictures/XFlow，下载完成后立即显示在系统相册 / Google 相册，无需敏感存储权限。").
									Style(styleMetaText)
							})
						} else if a.supportsFolder {
							ui.Dynamic(func() {
								mobile.ListRow(mobile.RowOptions{
									Title:    "保存目录",
									Subtitle: shortenPath(a.OutputDir.Get(), 36),
									Trailing: func() {
										ui.Button("更改目录").OnClick(a.ChooseOutputDir)
									},
								})
							})
						}
					})

					// Section 3: Network Proxy.
					mobile.Section("网络代理", func() {
						proxyDesc := "默认自动读取系统代理（Clash / v2rayN / PAC）；也可手动指定 HTTP 或 SOCKS5 代理。"
						if a.IsMobile() {
							proxyDesc = "默认跟随 Android 系统 / VPN 代理；如需分流也可指定自定义 HTTP 或 SOCKS5 代理。"
						}
						ui.Column().Style(s.Width(s.Fill), s.Padding(4, 16), s.Gap(10)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text("代理状态").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
								ui.Text(func() string {
									return "当前：" + a.ProxyStatusText.Get()
								}).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
							})
							ui.Text(proxyDesc).Style(styleMetaText)

							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
								ui.Select(a.ProxyModeLabel, []string{
									netutil.ProxySystem.DisplayLabel(),
									netutil.ProxyCustom.DisplayLabel(),
									netutil.ProxyDirect.DisplayLabel(),
								}).Label("代理模式").Style(s.Grow(1))

								applyBtn := ui.ButtonBase().
									Label("应用代理").
									Style(styleM3FilledBtn, s.MinHeight(42), s.Padding(0, 16)).
									OnClick(func() {
										a.Haptic("light")
										a.ApplyProxySettings()
									}).
									Children(func() { ui.Text("应用代理") })
								mobile.Ink(applyBtn)
							})

							ui.Show(func() bool {
								return netutil.ModeFromLabel(a.ProxyModeLabel.Get()) == netutil.ProxyCustom
							}, func() {
								ui.TextInput(a.ProxyCustomURL).
									Keyboard(ui.KeyboardURL).
									Placeholder("例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:10808").
									OnSubmit(a.ApplyProxySettings).
									Style(s.Width(s.Fill))
							})

							ui.Show(func() bool { return a.ProxyErrorText.Get() != "" }, func() {
								ui.Text(a.ProxyErrorText).Style(s.FontSize(12), s.TextColor(colorErrFg))
							})
						})
					})

					// Section 4: Zero-FFmpeg Native GIF Transcoder Engine.
					mobile.Section("GIF 转码引擎（免 ffmpeg）", func() {
						gifDesc := "默认使用系统原生解码 + 纯 Go 256 色自适应调色板编码，完全无需安装 ffmpeg。"
						if a.IsMobile() {
							gifDesc = "使用 Android 原生 MediaMetadataRetriever 硬件解码 + 纯 Go 256 色自适应调色板编码，零外部依赖。"
						}
						ui.Column().Style(s.Width(s.Fill), s.Padding(4, 16), s.Gap(8)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text("当前状态").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
								ui.Box().Style(
									stylePill,
									s.Dynamic(func() s.Attr {
										if a.GIFReady.Get() {
											return s.Of(s.Background(colorOkBg), s.TextColor(colorOkFg))
										}
										return s.Of(s.Background(colorWarnBg), s.TextColor(colorWarnFg))
									}),
								).Children(func() {
									ui.Text(a.GIFEngineStatus)
								})
							})
							ui.Text(gifDesc).Style(styleMetaText)

							if !a.IsMobile() {
								ui.Select(a.GIFEngineLabel, []string{
									GIFEngineAutoLabel,
									GIFEngineNativeLabel,
									GIFEngineFFmpegLabel,
								}).Label("GIF 转码引擎").Style(s.Width(s.Fill))
							}
						})
					})

					// Section 5: X Login, Clipboard & Concurrency.
					mobile.Section("账号与下载行为", func() {
						mobile.ListRow(mobile.RowOptions{
							Title:    "X 登录模式",
							Subtitle: "解锁敏感/年龄限制账号与完整历史翻页",
							Trailing: func() {
								ui.Text(func() string {
									if a.AuthLoggedIn.Get() {
										if sn := a.AuthScreenName.Get(); sn != "" {
											return "@" + sn
										}
										return "已登录"
									}
									return "未登录"
								}).Style(stylePill, s.Dynamic(func() s.Attr {
									if a.AuthLoggedIn.Get() {
										return s.Of(s.Background(colorOkBg), s.TextColor(colorOkFg))
									}
									return s.Of(s.Background(colorMutedBg), s.TextColor(colorMutedFg))
								}))
							},
						}).OnClick(func() {
							a.Haptic("light")
							a.SettingsOpen.Set(false)
							a.HandleAuthButtonClick()
						})

						mobile.ListRow(mobile.RowOptions{
							Title:    "自动嗅探剪贴板链接",
							Subtitle: "复制推文链接回到应用时自动填入",
							Trailing: func() {
								mobile.Switch(a.ClipboardWatch, "自动嗅探剪贴板")
							},
						})

						mobile.ListRow(mobile.RowOptions{
							Title:    "并发下载线程",
							Subtitle: "下载期间自动保活不断线",
							Trailing: func() {
								ui.Select(a.Concurrency, []string{Conc1, Conc2, Conc3, Conc5}).Label("并发下载线程")
							},
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(4, 16)).Children(func() {
						ui.Text("XFlow v2.3.2 · Material Design 3").Style(styleMetaText)
					})
				})
			})
		})
	})
}

// mobileAuthSheet renders the Material Design 3 X Login Bottom Sheet.
func (a *App) mobileAuthSheet() {
	c := ui.Current()
	mobile.Sheet(a.AuthDialogOpen, mobile.SheetOptions{
		DetentsFunc: adaptiveSheetDetents(c, []float32{0.66, 0.92}),
		Background:  colorCard,
		Label:       "X 账号登录模式",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(6, 16, 12, 16),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colorBorder),
				s.Shrink(0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Show(a.AuthLoggedIn, func() {
						ui.Icon(iconShieldCheck).Style(s.Width(18), s.Height(18), s.TextColor(colorOkFg))
					}, func() {
						ui.Icon(iconLogin).Style(s.Width(18), s.Height(18), s.TextColor(colorBrandFg))
					})
					ui.Text("X 账号登录模式").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				})
				doneBtn := ui.ButtonBase().
					Label("关闭账号窗口").
					Style(styleM3TonalBtn, s.MinHeight(38), s.Padding(0, 16)).
					OnClick(func() {
						a.Haptic("light")
						a.AuthDialogOpen.Set(false)
					}).
					Children(func() { ui.Text("完成") })
				mobile.Ink(doneBtn)
			})

			ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
					ui.Show(a.AuthLoggedIn, func() {
						ui.Column().Style(styleM3TonalCard).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
								ui.Text(func() string {
									if sn := a.AuthScreenName.Get(); sn != "" {
										return "当前已登录 @" + sn
									}
									return "当前已登录 X 账号"
								}).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
								ui.Text("已持久化").Style(stylePill, s.Background(colorOkBg), s.TextColor(colorOkFg))
							})
							ui.Text("已强制使用此登录态抓取敏感账号、受限推文与完整历史翻页；关闭应用后自动保持登录。").
								Style(styleMetaText)

							openBtn := ui.ButtonBase().
								Label("打开 X 检查会话").
								Style(styleM3FilledBtn, s.Width(s.Fill)).
								Disabled(a.AuthBusy).
								OnClick(func() {
									a.Haptic("light")
									a.OpenAuthBrowserWindow()
								}).
								Children(func() {
									ui.Icon(iconGlobe).Style(s.Width(16), s.Height(16))
									ui.Text("打开 X 检查会话")
								})
							mobile.Ink(openBtn)

							ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
								refBtn := ui.ButtonBase().
									Label("刷新状态").
									Style(styleM3OutlinedBtn, s.Grow(1)).
									Disabled(a.AuthBusy).
									OnClick(func() {
										a.Haptic("light")
										a.RefreshAuthSession()
									}).
									Children(func() { ui.Text("刷新状态") })
								mobile.Ink(refBtn)

								outBtn := ui.ButtonBase().
									Label("退出登录").
									Style(styleM3OutlinedBtn, s.Grow(1), s.BorderColor(colorErrFg), s.TextColor(colorErrFg)).
									Disabled(a.AuthBusy).
									OnClick(func() {
										a.Haptic("warning")
										a.LogoutX()
									}).
									Children(func() { ui.Text("退出登录") })
								mobile.Ink(outBtn)
							})
						})
					}, func() {
						ui.Column().Style(styleM3TonalCard).Children(func() {
							ui.Text("一键傻瓜式登录（推荐）").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
							ui.Text("点击下方按钮将弹出内置 X 官方登录页，登录完成后自动同步会话并返回，无需手动复制 Cookie。").
								Style(styleMetaText)

							loginBtn := ui.ButtonBase().
								Label("一键打开 X 登录窗口").
								Style(styleM3FilledBtn, s.Width(s.Fill)).
								Disabled(a.AuthBusy).
								OnClick(func() {
									a.Haptic("light")
									a.StartOneClickLogin()
								}).
								Children(func() {
									ui.Show(a.AuthBusy, func() {
										ui.Spinner().Label("正在同步登录状态")
									}, func() {
										ui.Icon(iconLogin).Style(s.Width(17), s.Height(17))
									})
									ui.Text("一键打开 X 登录窗口")
								})
							mobile.Ink(loginBtn)
						})
					})

					ui.Show(func() bool { return a.AuthErrorText.Get() != "" }, func() {
						ui.Text(a.AuthErrorText).Style(s.FontSize(12), s.TextColor(colorErrFg))
					})

					// Collapsible manual cookie fallback.
					toggleManual := ui.ButtonBase().
						Label("手动粘贴 Cookie").
						Style(styleM3OutlinedBtn, s.Width(s.Fill)).
						OnClick(func() {
							a.Haptic("light")
							a.AuthManualOpen.Set(!a.AuthManualOpen.Peek())
						}).
						Children(func() {
							ui.Text(func() string {
								if a.AuthManualOpen.Get() {
									return "收起手动导入 Cookie"
								}
								return "高级备用：手动粘贴 Cookie"
							})
						})
					mobile.Ink(toggleManual)

					ui.Show(a.AuthManualOpen, func() {
						ui.Column().Style(styleM3TonalCard).Children(func() {
							ui.Text("支持粘贴 auth_token=...; ct0=...、JSON 数组或 cookies.txt。").Style(styleMetaText)
							ui.TextArea(a.AuthCookieInput).
								Lines(2, 3).
								Placeholder("auth_token=...; ct0=...").
								Style(s.Width(s.Fill))
							impBtn := ui.ButtonBase().
								Label("导入并启用").
								Style(styleM3FilledBtn, s.Width(s.Fill)).
								Disabled(func() bool { return a.AuthBusy.Get() || strings.TrimSpace(a.AuthCookieInput.Get()) == "" }).
								OnClick(func() {
									a.Haptic("medium")
									a.ImportAuthCookieString()
								}).
								Children(func() { ui.Text("导入并启用") })
							mobile.Ink(impBtn)
						})
					})
				})
			})
		})
	})
}

// mobileLinkOptionsSheet renders the Material Design 3 Download Preferences Bottom Sheet
// opened from the thumb-friendly bottom composer dock on the Link Parser tab.
func (a *App) mobileLinkOptionsSheet() {
	c := ui.Current()
	mobile.Sheet(a.LinkOptionsOpen, mobile.SheetOptions{
		DetentsFunc: adaptiveSheetDetents(c, []float32{0.56, 0.80}),
		Background:  colorCard,
		Label:       "下载偏好",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(6, 16, 12, 16),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colorBorder),
				s.Shrink(0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Icon(iconFilter).Style(s.Width(18), s.Height(18), s.TextColor(colorBrandFg))
					ui.Text("解析与下载偏好").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				})
				doneBtn := ui.ButtonBase().
					Label("完成下载偏好").
					Style(styleM3TonalBtn, s.MinHeight(38), s.Padding(0, 16)).
					OnClick(func() {
						a.Haptic("light")
						a.LinkOptionsOpen.Set(false)
					}).
					Children(func() { ui.Text("完成") })
				mobile.Ink(doneBtn)
			})

			ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("默认视频清晰度").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Select(a.DefaultQuality, []string{QualityBest, Quality1080p, Quality720p, Quality480p}).
							Label("默认视频清晰度").Style(s.Width(s.Fill))
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("GIF 默认导出格式").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Select(a.DefaultGIFMode, []string{GIFModeGIF, GIFModeMP4}).
							Label("GIF 默认导出格式").Style(s.Width(s.Fill))
					})

					ui.Show(func() bool { return a.DefaultGIFMode.Get() == GIFModeGIF }, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text("GIF 动图转码规格").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
							ui.Select(a.GIFPresetLabel, []string{
								gifconv.PresetBalanced.DisplayLabel(),
								gifconv.PresetHigh.DisplayLabel(),
								gifconv.PresetCompact.DisplayLabel(),
							}).Label("GIF 转码规格").Style(s.Width(s.Fill))
						})
					})

					mobile.ListRow(mobile.RowOptions{
						Title:    "包含引用推文中的媒体",
						Subtitle: "解析转推/引用推文时一并提取其中的视频与图片",
						Trailing: func() {
							mobile.Switch(a.IncludeQuote, "包含引用推文")
						},
					})
				})
			})
		})
	})
}

// mobileAccountFilterSheet renders the Material Design 3 Account Filter & Sort Bottom Sheet.
func (a *App) mobileAccountFilterSheet() {
	c := ui.Current()
	mobile.Sheet(a.AccountFilterOpen, mobile.SheetOptions{
		DetentsFunc: adaptiveSheetDetents(c, []float32{0.66, 0.90}),
		Background:  colorCard,
		Label:       "筛选与排序",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(6, 16, 12, 16),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colorBorder),
				s.Shrink(0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Icon(iconFilter).Style(s.Width(18), s.Height(18), s.TextColor(colorBrandFg))
					ui.Text("筛选与排序").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
				})
				doneBtn := ui.ButtonBase().
					Label("完成筛选").
					Style(styleM3TonalBtn, s.MinHeight(38), s.Padding(0, 16)).
					OnClick(func() {
						a.Haptic("light")
						a.AccountFilterOpen.Set(false)
					}).
					Children(func() { ui.Text("完成") })
				mobile.Ink(doneBtn)
			})

			ui.ScrollView().KeyboardDismiss().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("文案关键词").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.SearchField(a.AccountKeyword).
							Placeholder("输入推文关键词过滤…").
							Style(s.Width(s.Fill))
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("媒体类型").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						a.mobileMediaTypeChips(a.AccountTypeFlt)
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("按视频时长筛选").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Select(a.AccountDurFlt, []string{DurFilterAll, DurFilterShort, DurFilterMedium, DurFilterLong}).
							Label("按时长筛选").Style(s.Width(s.Fill))
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("按最低分辨率筛选").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Select(a.AccountResFlt, []string{ResFilterAll, ResFilter720, ResFilter1080}).
							Label("按分辨率筛选").Style(s.Width(s.Fill))
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("排序方式").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Select(a.AccountSort, []string{SortNewest, SortLikes, SortViews, SortDuration}).
							Label("排序方式").Style(s.Width(s.Fill))
					})

					resetBtn := ui.ButtonBase().
						Label("重置所有筛选").
						Style(styleM3OutlinedBtn, s.Width(s.Fill)).
						OnClick(func() {
							a.Haptic("light")
							a.AccountTypeFlt.Set(FilterAll)
							a.AccountDurFlt.Set(DurFilterAll)
							a.AccountResFlt.Set(ResFilterAll)
							a.AccountSort.Set(SortNewest)
							a.AccountKeyword.Set("")
						}).
						Children(func() { ui.Text("重置所有筛选") })
					mobile.Ink(resetBtn)
				})
			})
		})
	})
}

// mobilePreviewSheet renders the Material Design 3 Media Preview Bottom Sheet with:
// - Native Android MediaPlayer + TextureView playback (via ui.WebView(PreviewMobileView))
// - Desktop GPU VideoPlayer fallback (for narrow desktop windows)
// - Swipeable multi-photo gallery (mobile.PageView + mobile.PageDots) with pinch-to-zoom (mobile.Zoomable)
// - Resolution/GIF switchers & 48dp download/copy buttons.
func (a *App) mobilePreviewSheet() {
	c := ui.Current()
	photoZoom := ui.NewSignal(mobile.Zoom{Scale: 1})
	ui.Watch(func() *MediaRow { return a.PreviewRow.Get() }, func(_, _ *MediaRow) {
		photoZoom.Set(mobile.Zoom{Scale: 1})
	})
	ui.Watch(func() int { return a.PreviewPage.Get() }, func(idx, _ int) {
		a.SelectPreviewGalleryPage(idx)
	})

	mobile.Sheet(a.PreviewOpen, mobile.SheetOptions{
		DetentsFunc: adaptiveSheetDetents(c, []float32{0.88, 0.96}),
		Background:  colorCard,
		Label:       "媒体预览",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			// Header.
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(6, 16, 10, 16),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
				s.Shrink(0),
			).Children(func() {
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("媒体预览").Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
					ui.Text(func() string {
						if r := a.PreviewRow.Get(); r != nil {
							parts := []string{r.Item.Type.DisplayLabel()}
							if r.Item.AuthorHandle != "" {
								parts = append(parts, "@"+r.Item.AuthorHandle)
							}
							if res := r.Item.ResolutionText(); res != "" {
								parts = append(parts, res)
							}
							if gal := a.PreviewGallery.Get(); len(gal) > 1 {
								parts = append(parts, fmt.Sprintf("%d / %d", a.PreviewPage.Get()+1, len(gal)))
							}
							return strings.Join(parts, " · ")
						}
						return ""
					}).Style(styleMetaText, s.MaxLines(1))
				})

				closeBtn := ui.ButtonBase().
					Label("关闭预览").
					Style(styleM3IconBtn48, s.Width(40), s.Height(40), s.Background(colorCard2), s.HitSlop(6)).
					OnClick(func() {
						a.Haptic("light")
						a.ClosePreview()
					}).
					Children(func() {
						ui.Icon(iconClose).Style(s.Width(16), s.Height(16))
					})
				mobile.Ink(closeBtn)
			})

			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 16, 20, 16), s.Gap(12)).Children(func() {
					// Cinema Stage.
					ui.Box().Style(
						s.Width(s.Fill),
						s.Height(300),
						s.Radius(16),
						s.Background(s.Hex("#05070B")),
						s.BorderWidth(1),
						s.BorderColor(colorBorder),
						s.Overflow(s.Clip),
						s.Position(s.Relative),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
						ui.Dynamic(func() {
							// 1. Mobile native MediaPlayer / AVPlayer view.
							if mv := a.PreviewMobileView.Get(); mv != nil {
								ui.Box().Style(s.Width(s.Fill), s.Height(300), s.Position(s.Relative), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									if nv := mv.NativeView(); nv != nil {
										ui.WebView(nv).Style(s.Width(s.Fill), s.Height(300))
									} else {
										ui.Show(func() bool { return a.PreviewPhoto.Get() != nil }, func() {
											ui.Image(a.PreviewPhoto).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(300))
										})
									}
									ui.Show(func() bool {
										st := a.PreviewMobileState.Get()
										return !st.Ready && st.Error == ""
									}, func() {
										ui.Box().Style(
											s.Position(s.Absolute),
											s.Insets(0),
											s.Align(s.Center),
											s.Justify(s.Center),
										).Children(func() {
											ui.Row().Style(
												s.Padding(8, 14),
												s.Radius(999),
												s.Background(colorScrim),
												s.Align(s.Center),
												s.Gap(8),
											).Children(func() {
												ui.Spinner().Label("视频缓冲中")
												ui.Text("正在缓冲高清视频流…").Style(s.FontSize(12), s.TextColor(colorWhite))
											})
										})
									})
								})
								return
							}

							// 2. Desktop GPU VideoPlayer (when previewing in narrow desktop viewport).
							if player := a.PreviewPlayer.Get(); player != nil {
								ui.Video(player).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(300))
								return
							}

							// 3. Swipeable multi-photo gallery (mobile.PageView + Zoomable).
							if gallery := a.PreviewGallery.Get(); len(gallery) > 1 {
								mobile.PageView(a.PreviewPage, len(gallery), func(i int) {
									pageRow := gallery[i]
									pageZoom := ui.NewSignal(mobile.Zoom{Scale: 1})
									ui.Watch(func() int { return a.PreviewPage.Get() }, func(cur, _ int) {
										if cur != i {
											pageZoom.Set(mobile.Zoom{Scale: 1})
										}
									})
									mobile.Zoomable(pageZoom, mobile.ZoomOptions{
										Min:       1,
										Max:       4,
										DoubleTap: 2,
									}, func() {
										v := pageRow.SelectedVariantValue()
										if !a.customThumbLoader && v.URL != "" {
											netimage.Image(v.URL, netimage.Options{
												MaxSide:     1440,
												Fit:         ui.Contain,
												Placeholder: s.Hex("#05070B"),
											}).Style(s.Width(s.Fill), s.Height(300))
										} else {
											ui.Show(func() bool { return a.PreviewPhoto.Get() != nil }, func() {
												ui.Image(a.PreviewPhoto).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(300))
											}, func() {
												ui.Show(func() bool { return pageRow.Thumb.Get() != nil }, func() {
													ui.Image(pageRow.Thumb).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(300))
												})
											})
										}
									}).Style(s.Width(s.Fill), s.Height(300))
								}).Style(s.Width(s.Fill), s.Height(300))
								return
							}

							// 4. Single-photo pinch-to-zoom & double-tap zoom viewer.
							if a.PreviewPhoto.Get() != nil {
								mobile.Zoomable(photoZoom, mobile.ZoomOptions{
									Min:       1,
									Max:       4,
									DoubleTap: 2,
								}, func() {
									ui.Image(a.PreviewPhoto).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(300))
								}).Style(s.Width(s.Fill), s.Height(300))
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

					// Multi-photo gallery page indicator dots + swipe hint.
					ui.Dynamic(func() {
						gal := a.PreviewGallery.Get()
						if len(gal) <= 1 {
							return
						}
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
							mobile.PageDots(a.PreviewPage, len(gal))
							ui.Text("左右滑动切换图片 · 双指缩放").Style(styleMetaText)
						})
					})

					// Mobile native playback controls bar.
					ui.Dynamic(func() {
						mv := a.PreviewMobileView.Get()
						if mv == nil {
							return
						}
						posFrac := ui.NewSignal(0.0)
						ui.Watch(func() float64 {
							st := a.PreviewMobileState.Get()
							if st.Duration <= 0 {
								return 0
							}
							f := float64(st.Position) / float64(st.Duration)
							if f < 0 {
								return 0
							}
							if f > 1 {
								return 1
							}
							return f
						}, func(v, _ float64) {
							posFrac.Set(v)
						})

						ui.Row().Style(
							s.Width(s.Fill),
							s.Padding(8, 12),
							s.Radius(14),
							s.Background(colorCard2),
							s.BorderWidth(1),
							s.BorderColor(colorBorder),
							s.Align(s.Center),
							s.Gap(8),
						).Children(func() {
							playBtn := ui.ButtonBase().
								Label("播放或暂停").
								Style(styleM3IconBtn48, s.Width(40), s.Height(40), s.Background(colorCard)).
								OnClick(func() {
									a.Haptic("light")
									if a.PreviewMobileState.Peek().Playing {
										mv.Pause()
									} else {
										mv.Play()
									}
								}).
								Children(func() {
									ui.Show(func() bool { return a.PreviewMobileState.Get().Playing }, func() {
										ui.Icon(iconPause).Style(s.Width(14), s.Height(14))
									}, func() {
										ui.Icon(iconPlay).Style(s.Width(14), s.Height(14))
									})
								})
							mobile.Ink(playBtn)

							ui.Text(func() string {
								return formatDurationClock(a.PreviewMobileState.Get().Position)
							}).Style(styleMetaText)

							ui.Slider(posFrac, 0, 1).
								Label("播放进度").
								Style(s.Grow(1)).
								OnChange(func() {
									dur := a.PreviewMobileState.Peek().Duration
									if dur > 0 {
										mv.Seek(time.Duration(posFrac.Peek() * float64(dur)))
									}
								})

							ui.Text(func() string {
								return formatDurationClock(a.PreviewMobileState.Get().Duration)
							}).Style(styleMetaText)

							muteBtn := ui.ButtonBase().
								Label("静音").
								Style(styleM3IconBtn48, s.Width(40), s.Height(40), s.Background(colorCard)).
								OnClick(func() {
									a.Haptic("light")
									next := !a.PreviewMobileMuted.Peek()
									a.PreviewMobileMuted.Set(next)
									mv.SetMuted(next)
								}).
								Children(func() {
									ui.Show(a.PreviewMobileMuted, func() {
										ui.Icon(iconVolOff).Style(s.Width(15), s.Height(15))
									}, func() {
										ui.Icon(iconVolOn).Style(s.Width(15), s.Height(15))
									})
								})
							mobile.Ink(muteBtn)
						})
					})

					// Fallback notice.
					ui.Show(func() bool { return a.PreviewFallback.Get() != "" }, func() {
						ui.Text(a.PreviewFallback).Style(s.FontSize(12), s.TextColor(colorWarnFg))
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
						}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.MaxLines(3))
					})

					// Resolution / GIF selector.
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
									OnChange(func() { a.SwitchPreviewVariant(a.PreviewVariant.Peek()) }).
									Style(s.Width(s.Fill))
							}
						case twitter.MediaGIF:
							ui.Segmented(r.GIFModeIdx, "转为 .gif", "原画 MP4").Style(s.Width(s.Fill))
						}
					})

					// Bottom 48dp CTA bar.
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
						copyBtn := ui.ButtonBase().
							Label("复制直链").
							Style(styleM3OutlinedBtn, s.MinHeight(48)).
							OnClick(func() {
								a.Haptic("light")
								a.CopyMediaURL(a.PreviewRow.Peek())
							}).
							Children(func() {
								ui.Icon(iconCopy).Style(s.Width(15), s.Height(15))
								ui.Text("复制直链")
							})
						mobile.Ink(copyBtn)

						dlLabel := "立即下载"
						if a.IsMobile() {
							dlLabel = "下载至相册"
						}
						dlBtn := ui.ButtonBase().
							Label("立即下载").
							Style(styleM3FilledBtn, s.Grow(1)).
							OnClick(func() {
								a.Haptic("medium")
								a.EnqueueMedia(a.PreviewRow.Peek())
							}).
							Children(func() {
								ui.Icon(iconDownload).Style(s.Width(16), s.Height(16))
								ui.Text(dlLabel)
							})
						mobile.Ink(dlBtn)
					})
				})
			})
		})
	})
}
