package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/netutil"
	"twitter-downloader/internal/twitter"
)

// View renders the complete MyGo Native UI with custom frameless window chrome on desktop
// and an adaptive tabbed mobile interface on narrow/Android viewports.
func (a *App) View() {
	c := ui.Current()
	a.bindContext(c)

	ui.OnCleanup(func() {
		a.Close()
	})

	// Apply saved/toggled Yurui Monochrome Ink theme immediately and reactively, keeping system bars synced.
	ui.Effect(func() {
		mode := a.DarkMode.Get()
		switch mode {
		case 1:
			c.SetTheme(yuruiInkLightTheme())
		case 2:
			c.SetTheme(yuruiInkDarkTheme())
		default:
			c.SetThemes(yuruiInkLightTheme(), yuruiInkDarkTheme())
		}
		if a.platform.SetSystemBars != nil {
			a.platform.SetSystemBars(mode)
		}
	})

	// Release preview video decoder and decoded preview bitmap automatically whenever the modal closes.
	ui.Watch(func() bool { return a.PreviewOpen.Get() }, func(open, _ bool) {
		if !open {
			a.releasePreviewResources()
		}
	})

	// Sync downloader concurrency & GIF engine and persist user settings.
	ui.Watch(func() string { return a.Concurrency.Get() }, func(v, _ string) {
		a.ApplyConcurrency(v)
		a.SaveConfig()
	})
	ui.Watch(func() string { return a.GIFEngineLabel.Get() }, func(v, _ string) {
		a.ApplyGIFEngine(v)
	})
	ui.Watch(func() string { return a.DefaultQuality.Get() }, func(_, _ string) { a.SaveConfig() })
	ui.Watch(func() string { return a.DefaultGIFMode.Get() }, func(_, _ string) { a.SaveConfig() })
	ui.Watch(func() string { return a.GIFPresetLabel.Get() }, func(_, _ string) { a.SaveConfig() })
	ui.Watch(func() bool { return a.IncludeQuote.Get() }, func(_, _ bool) { a.SaveConfig() })
	ui.Watch(func() bool { return a.ClipboardWatch.Get() }, func(_, _ bool) { a.SaveConfig() })

	// Global keyboard shortcut: Ctrl/Cmd + Enter runs the active tab's primary fetch action.
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		switch a.ActiveTab.Peek() {
		case TabAccount:
			if !a.AccountLoading.Peek() {
				a.FetchAccount()
			}
		default:
			if !a.Parsing.Peek() {
				a.ParseInput()
			}
		}
	})

	isMobileUI := ui.NewMemo(func() bool {
		return a.IsMobile() || c.Size().Get().Width < 780
	})

	// Place Toasts/Snackbars per Material Design 3 guidelines: cleanly above the mobile Bottom Navigation Bar
	// and bottom thumb-zone input docks (or above the docked composer when the IME keyboard is open).
	safe := c.SafeArea()
	ui.ToastViewport(func(v ui.Element) {
		v.Style(
			s.Position(s.Absolute),
			s.Left(14),
			s.Right(14),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if !isMobileUI.Get() {
					return s.Bottom(34)
				}
				b := safe.Get().Bottom
				tab := a.ActiveTab.Get()
				hasDock := tab == TabLinks || tab == TabAccount
				if b > mobileKeyboardInsetThreshold {
					if hasDock {
						return s.Bottom(b + 80)
					}
					return s.Bottom(b + 14)
				}
				offset := float32(76)
				if tab == TabLinks {
					offset = 142
				} else if tab == TabAccount {
					offset = 142
					if a.AccountCursor.Get() != "" {
						offset = 182
					}
				}
				return s.Bottom(b + offset)
			}),
			ui.Animate(trM3Bar),
		)
	})

	// MyGo's engine root automatically pads the window inside SafeArea (status bar, cutout,
	// gesture bar, and IME keyboard), so our root container stays at Padding(0) to avoid double insets.
	ui.Column().Style(styleRoot).Children(func() {
		ui.Show(isMobileUI, func() {
			a.mobileShell()
		}, func() {
			a.customTitleBar()
			a.desktopBody()
			a.footerBar()
			a.settingsDialog()
			a.authDialog()
			a.previewDialog()
		})
	})
}

// customTitleBar renders our frameless Windows/Desktop titlebar with brand identity,
// animated navigation pills, draggable spacer, status actions, and custom caption buttons.
func (a *App) customTitleBar() {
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

	ui.Row().Style(styleTitleBar).Children(func() {
		// Brand identity (draggable).
		ui.Row().DragWindow().OnWindowDoubleClick(a.ToggleMaximizeWindow).
			Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).Children(func() {
			ui.Box().Style(styleBrandBadge).Children(func() {
				ui.Icon(iconBrand).Style(s.Width(15), s.Height(15), s.TextColor(colorOnBrand))
			})
			ui.Text("XFlow").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
			ui.Text("v2.3.3").Style(stylePill, s.Background(colorSubtle), s.TextColor(colorMutedFg))
		})

		// Primary view navigation pills inside a Yurui Ink segmented container.
		ui.Row().Style(styleNavGroup).Children(func() {
			a.navPill(TabLinks, iconLink, "链接解析", nil)
			a.navPill(TabAccount, iconUser, "账号抓取", nil)
			a.navPill(TabQueue, iconDownload, "下载队列", func() string {
				if active := activeQueueCount.Get(); active > 0 {
					return fmt.Sprintf("%d", active)
				}
				if total := totalQueueCount.Get(); total > 0 {
					return fmt.Sprintf("%d", total)
				}
				return ""
			})
		})

		// Flexible draggable spacer so the user can grab the title bar to move or double-click to maximize.
		ui.Box().DragWindow().OnWindowDoubleClick(a.ToggleMaximizeWindow).
			Style(s.Grow(1), s.Height(s.Fill))

		// Minimal utility controls: X Login status pill + Settings (Proxy, GIF engine, Save dir & Theme live in Settings).
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0)).Children(func() {
			ui.ButtonBase().
				Label("X 账号登录").
				Style(
					styleIconBtn,
					s.Radius(999),
					s.Dynamic(func() s.Attr {
						if a.AuthLoggedIn.Get() {
							return s.Of(s.Background(colorOkBg), s.BorderColor(colorOkBorder), s.TextColor(colorOkFg))
						}
						return s.Of(s.Background(colorBrandSoft), s.BorderColor(colorAccentBorder), s.TextColor(colorBrandFg))
					}),
				).
				Tooltip(func() string {
					if a.AuthLoggedIn.Get() {
						return "已登录 X 账号：已强制使用登录态抓取敏感账号与完整历史（点击管理或退出）"
					}
					return "一键弹出 X 登录窗口，登录完成后自动同步并关闭（免复制 Cookie）"
				}).
				OnClick(a.HandleAuthButtonClick).
				Children(func() {
					ui.Show(a.AuthLoggedIn, func() {
						ui.Icon(iconShieldCheck).Style(s.Width(13), s.Height(13))
					}, func() {
						ui.Icon(iconLogin).Style(s.Width(13), s.Height(13))
					})
					ui.Text(a.AuthDisplayLabel).Style(s.FontSize(11), s.FontWeight(s.Semibold))
				})

			ui.ButtonBase().Style(styleIconBtn).Label("设置").OnClick(a.OpenSettings).
				Tooltip(func() string {
					return fmt.Sprintf("应用设置（主题 / 代理：%s / GIF：%s / 目录：%s）",
						a.ProxyStatusText.Get(), a.GIFEngineStatus.Get(), shortenPath(a.OutputDir.Get(), 24))
				}).
				Children(func() {
					ui.Icon(iconSettings).Style(s.Width(14), s.Height(14))
					ui.Text("设置").Style(s.FontSize(11), s.FontWeight(s.Medium))
				})
		})

		// Custom frameless window caption controls (Minimize / Maximize-Restore / Close).
		if a.platform.CustomChrome {
			ui.Box().Style(s.Width(1), s.Height(18), s.Background(colorBorder), s.Margin(0, 2))
			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
				ui.ButtonBase().Style(styleWinBtn).Label("最小化").Tooltip("最小化").
					OnClick(a.MinimizeWindow).Children(func() {
					ui.Icon(iconMin).Style(s.Width(12), s.Height(12))
				})
				ui.ButtonBase().Style(styleWinBtn).Label("最大化").Tooltip("最大化 / 还原").
					OnClick(a.ToggleMaximizeWindow).Children(func() {
					ui.Show(a.IsMaximized, func() {
						ui.Icon(iconRestore).Style(s.Width(12), s.Height(12))
					}, func() {
						ui.Icon(iconMax).Style(s.Width(12), s.Height(12))
					})
				})
				ui.ButtonBase().Style(styleWinCloseBtn).Label("关闭窗口").Tooltip("关闭").
					OnClick(a.CloseWindow).Children(func() {
					ui.Icon(iconClose).Style(s.Width(12), s.Height(12))
				})
			})
		}
	})
}

func (a *App) navPill(tab int, ic *ui.SVG, label string, badgeFn func() string) {
	ui.ButtonBase().
		Label(label).
		Style(
			styleNavPill,
			s.When(func() bool { return a.ActiveTab.Get() == tab }, styleNavPillActive),
		).
		OnClick(func() { a.ActiveTab.Set(tab) }).
		Children(func() {
			ui.Icon(ic).Style(s.Width(14), s.Height(14))
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			if badgeFn != nil {
				ui.Show(func() bool { return badgeFn() != "" }, func() {
					ui.Text(badgeFn).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
				})
			}
		})
}

func (a *App) desktopBody() {
	ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Overflow(s.Clip)).Children(func() {
		ui.Show(func() bool { return a.ActiveTab.Get() == TabLinks }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				a.inputCard(false)
				ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Padding(0, 16, 12, 16), s.Overflow(s.Clip)).Children(func() {
					ui.SplitPercent(a.SplitRatio, func() { a.parsedPane(false) }, a.queuePane).
						Gap(12).
						Limits(ui.SplitLimits{FirstMin: 400, SecondMin: 300}).
						Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
		})

		ui.Show(func() bool { return a.ActiveTab.Get() == TabAccount }, func() {
			a.accountWorkspace(false)
		})

		ui.Show(func() bool { return a.ActiveTab.Get() == TabQueue }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12, 16, 12, 16), s.Overflow(s.Clip)).Children(func() {
				a.queuePane()
			})
		})
	})
}

func (a *App) inputCard(compact bool) {
	secStyle := styleInputSection
	maxLines := 3
	if compact {
		secStyle = s.Of(s.Width(s.Fill))
		maxLines = 2
	}

	ui.Box().Style(secStyle).Children(func() {
		ui.Column().Style(styleCard).Children(func() {
			ui.TextArea(a.InputText).
				Lines(2, maxLines).
				Placeholder("粘贴一条或多条 X / Twitter 推文或直播回放链接（支持 /status/、/i/broadcasts/、pscp.tv、t.co 或推文 ID）").
				OnSubmit(func() {
					if !a.Parsing.Peek() {
						a.ParseInput()
					}
				}).
				Style(s.Width(s.Fill))

			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Wrap(true),
				s.Gap(8),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.ButtonBase().
						Label("解析链接").
						Style(styleActionPrimary).
						Disabled(func() bool {
							return a.Parsing.Get() || strings.TrimSpace(a.InputText.Get()) == ""
						}).
						OnClick(a.ParseInput).
						Children(func() {
							ui.Icon(iconSparkles).Style(s.Width(14), s.Height(14))
							ui.Text(func() string {
								if a.Parsing.Get() {
									return "解析中…"
								}
								return "解析链接"
							})
						})

					ui.ButtonBase().Label("剪贴板粘贴").Style(styleActionGhost).OnClick(a.PasteFromClipboard).Children(func() {
						ui.Icon(iconCopy).Style(s.Width(13), s.Height(13))
						ui.Text("剪贴板粘贴")
					})

					ui.ButtonBase().Label("清空").Style(styleActionGhost).
						Disabled(func() bool { return a.InputText.Get() == "" }).
						OnClick(a.ClearInput).
						Children(func() { ui.Text("清空") })

					ui.Show(a.Parsing, func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Spinner().Label("正在解析推文")
							ui.Text(a.ParseProgress).Style(styleCompactLabel)
						})
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text("清晰度").Style(styleCompactLabel)
						ui.Select(a.DefaultQuality, []string{QualityBest, Quality1080p, Quality720p, Quality480p}).
							Label("默认清晰度")
					})

					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text("GIF").Style(styleCompactLabel)
						ui.Select(a.DefaultGIFMode, []string{GIFModeGIF, GIFModeMP4}).
							Label("默认 GIF 格式")
					})

					ui.Show(func() bool {
						return a.DefaultGIFMode.Get() == GIFModeGIF
					}, func() {
						ui.Select(a.GIFPresetLabel, []string{
							gifconv.PresetBalanced.DisplayLabel(),
							gifconv.PresetHigh.DisplayLabel(),
							gifconv.PresetCompact.DisplayLabel(),
						}).Label("GIF 转码规格")
					})

					ui.Switch(a.IncludeQuote, "引用推文")

					if !compact {
						ui.Select(a.Concurrency, []string{Conc1, Conc2, Conc3, Conc5}).
							Label("并发下载数")
					}
				})
			})
		})
	})
}

func (a *App) settingsDialog() {
	ui.Dialog(a.SettingsOpen, func(panel ui.Element) {
		panel.Style(styleDialogPanel)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconSettings).Style(s.Width(16), s.Height(16), s.TextColor(colorBrandFg))
				ui.Text("应用设置").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
			})
			ui.ButtonBase().Label("完成").Style(styleActionGhost).OnClick(func() { a.SettingsOpen.Set(false) }).
				Children(func() { ui.Text("完成") })
		})

		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(600)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 6, 0, 0), s.Gap(10)).Children(func() {
				// Section 0: Appearance & Theme.
				ui.Column().Style(styleDialogSection).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Text("外观与主题").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Row().Style(styleNavGroup).Children(func() {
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
								ui.ButtonBase().
									Label(lbl).
									Style(
										styleNavPill,
										s.When(func() bool { return a.DarkMode.Get() == m }, styleNavPillActive),
									).
									OnClick(func() { a.SetThemeMode(m) }).
									Children(func() { ui.Text(lbl).Style(s.FontSize(11), s.FontWeight(s.Medium)) })
							}
						})
					})
				})

				// Section 1: Network Proxy.
				ui.Column().Style(styleDialogSection).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text("网络代理").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Text(func() string {
							return "当前：" + a.ProxyStatusText.Get()
						}).Style(stylePill, s.Background(colorBrandSoft), s.TextColor(colorBrandFg))
					})
					ui.Text("默认自动读取 Windows 系统代理（Clash / v2rayN / PAC）；也可手动指定 HTTP 或 SOCKS5 代理。").
						Style(styleMetaText)

					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Select(a.ProxyModeLabel, []string{
							netutil.ProxySystem.DisplayLabel(),
							netutil.ProxyCustom.DisplayLabel(),
							netutil.ProxyDirect.DisplayLabel(),
						}).Label("代理模式")
						ui.ButtonBase().Label("应用代理").Style(styleActionPrimary).OnClick(a.ApplyProxySettings).
							Children(func() { ui.Text("应用代理") })
					})

					ui.Show(func() bool {
						return netutil.ModeFromLabel(a.ProxyModeLabel.Get()) == netutil.ProxyCustom
					}, func() {
						ui.TextInput(a.ProxyCustomURL).
							Placeholder("例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:10808").
							OnSubmit(a.ApplyProxySettings).
							Style(s.Width(s.Fill))
					})

					ui.Show(func() bool { return a.ProxyErrorText.Get() != "" }, func() {
						ui.Text(a.ProxyErrorText).Style(s.FontSize(11), s.TextColor(colorErrFg))
					})
				})

				// Section 2: Zero-FFmpeg Native GIF Transcoder Engine.
				ui.Column().Style(styleDialogSection).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text("GIF 转码引擎（免 ffmpeg）").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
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
					ui.Text("Windows 默认使用系统原生 Media Foundation 解码 + 纯 Go 256 色自适应调色板编码，完全无需安装 ffmpeg。").
						Style(styleMetaText)

					ui.Select(a.GIFEngineLabel, []string{
						GIFEngineAutoLabel,
						GIFEngineNativeLabel,
						GIFEngineFFmpegLabel,
					}).Label("GIF 转码引擎")

					ui.Show(func() bool {
						return gifEngineFromLabel(a.GIFEngineLabel.Get()) == gifconv.EngineFFmpeg
					}, func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.TextInput(a.FFmpegInputPath).
								Placeholder("留空自动检测，或输入可选 ffmpeg.exe 路径").
								OnSubmit(a.RefreshFFmpeg).
								Style(s.Grow(1))
							if a.platform.PickFFmpegFile != nil {
								ui.Button("浏览…").OnClick(a.PickFFmpegFile)
							}
							ui.Button("检测").OnClick(a.RefreshFFmpeg)
						})
					})
				})

				// Section 3: Clipboard, X Login & Downloads.
				ui.Column().Style(styleDialogSection).Children(func() {
					ui.Text("下载与账号登录").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text("X 登录模式").Style(styleCompactLabel)
							ui.Box().Style(
								stylePill,
								s.Dynamic(func() s.Attr {
									if a.AuthLoggedIn.Get() {
										return s.Of(s.Background(colorOkBg), s.TextColor(colorOkFg))
									}
									return s.Of(s.Background(colorMutedBg), s.TextColor(colorMutedFg))
								}),
							).Children(func() {
								ui.Text(func() string {
									if a.AuthLoggedIn.Get() {
										if sn := a.AuthScreenName.Get(); sn != "" {
											return "已登录 @" + sn
										}
										return "已登录"
									}
									return "未登录"
								})
							})
						})
						ui.ButtonBase().Label("管理 X 登录").Style(styleActionGhost).OnClick(func() {
							a.SettingsOpen.Set(false)
							a.HandleAuthButtonClick()
						}).Children(func() {
							ui.Text(func() string {
								if a.AuthLoggedIn.Get() {
									return "管理登录态"
								}
								return "一键登录 X"
							})
						})
					})
					ui.Switch(a.ClipboardWatch, "自动嗅探剪贴板中的推特链接（复制链接时自动填入）")
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						ui.Text("并发下载线程").Style(styleCompactLabel)
						ui.Select(a.Concurrency, []string{Conc1, Conc2, Conc3, Conc5}).Label("并发下载线程")
					})
					if a.supportsFolder {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
							ui.Text(func() string {
								return "保存目录：" + shortenPath(a.OutputDir.Get(), 30)
							}).Style(styleCompactLabel)
							ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Button("打开目录").OnClick(a.OpenOutputDir)
								ui.Button("更改目录").OnClick(a.ChooseOutputDir)
							})
						})
					}
				})
			})
		})
	})
}

func (a *App) authDialog() {
	ui.Dialog(a.AuthDialogOpen, func(panel ui.Element) {
		panel.Style(styleDialogPanel)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Show(a.AuthLoggedIn, func() {
					ui.Icon(iconShieldCheck).Style(s.Width(16), s.Height(16), s.TextColor(colorOkFg))
				}, func() {
					ui.Icon(iconLogin).Style(s.Width(16), s.Height(16), s.TextColor(colorBrandFg))
				})
				ui.Text("X 账号登录模式").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
			})
			ui.ButtonBase().Label("关闭账号窗口").Style(styleActionGhost).OnClick(func() { a.AuthDialogOpen.Set(false) }).
				Children(func() { ui.Text("完成") })
		})

		ui.Show(a.AuthLoggedIn, func() {
			ui.Column().Style(styleDialogSection).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(func() string {
							if sn := a.AuthScreenName.Get(); sn != "" {
								return "当前已登录 @" + sn
							}
							return "当前已登录 X 账号"
						}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
						ui.Text("自动持久化").Style(stylePill, s.Background(colorOkBg), s.TextColor(colorOkFg))
					})
				})
				ui.Text("抓取敏感/年龄限制账号、私密关注账号与翻页完整历史时将自动复用此会话；下次打开软件免重新登录。").
					Style(styleMetaText)

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
					ui.ButtonBase().Label("打开 X 检查会话").Style(styleActionPrimary).
						Disabled(a.AuthBusy).
						OnClick(a.OpenAuthBrowserWindow).
						Children(func() {
							ui.Icon(iconGlobe).Style(s.Width(13), s.Height(13))
							ui.Text("打开 X 检查会话")
						})
					ui.ButtonBase().Label("刷新状态").Style(styleActionGhost).
						Disabled(a.AuthBusy).
						OnClick(a.RefreshAuthSession).
						Children(func() { ui.Text("刷新状态") })
					ui.ButtonBase().Label("退出登录").Style(styleActionGhost, s.BorderColor(colorErrFg), s.TextColor(colorErrFg)).
						Disabled(a.AuthBusy).
						OnClick(a.LogoutX).
						Children(func() { ui.Text("退出登录") })
				})
			})
		}, func() {
			ui.Column().Style(styleDialogSection).Children(func() {
				ui.Text("一键傻瓜式登录（推荐）").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text("点击下方按钮会弹出官方 X 登录窗（自动跟随你的系统/自定义代理）。登录完成后窗口会自动关闭并同步，无需手动复制 Cookie。").
					Style(styleMetaText)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.ButtonBase().Label("一键打开 X 登录窗口").Style(styleActionPrimary).
						Disabled(a.AuthBusy).
						OnClick(a.StartOneClickLogin).
						Children(func() {
							ui.Icon(iconLogin).Style(s.Width(14), s.Height(14))
							ui.Text("一键打开 X 登录窗口")
						})
					ui.Show(a.AuthBusy, func() {
						ui.Spinner().Label("正在同步登录状态")
					})
				})
			})
		})

		ui.Show(func() bool { return a.AuthErrorText.Get() != "" }, func() {
			ui.Text(a.AuthErrorText).Style(s.FontSize(11), s.TextColor(colorErrFg))
		})

		// Optional collapsible manual cookie fallback (hidden by default to keep UX foolproof).
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.ButtonBase().Label("手动粘贴 Cookie").Style(styleChipBtn).OnClick(func() {
				a.AuthManualOpen.Set(!a.AuthManualOpen.Peek())
			}).Children(func() {
				ui.Text(func() string {
					if a.AuthManualOpen.Get() {
						return "收起手动导入 Cookie"
					}
					return "高级备用：手动粘贴 Cookie（免弹窗）"
				})
			})

			ui.Show(a.AuthManualOpen, func() {
				ui.Column().Style(styleDialogSection).Children(func() {
					ui.Text("支持直接粘贴 auth_token=...; ct0=...、JSON 数组或 cookies.txt 内容。").Style(styleMetaText)
					ui.TextArea(a.AuthCookieInput).
						Lines(2, 3).
						Placeholder("auth_token=...; ct0=...").
						Style(s.Width(s.Fill))
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End)).Children(func() {
						ui.ButtonBase().Label("导入并启用").Style(styleActionPrimary).
							Disabled(func() bool { return a.AuthBusy.Get() || strings.TrimSpace(a.AuthCookieInput.Get()) == "" }).
							OnClick(a.ImportAuthCookieString).
							Children(func() { ui.Text("导入并启用") })
					})
				})
			})
		})
	})
}

func (a *App) parsedPane(compact bool) {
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

	ui.Column().Style(stylePaneCard).Children(func() {
		ui.Row().Style(stylePaneHeader).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("已解析媒体").Style(stylePaneTitle)
				ui.Badge(func() string {
					return fmt.Sprintf("%d", visibleMediaCount.Get())
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
				ui.Segmented(a.MediaFilter, "全部", "视频", "GIF", "图片")
				ui.ButtonBase().Label("全部下载").Style(styleActionPrimary).
					Disabled(func() bool { return visibleMediaCount.Get() == 0 }).
					OnClick(a.EnqueueAllVisible).
					Children(func() {
						ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
						ui.Text("全部下载")
					})
				ui.ButtonBase().Label("清空列表").Style(styleActionGhost).
					Disabled(func() bool { return !hasParsedContent.Get() }).
					OnClick(a.ClearParsed).
					Children(func() { ui.Text("清空列表") })
			})
		})

		ui.Show(hasParsedContent, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
					ui.For(a.ParseFailures, func(f ParseFailure) string { return f.ID }, func(f ParseFailure) {
						a.parseFailureCard(f)
					})
					ui.For(a.Tweets, func(e *ParsedTweetEntry) string { return e.Key }, func(e *ParsedTweetEntry) {
						a.tweetCard(e, compact)
					})
				})
			})
		}, func() {
			ui.Column().Style(styleEmptyBox).Children(func() {
				ui.Box().Style(s.Width(44), s.Height(44), s.Radius(12), s.Background(colorBrandSoft), s.TextColor(colorBrandFg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(iconLink).Style(s.Width(20), s.Height(20))
				})
				ui.Text("等待解析推文链接").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text("粘贴一条或多条 X / Twitter 链接后按 Ctrl + Enter，或切换到顶部「账号抓取」按用户名批量浏览下载").
					Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
			})
		})
	})
}

func (a *App) parseFailureCard(f ParseFailure) {
	ui.Row().Style(styleErrorCard).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(2)).Children(func() {
			ui.Text(fmt.Sprintf("解析失败：%s", f.RawInput)).
				Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colorErrFg), s.MaxLines(1))
			ui.Text(f.Message).
				Style(s.FontSize(11), s.TextColor(colorErrFg), s.MaxLines(2))
		})
		ui.Row().Style(s.Gap(6), s.Shrink(0)).Children(func() {
			ui.Button("重试").OnClick(func() { a.RetryParseFailure(f.ID) })
			ui.Button("忽略").OnClick(func() { a.DismissParseFailure(f.ID) })
		})
	})
}

func (a *App) tweetCard(entry *ParsedTweetEntry, compact bool) {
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

		ui.Column().Style(styleTweetCard).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.Shrink(1)).Children(func() {
					ui.Text(authorTitle).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(1))
					if handle != "" {
						ui.Text(handle).Style(styleMetaText, s.MaxLines(1))
					}
					if tw.Source != "" {
						ui.Text(tw.Source).Style(stylePill, s.Background(colorMutedBg), s.TextColor(colorMutedFg))
					}
					if tw.Likes > 0 {
						ui.Text("♥ " + twitter.FormatCount(tw.Likes)).Style(styleMetaText)
					}
				})

				ui.Button("移除").OnClick(func() { a.RemoveTweet(entry.Key) })
			})

			if tw.Text != "" {
				ui.Text(tw.Text).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for _, row := range entry.Rows {
					a.mediaItemRow(row, compact)
				}
			})
		})
	})
}

func (a *App) mediaItemRow(row *MediaRow, compact bool) {
	ui.Show(func() bool { return a.MediaRowVisible(row) }, func() {
		m := row.Item

		renderThumb := func(w, h float32) {
			ui.Box().Group().OnClick(func() { a.OpenPreview(row) }).
				Tooltip("点击在线预览").
				Style(
					s.Width(w),
					s.Height(h),
					s.Shrink(0),
					s.Radius(8),
					s.Background(colorSubtle),
					s.Overflow(s.Clip),
					s.Position(s.Relative),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				ui.Show(func() bool { return row.Thumb.Get() != nil }, func() {
					ui.Image(row.Thumb).Fit(ui.Cover).Style(s.Width(w), s.Height(h))
				}, func() {
					ui.Text(m.Type.DisplayLabel()).Style(styleMetaText)
				})

				// Animated play / inspect overlay on top of thumbnail.
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					ui.Box().Style(stylePlayOverlay).Children(func() {
						if m.Type == twitter.MediaPhoto {
							ui.Icon(iconEye).Style(s.Width(14), s.Height(14))
						} else {
							ui.Icon(iconPlay).Style(s.Width(13), s.Height(13))
						}
					})
				})
			})
		}

		renderBadgesAndMeta := func() {
			ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
				pillBg, pillFg := mediaTypeColors(m.Type)
				ui.Text(m.Type.DisplayLabel()).Style(stylePill, s.Background(pillBg), s.TextColor(pillFg))

				if m.FromQuote {
					qLabel := "引用推文"
					if m.QuoteAuthor != "" {
						qLabel = "引用 @" + m.QuoteAuthor
					}
					ui.Text(qLabel).Style(stylePill, s.Background(colorQuoteBg), s.TextColor(colorQuoteFg))
				}

				var meta []string
				if res := m.ResolutionText(); res != "" {
					meta = append(meta, res)
				}
				if dur := m.DurationText(); dur != "" {
					meta = append(meta, dur)
				}
				if len(meta) > 0 {
					ui.Text(strings.Join(meta, " · ")).Style(styleMetaText)
				}
			})
		}

		renderPicker := func() {
			switch m.Type {
			case twitter.MediaVideo:
				if len(row.VariantLabels) > 1 {
					ui.Select(row.SelectedVariant, row.VariantLabels).Label("视频清晰度")
				} else if len(row.VariantLabels) == 1 {
					ui.Text(row.VariantLabels[0]).Style(styleCompactLabel)
				}
			case twitter.MediaGIF:
				ui.Segmented(row.GIFModeIdx, "转为 .gif", "原画 MP4")
			default:
				if len(row.VariantLabels) > 0 {
					ui.Text(row.VariantLabels[0]).Style(styleCompactLabel)
				}
			}
		}

		if compact {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(10),
				s.Radius(10),
				s.Background(colorCard),
				s.BorderWidth(1),
				s.BorderColor(colorBorder),
				s.Gap(8),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					renderThumb(80, 52)
					ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4)).Children(func() {
						renderBadgesAndMeta()
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
					renderPicker()
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.ButtonBase().Label("下载").Style(styleActionPrimary, s.Grow(1)).OnClick(func() { a.EnqueueMedia(row) }).
						Children(func() {
							ui.Icon(iconDownload).Style(s.Width(13), s.Height(13))
							ui.Text("下载")
						})
					ui.ButtonBase().Label("预览").Style(styleActionGhost).OnClick(func() { a.OpenPreview(row) }).
						Children(func() { ui.Text("预览") })
					ui.ButtonBase().Label("复制直链").Style(styleActionGhost).OnClick(func() { a.CopyMediaURL(row) }).
						Children(func() { ui.Text("复制") })
				})
			})
			return
		}

		ui.Row().Style(styleMediaRow).Children(func() {
			renderThumb(108, 66)

			ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(6)).Children(func() {
				renderBadgesAndMeta()
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
					renderPicker()
				})
			})

			ui.Column().Style(s.Gap(5), s.Shrink(0), s.Align(s.End)).Children(func() {
				ui.Row().Style(s.Gap(5)).Children(func() {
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
				ui.ButtonBase().Label("复制直链").Style(styleIconBtn).OnClick(func() { a.CopyMediaURL(row) }).
					Children(func() {
						ui.Icon(iconCopy).Style(s.Width(12), s.Height(12))
						ui.Text("复制直链").Style(s.FontSize(11))
					})
			})
		})
	})
}

func (a *App) queuePane() {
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

	ui.Column().Style(stylePaneCard).Children(func() {
		ui.Row().Style(stylePaneHeader).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("下载队列").Style(stylePaneTitle)
				ui.Badge(func() string {
					return fmt.Sprintf("%d 进行 / %d 完成", activeCount.Get(), doneCount.Get())
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.ButtonBase().Label("全部取消").Style(styleActionGhost).
					Disabled(func() bool { return activeCount.Get() == 0 }).
					OnClick(a.CancelAllJobs).
					Children(func() { ui.Text("全部取消") })
				ui.ButtonBase().Label("清除已完成").Style(styleActionGhost).
					Disabled(func() bool { return !hasFinished.Get() }).
					OnClick(a.ClearFinishedJobs).
					Children(func() { ui.Text("清除已完成") })
			})
		})

		ui.Show(hasQueue, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
					ui.For(a.QueueRows, func(r *QueueRow) string { return r.ID }, func(r *QueueRow) {
						a.queueItemRow(r)
					})
				})
			})
		}, func() {
			ui.Column().Style(styleEmptyBox).Children(func() {
				ui.Box().Style(s.Width(44), s.Height(44), s.Radius(12), s.Background(colorSubtle), s.TextColor(s.Palette.TextMuted), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(iconDownload).Style(s.Width(20), s.Height(20))
				})
				ui.Text("下载队列为空").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text("解析链接或抓取账号媒体后点击下载，此处将实时显示并发进度与速率").
					Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
			})
		})
	})
}

func (a *App) queueItemRow(row *QueueRow) {
	isActive := ui.NewMemo(func() bool { return row.Status.Get().IsActive() })
	isDone := ui.NewMemo(func() bool { return row.Status.Get() == downloader.StatusDone })
	canRetry := ui.NewMemo(func() bool {
		st := row.Status.Get()
		return st == downloader.StatusFailed || st == downloader.StatusCanceled
	})

	ui.Column().Style(styleQueueRow).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(row.Filename).
				Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.TextColor(s.Palette.Text),
					s.Width(0),
					s.Grow(1),
					s.Shrink(1),
					s.Overflow(s.Clip),
					s.MaxLines(1),
				).
				TruncateMiddle().
				Tooltip(row.FilePath)

			ui.Text(func() string {
				return row.Status.Get().DisplayLabel()
			}).Style(stylePill, s.Dynamic(func() s.Attr {
				bg, fg := statusColors(row.Status.Get())
				return s.Of(s.Background(bg), s.TextColor(fg))
			}), s.Shrink(0))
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

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(row.DetailText).Style(
				s.FontSize(11),
				s.Grow(1),
				s.Shrink(1),
				s.MaxLines(2),
				s.Dynamic(func() s.Attr {
					if row.Status.Get() == downloader.StatusFailed {
						return s.TextColor(colorErrFg)
					}
					return s.TextColor(s.Palette.TextMuted)
				}),
			)

			ui.Row().Style(s.Gap(6), s.Shrink(0)).Children(func() {
				ui.Show(isActive, func() {
					ui.Button("取消").OnClick(func() { a.CancelJob(row.ID) })
				})
				ui.Show(isDone, func() {
					ui.Row().Style(s.Gap(6)).Children(func() {
						if a.platform.ShowInFolder != nil {
							ui.Button("定位").OnClick(func() { a.RevealDownloadedFile(row) })
						}
						if a.platform.OpenPath != nil {
							ui.Button("打开").OnClick(func() { a.OpenDownloadedFile(row) })
						}
					})
				})
				ui.Show(canRetry, func() {
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.Button("重试").OnClick(func() { a.RetryJob(row.ID) })
						ui.Button("移除").OnClick(func() { a.RemoveJob(row.ID) })
					})
				})
			})
		})
	})
}

func (a *App) footerBar() {
	ui.Row().Style(styleFooter).Children(func() {
		ui.Text(func() string {
			sniff := "关闭"
			if a.ClipboardWatch.Get() {
				sniff = "开启"
			}
			return fmt.Sprintf("Ctrl+Enter 快速执行 · 免 ffmpeg GIF 引擎：%s · 剪贴板嗅探：%s", a.GIFEngineStatus.Get(), sniff)
		}).Style(styleMetaText)

		ui.Text(func() string {
			_ = a.QueueRevision.Get()
			total := len(a.QueueRows.Get())
			if total == 0 {
				return "就绪"
			}
			active, done, failed := 0, 0, 0
			for _, r := range a.QueueRows.Get() {
				switch r.Status.Get() {
				case downloader.StatusDone:
					done++
				case downloader.StatusFailed:
					failed++
				default:
					if r.Status.Get().IsActive() {
						active++
					}
				}
			}
			return fmt.Sprintf("队列 %d · 进行中 %d · 已完成 %d · 失败 %d", total, active, done, failed)
		}).Style(styleMetaText)
	})
}

func mediaTypeColors(t twitter.MediaType) (bg, fg s.Color) {
	switch t {
	case twitter.MediaVideo:
		return colorVideoBg, colorVideoFg
	case twitter.MediaGIF:
		return colorGIFBg, colorGIFFg
	case twitter.MediaPhoto:
		return colorPhotoBg, colorPhotoFg
	default:
		return colorMutedBg, colorMutedFg
	}
}

func statusColors(st downloader.Status) (bg, fg s.Color) {
	switch st {
	case downloader.StatusDownloading:
		return colorVideoBg, colorVideoFg
	case downloader.StatusMuxing, downloader.StatusConverting:
		return colorGIFBg, colorGIFFg
	case downloader.StatusDone:
		return colorOkBg, colorOkFg
	case downloader.StatusFailed:
		return colorErrBg, colorErrFg
	case downloader.StatusCanceled:
		return colorWarnBg, colorWarnFg
	default:
		return colorMutedBg, colorMutedFg
	}
}
