package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"twitter-downloader/internal/downloader"
	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/twitter"
)

// View renders the complete native desktop UI. It runs once when the window opens
// and binds every dynamic element to signals.
func (a *App) View() {
	c := ui.Current()
	a.bindContext(c)

	ui.OnCleanup(func() {
		a.Close()
	})

	// Keep downloader concurrency synced with the selector.
	ui.Watch(func() string { return a.Concurrency.Get() }, func(v, _ string) {
		a.ApplyConcurrency(v)
	})

	// Global keyboard shortcut: Cmd/Ctrl + Enter triggers parsing from anywhere in the window.
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		if !a.Parsing.Peek() {
			a.ParseInput()
		}
	})

	ui.Column().Style(styleRoot).Children(func() {
		a.headerBar()
		a.inputCard()

		// Main split workspace: left = parsed media cards, right = concurrent download queue.
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Padding(0, 18, 12, 18), s.Overflow(s.Clip)).Children(func() {
			ui.SplitPercent(a.SplitRatio, a.parsedPane, a.queuePane).
				Gap(12).
				Limits(ui.SplitLimits{FirstMin: 380, SecondMin: 280}).
				Style(s.Width(s.Fill), s.Height(s.Fill))
		})

		a.footerBar()
	})
}

func (a *App) headerBar() {
	ui.Row().Style(styleHeader).Children(func() {
		ui.Column().Style(s.Gap(2), s.Shrink(1)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("X / 推特视频 & GIF 下载器").Style(styleAppTitle)
				ui.Text("MyGo Native").Style(stylePill, s.Background(colorVideoBg), s.TextColor(colorVideoFg))
			})
			ui.Text("多源免登录解析 · 多清晰度原画 MP4 · 真 GIF 调色板转码 · 批量并发队列").Style(styleSubtitle)
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).Children(func() {
			// ffmpeg availability badge.
			ui.Show(a.FFmpegAvailable, func() {
				ui.Text("ffmpeg 已就绪").
					Style(stylePill, s.Background(colorOkBg), s.TextColor(colorOkFg)).
					Tooltip(func() string { return "已检测到 ffmpeg：" + a.FFmpegPath.Get() })
			}, func() {
				ui.Text("未检测到 ffmpeg").
					Style(stylePill, s.Background(colorWarnBg), s.TextColor(colorWarnFg)).
					Tooltip("安装 ffmpeg 后可将推特 GIF 转为真 .gif 文件：" + gifconv.InstallHint())
			})

			// Theme switcher button.
			ui.Button(func() string {
				switch a.DarkMode.Get() {
				case 1:
					return "主题：浅色"
				case 2:
					return "主题：深色"
				default:
					return "主题：自动"
				}
			}).OnClick(a.CycleTheme)

			// Output folder display & picker buttons.
			ui.Row().Style(
				s.Align(s.Center),
				s.Gap(6),
				s.Padding(4, 8),
				s.Radius(8),
				s.Background(colorCard2),
				s.BorderWidth(1),
				s.BorderColor(colorBorder),
			).Children(func() {
				ui.Text("保存至").Style(styleMetaText)
				ui.Text(func() string {
					return shortenPath(a.OutputDir.Get(), 26)
				}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text)).
					Tooltip(a.OutputDir)
				ui.Button("更改目录").OnClick(a.ChooseOutputDir)
				ui.Button("打开").OnClick(a.OpenOutputDir)
			})
		})
	})
}

func (a *App) inputCard() {
	ui.Box().Style(styleInputSection).Children(func() {
		ui.Column().Style(styleCard).Children(func() {
			ui.TextArea(a.InputText).
				Lines(2, 3).
				Placeholder("粘贴一条或多条 X / Twitter 推文链接（支持 x.com / twitter.com / fxtwitter / vxtwitter / t.co 或推文 ID，每行一条或空格分隔）").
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
				s.Gap(10),
			).Children(func() {
				// Primary actions on the left.
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.PrimaryButton(func() string {
						if a.Parsing.Get() {
							return "解析中…"
						}
						return "解析链接"
					}).Disabled(func() bool {
						return a.Parsing.Get() || strings.TrimSpace(a.InputText.Get()) == ""
					}).OnClick(a.ParseInput)

					ui.Button("剪贴板粘贴").OnClick(a.PasteFromClipboard)
					ui.Button("清空").Disabled(func() bool {
						return a.InputText.Get() == ""
					}).OnClick(a.ClearInput)

					ui.Show(a.Parsing, func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Spinner().Label("正在解析推文")
							ui.Text(a.ParseProgress).Style(styleCompactLabel)
						})
					})
				})

				// Global defaults & extraction switches on the right.
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(10)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text("默认清晰度").Style(styleCompactLabel)
						ui.Select(a.DefaultQuality, []string{QualityBest, Quality1080p, Quality720p, Quality480p}).
							Label("默认清晰度")
					})

					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text("GIF 格式").Style(styleCompactLabel)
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

					ui.Select(a.Concurrency, []string{Conc1, Conc2, Conc3, Conc5}).
						Label("并发下载数")
				})
			})
		})
	})
}

func (a *App) parsedPane() {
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
		// Pane header.
		ui.Row().Style(stylePaneHeader).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("已解析媒体").Style(stylePaneTitle)
				ui.Badge(func() string {
					return fmt.Sprintf("%d", visibleMediaCount.Get())
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Segmented(a.MediaFilter, "全部", "视频", "GIF", "图片")
				ui.PrimaryButton("全部下载").Disabled(func() bool {
					return visibleMediaCount.Get() == 0
				}).OnClick(a.EnqueueAllVisible)
				ui.Button("清空列表").Disabled(func() bool {
					return !hasParsedContent.Get()
				}).OnClick(a.ClearParsed)
			})
		})

		// Scrollable parsed items list.
		ui.Show(hasParsedContent, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
					// Failure banners, if any.
					ui.For(a.ParseFailures, func(f ParseFailure) string { return f.ID }, func(f ParseFailure) {
						a.parseFailureCard(f)
					})

					// Parsed tweet cards.
					ui.For(a.Tweets, func(e *ParsedTweetEntry) string { return e.Key }, func(e *ParsedTweetEntry) {
						a.tweetCard(e)
					})
				})
			})
		}, func() {
			ui.Column().Style(styleEmptyBox).Children(func() {
				ui.Text("等待解析推文链接").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text("在上方粘贴一条或多条 X / Twitter 链接，点击「解析链接」或按 Cmd/Ctrl + Enter").
					Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
				ui.Text("自动提取原画多分辨率视频、GIF 动图、高清图片以及引用推文中的媒体").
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

func (a *App) tweetCard(entry *ParsedTweetEntry) {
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
			// Tweet header: author, handle, source badge, remove button.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.Shrink(1)).Children(func() {
					ui.Text(authorTitle).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(1))
					if handle != "" {
						ui.Text(handle).Style(styleMetaText, s.MaxLines(1))
					}
					if tw.Source != "" {
						ui.Text(tw.Source).Style(stylePill, s.Background(colorMutedBg), s.TextColor(colorMutedFg))
					}
				})

				ui.Button("移除").OnClick(func() { a.RemoveTweet(entry.Key) })
			})

			if tw.Text != "" {
				ui.Text(tw.Text).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
			}

			// Media items inside this tweet.
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for _, row := range entry.Rows {
					a.mediaItemRow(row)
				}
			})
		})
	})
}

func (a *App) mediaItemRow(row *MediaRow) {
	ui.Show(func() bool { return a.MediaRowVisible(row) }, func() {
		m := row.Item
		ui.Row().Style(styleMediaRow).Children(func() {
			// Thumbnail preview box.
			ui.Box().Style(styleThumbBox).Children(func() {
				ui.Show(func() bool { return row.Thumb.Get() != nil }, func() {
					ui.Image(row.Thumb).Fit(ui.Cover).Style(s.Width(96), s.Height(62))
				}, func() {
					ui.Text(m.Type.DisplayLabel()).Style(styleMetaText)
				})
			})

			// Metadata & per-item quality / GIF format picker.
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(6)).Children(func() {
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

				// Controls row: variant picker for videos, .gif/.mp4 toggle for GIFs, label for photos.
				ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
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
				})
			})

			// Per-item action buttons.
			ui.Column().Style(s.Gap(5), s.Shrink(0), s.Align(s.End)).Children(func() {
				ui.PrimaryButton("下载").OnClick(func() { a.EnqueueMedia(row) })
				ui.Button("复制直链").OnClick(func() { a.CopyMediaURL(row) })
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
		// Queue header.
		ui.Row().Style(stylePaneHeader).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("下载队列").Style(stylePaneTitle)
				ui.Badge(func() string {
					return fmt.Sprintf("%d 进行 / %d 完成", activeCount.Get(), doneCount.Get())
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Button("全部取消").Disabled(func() bool {
					return activeCount.Get() == 0
				}).OnClick(a.CancelAllJobs)
				ui.Button("清除已完成").Disabled(func() bool {
					return !hasFinished.Get()
				}).OnClick(a.ClearFinishedJobs)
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
				ui.Text("下载队列为空").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text("解析链接后点击「下载」或「全部下载」，此处将实时显示并发进度与速率").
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
		// Row top: filename + status pill.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(row.Filename).
				Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.Grow(1), s.Shrink(1), s.MaxLines(1)).
				Tooltip(row.FilePath)

			ui.Text(func() string {
				return row.Status.Get().DisplayLabel()
			}).Style(stylePill, s.Dynamic(func() s.Attr {
				bg, fg := statusColors(row.Status.Get())
				return s.Of(s.Background(bg), s.TextColor(fg))
			}), s.Shrink(0))
		})

		// Progress bar.
		ui.ProgressBar(row.Progress).Style(
			s.Width(s.Fill),
			s.Height(6),
			s.Dynamic(func() s.Attr {
				switch row.Status.Get() {
				case downloader.StatusDone:
					return s.TextColor(s.Palette.Success)
				case downloader.StatusFailed:
					return s.TextColor(s.Palette.Danger)
				case downloader.StatusConverting:
					return s.TextColor(colorGIFFg)
				default:
					return s.TextColor(s.Palette.Accent)
				}
			}),
		)

		// Row bottom: progress/error details + contextual actions.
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
						ui.Button("定位").OnClick(func() { a.RevealDownloadedFile(row) })
						ui.Button("打开").OnClick(func() { a.OpenDownloadedFile(row) })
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
		ui.Text("快捷键：Cmd/Ctrl + Enter 解析 · 解析链路：FxTwitter → vxTwitter → Syndication").
			Style(styleMetaText)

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
	case downloader.StatusConverting:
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
