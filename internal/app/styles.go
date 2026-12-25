package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// m3NavIndicatorMatch pairs the sliding Material 3 bottom navigation active pill across destinations.
type m3NavIndicatorMatch struct{}

// GPU-accelerated spring transitions shared across the entire UI.
var (
	trMicro = &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.1}},
	}
	trCard = &ui.Transition{
		Animation: ui.Snappy,
		Position:  true,
	}
	trBouncy = &ui.Transition{
		Animation: ui.Bouncy,
	}
	trModal = &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.14}},
	}

	// Material Design 3 mobile expressive spring choreography.
	trM3Press = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{Duration: 190 * time.Millisecond, Bounce: 0.18},
			Oklab:  true,
		},
	}
	trM3Pop = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.30},
			Oklab:  true,
		},
	}
	trM3NavPill = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.22},
			Oklab:  true,
		},
		Match: m3NavIndicatorMatch{},
	}
	trM3Screen = &ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.05}},
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
	trM3Card = &ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.12}, Oklab: true},
		Position:     true,
		ExitDuration: 150 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
	trM3Bar = &ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.10}},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)

// yuruiInkLightTheme and yuruiInkDarkTheme configure MyGo's native controls
// (inputs, selects, segmented pills, switches, scrollbars, toasts, and focus rings)
// with Yurui's Monochrome Ink warm paper/obsidian palette and soft 10px radii.
func yuruiInkLightTheme() *ui.Theme {
	t := *ui.LightTheme()
	t.Dark = false
	t.Background = s.Hex("#F7F6F3")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#E6E3DC")
	t.SurfacePressed = s.Hex("#DDD9D0")
	t.Border = s.RGBA(28, 27, 24, 0.12)
	t.BorderStrong = s.RGBA(28, 27, 24, 0.22)
	t.Text = s.Hex("#1C1B18")
	t.TextMuted = s.Hex("#636058")
	t.Accent = s.Hex("#1C1B18")
	t.AccentHover = s.Hex("#2E2C28")
	t.AccentPressed = s.Hex("#3E3B36")
	t.AccentText = s.Hex("#F7F6F3")
	t.InactiveAccent = s.Hex("#78756E")
	t.Danger = s.Hex("#C9372C")
	t.Warning = s.Hex("#B86E00")
	t.Success = s.Hex("#1F883D")
	t.Focus = s.RGBA(28, 27, 24, 0.42)
	t.Selection = s.RGBA(28, 27, 24, 0.18)
	t.Inverse = s.Hex("#1C1B18")
	t.InverseText = s.Hex("#F7F6F3")
	t.Radius = 10
	return &t
}

func yuruiInkDarkTheme() *ui.Theme {
	t := *ui.DarkTheme()
	t.Dark = true
	t.Background = s.Hex("#141413")
	t.Surface = s.Hex("#1C1C1A")
	t.SurfaceHover = s.Hex("#2B2B28")
	t.SurfacePressed = s.Hex("#32322E")
	t.Border = s.RGBA(255, 255, 255, 0.10)
	t.BorderStrong = s.RGBA(255, 255, 255, 0.20)
	t.Text = s.Hex("#F2F1ED")
	t.TextMuted = s.Hex("#A6A49D")
	t.Accent = s.Hex("#F2F1ED")
	t.AccentHover = s.Hex("#E2E0DA")
	t.AccentPressed = s.Hex("#D1CFC7")
	t.AccentText = s.Hex("#141413")
	t.InactiveAccent = s.Hex("#9B9991")
	t.Danger = s.Hex("#CF3B33")
	t.Warning = s.Hex("#E3A23B")
	t.Success = s.Hex("#3FB950")
	t.Focus = s.RGBA(242, 241, 237, 0.45)
	t.Selection = s.RGBA(242, 241, 237, 0.24)
	t.Inverse = s.Hex("#F2F1ED")
	t.InverseText = s.Hex("#141413")
	t.Radius = 10
	return &t
}

// Yurui Monochrome Ink adaptive light & dark surface tokens.
var (
	colorCanvas       = s.LightDark(s.Hex("#F7F6F3"), s.Hex("#141413"))
	colorTitleBar     = s.LightDark(s.Hex("#FDFCFA"), s.Hex("#1C1C1A"))
	colorCard         = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1C1C1A"))
	colorCard2        = s.LightDark(s.Hex("#EFEDE8"), s.Hex("#232320"))
	colorCardHover    = s.LightDark(s.Hex("#E6E3DC"), s.Hex("#2B2B28"))
	colorSubtle       = s.LightDark(s.Hex("#EFEDE8"), s.Hex("#232320"))
	colorBorder       = s.LightDark(s.RGBA(28, 27, 24, 0.09), s.RGBA(255, 255, 255, 0.08))
	colorBorderStrong = s.LightDark(s.RGBA(28, 27, 24, 0.16), s.RGBA(255, 255, 255, 0.16))

	colorBrandBg      = s.LightDark(s.Hex("#1C1B18"), s.Hex("#F2F1ED"))
	colorBrandBgHover = s.LightDark(s.Hex("#2E2C28"), s.Hex("#E2E0DA"))
	colorOnBrand      = s.LightDark(s.Hex("#F7F6F3"), s.Hex("#141413"))
	colorBrandSoft    = s.LightDark(s.Hex("#EAE7E0"), s.Hex("#2B2B28"))
	colorBrandFg      = s.LightDark(s.Hex("#1C1B18"), s.Hex("#F2F1ED"))
	colorAccentBorder = s.LightDark(s.RGBA(28, 27, 24, 0.20), s.RGBA(255, 255, 255, 0.22))

	colorVideoBg = s.LightDark(s.Hex("#EAE7E0"), s.Hex("#2B2B28"))
	colorVideoFg = s.LightDark(s.Hex("#1C1B18"), s.Hex("#F2F1ED"))

	colorGIFBg = s.LightDark(s.Hex("#F1ECE8"), s.Hex("#2A2520"))
	colorGIFFg = s.LightDark(s.Hex("#6C4A3A"), s.Hex("#E3A23B"))

	colorPhotoBg = s.LightDark(s.Hex("#E5F2EE"), s.Hex("#162A26"))
	colorPhotoFg = s.LightDark(s.Hex("#1E6B5C"), s.Hex("#5EEAD4"))

	colorQuoteBg = s.LightDark(s.Hex("#FBF3E0"), s.Hex("#332712"))
	colorQuoteFg = s.LightDark(s.Hex("#9A5B00"), s.Hex("#E3A23B"))

	colorOkBg     = s.LightDark(s.Hex("#E6F4EA"), s.Hex("#16291D"))
	colorOkFg     = s.LightDark(s.Hex("#1F883D"), s.Hex("#3FB950"))
	colorOkBorder = s.LightDark(s.RGBA(31, 136, 61, 0.24), s.RGBA(63, 185, 80, 0.28))
	colorOnOk     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0B1F11"))

	colorWarnBg = s.LightDark(s.Hex("#FBF3E0"), s.Hex("#332712"))
	colorWarnFg = s.LightDark(s.Hex("#B86E00"), s.Hex("#E3A23B"))

	colorErrBg = s.LightDark(s.Hex("#FCEBE9"), s.Hex("#361716"))
	colorErrFg = s.LightDark(s.Hex("#C9372C"), s.Hex("#F47067"))

	colorMutedBg = s.LightDark(s.Hex("#EFEDE8"), s.Hex("#232320"))
	colorMutedFg = s.LightDark(s.Hex("#636058"), s.Hex("#A6A49D"))

	colorCloseHoverBg = s.Hex("#E81123")
	colorWhite        = s.Hex("#FFFFFF")
	colorScrim        = s.RGBA(20, 20, 19, 0.72)

	shadowSoft  = s.BoxShadow{X: 0, Y: 2, Blur: 10, Spread: -2, Color: s.LightDark(s.RGBA(28, 27, 24, 0.06), s.RGBA(0, 0, 0, 0.34))}
	shadowPill  = s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.LightDark(s.RGBA(28, 27, 24, 0.09), s.RGBA(0, 0, 0, 0.38))}
	shadowBrand = s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: -1, Color: s.LightDark(s.RGBA(28, 27, 24, 0.18), s.RGBA(0, 0, 0, 0.42))}
	shadowLift  = s.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: -4, Color: s.LightDark(s.RGBA(28, 27, 24, 0.12), s.RGBA(0, 0, 0, 0.50))}
	shadowDial  = s.BoxShadow{X: 0, Y: 20, Blur: 48, Spread: -8, Color: s.RGBA(0, 0, 0, 0.52)}
)

// Reusable style bundles with built-in transitions and hover/press micro-interactions.
var (
	styleRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colorCanvas),
	)

	// Custom frameless desktop title bar (50px tall, warm Yurui Ink surface).
	styleTitleBar = s.Of(
		s.Width(s.Fill),
		s.Height(50),
		s.Padding(0, 10, 0, 14),
		s.Background(colorTitleBar),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Gap(10),
	)

	styleCompactHeader = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Background(colorTitleBar),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
	)

	styleBrandBadge = s.Of(
		s.Width(28),
		s.Height(28),
		s.Radius(10),
		s.Background(colorBrandBg),
		s.TextColor(colorOnBrand),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Shadow(shadowBrand),
	)

	styleWinBtn = s.Of(
		s.Width(36),
		s.Height(30),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.TextColor(s.Palette.TextMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorSubtle), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Scale(0.92)),
		ui.Animate(trMicro),
	)

	styleWinCloseBtn = s.Of(
		s.Width(36),
		s.Height(30),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.TextColor(s.Palette.TextMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorCloseHoverBg), s.TextColor(colorWhite)),
		s.Pressed(s.Scale(0.92)),
		ui.Animate(trMicro),
	)

	styleIconBtn = s.Of(
		s.Height(30),
		s.Padding(0, 10),
		s.Radius(10),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Background(colorSubtle),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.TextMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorCardHover), s.BorderColor(colorBorderStrong), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Scale(0.96)),
		ui.Animate(trMicro),
	)

	// Segmented warm-muted navigation container matching Yurui Ink desktop titlebar.
	styleNavGroup = s.Of(
		s.Padding(3),
		s.Radius(10),
		s.Background(colorSubtle),
		s.Align(s.Center),
		s.Gap(2),
		s.Shrink(0),
	)

	styleNavPill = s.Of(
		s.Height(28),
		s.Padding(0, 12),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(colorCardHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Scale(0.96)),
		ui.Animate(trMicro),
	)

	styleNavPillActive = s.Of(
		s.Background(colorCard),
		s.TextColor(s.Palette.Text),
		s.Shadow(shadowPill),
		s.Hover(s.Background(colorCard), s.TextColor(s.Palette.Text)),
	)

	styleChipBtn = s.Of(
		s.Padding(4, 10),
		s.Radius(999),
		s.Background(colorSubtle),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.TextMuted),
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorCardHover), s.BorderColor(colorBorderStrong), s.TextColor(s.Palette.Text), s.Y(-1)),
		s.Pressed(s.Scale(0.95)),
		ui.Animate(trMicro),
	)

	styleActionPrimary = s.Of(
		s.Height(34),
		s.Padding(0, 15),
		s.Radius(10),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Background(colorBrandBg),
		s.TextColor(colorOnBrand),
		s.FontSize(12),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorBrandBgHover), s.Y(-1), s.Shadow(shadowBrand)),
		s.Pressed(s.Scale(0.96)),
		s.Disabled(s.Opacity(0.45)),
		ui.Animate(trMicro),
	)

	styleActionGhost = s.Of(
		s.Height(34),
		s.Padding(0, 12),
		s.Radius(10),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Background(colorSubtle),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.Text),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorCardHover), s.BorderColor(colorBorderStrong)),
		s.Pressed(s.Scale(0.96)),
		s.Disabled(s.Opacity(0.45)),
		ui.Animate(trMicro),
	)

	styleInputSection = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 16, 10, 16),
	)

	styleCompactInputSection = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12, 8, 12),
	)

	styleCard = s.Of(
		s.Width(s.Fill),
		s.Padding(14, 16),
		s.Radius(14),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Gap(10),
	)

	stylePaneCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Radius(14),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Overflow(s.Clip),
	)

	stylePaneHeader = s.Of(
		s.Width(s.Fill),
		s.Padding(11, 14),
		s.Background(colorTitleBar),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Wrap(true),
		s.Gap(8),
	)

	stylePaneTitle = s.Of(
		s.FontSize(13),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.Text),
	)

	styleTweetCard = s.Of(
		s.Width(s.Fill),
		s.Padding(12),
		s.Radius(12),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(10),
		s.Enter(s.Opacity(0), s.Y(10)),
		s.Exit(s.Opacity(0), s.Y(-6)),
		ui.Animate(trCard),
	)

	styleMediaRow = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(12),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Gap(11),
		s.Hover(s.BorderColor(colorBorderStrong), s.Y(-1), s.Shadow(shadowLift)),
		s.Enter(s.Opacity(0), s.Y(8)),
		ui.Animate(trCard),
	)

	styleAccountMediaCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Padding(10),
		s.Radius(14),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Hover(s.BorderColor(colorBorderStrong), s.Background(colorCardHover)),
	)

	styleThumbBox = s.Of(
		s.Width(108),
		s.Height(66),
		s.Shrink(0),
		s.Radius(10),
		s.Background(colorSubtle),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
	)

	stylePlayOverlay = s.Of(
		s.Width(30),
		s.Height(30),
		s.Radius(999),
		s.Background(colorScrim),
		s.TextColor(colorWhite),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.GroupHover(s.Scale(1.14), s.Background(colorBrandBg), s.TextColor(colorOnBrand)),
		ui.Animate(trBouncy),
	)

	styleQueueRow = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Radius(12),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(7),
		s.Hover(s.BorderColor(colorBorderStrong)),
		s.Enter(s.Opacity(0), s.Y(8)),
		s.Exit(s.Opacity(0), s.Y(-6)),
		ui.Animate(trCard),
	)

	styleErrorCard = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(12),
		s.Background(colorErrBg),
		s.BorderWidth(1),
		s.BorderColor(colorErrFg),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Enter(s.Opacity(0), s.Y(6)),
		ui.Animate(trMicro),
	)

	styleDialogPanel = s.Of(
		s.Width(540),
		s.MaxWidth(s.Percent(92)),
		s.Padding(18, 20),
		s.Radius(16),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorderStrong),
		s.Shadow(shadowDial),
		s.Gap(14),
		s.Enter(s.Opacity(0), s.Scale(0.95), s.Y(8)),
		ui.Animate(trModal),
	)

	stylePreviewPanel = s.Of(
		s.Width(760),
		s.MaxWidth(s.Percent(94)),
		s.Padding(16, 18),
		s.Radius(16),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorderStrong),
		s.Shadow(shadowDial),
		s.Gap(12),
		s.Enter(s.Opacity(0), s.Scale(0.95), s.Y(10)),
		ui.Animate(trModal),
	)

	styleDialogSection = s.Of(
		s.Width(s.Fill),
		s.Padding(12),
		s.Radius(12),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(8),
	)

	stylePill = s.Of(
		s.Padding(2, 8),
		s.Radius(999),
		s.FontSize(11),
		s.FontWeight(s.Semibold),
	)

	styleMetaText = s.Of(
		s.FontSize(11),
		s.TextColor(s.Palette.TextMuted),
	)

	styleCompactLabel = s.Of(
		s.FontSize(12),
		s.TextColor(s.Palette.TextMuted),
	)

	styleEmptyBox = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Padding(28, 20),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(8),
	)

	styleFooter = s.Of(
		s.Width(s.Fill),
		s.Padding(7, 16),
		s.Background(colorTitleBar),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	)

	// Material Design 3 (M3) Android mobile tokens: 48dp touch targets, Yurui Ink tonal surfaces, tactile springs.
	styleM3TopBar = s.Of(
		s.Width(s.Fill),
		s.Position(s.Relative),
		s.Background(colorTitleBar),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Shrink(0),
	)

	styleM3BottomBar = s.Of(
		s.Width(s.Fill),
		s.Position(s.Relative),
		s.Background(colorTitleBar),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colorBorder),
		s.Shrink(0),
	)

	styleM3Card = s.Of(
		s.Width(s.Fill),
		s.Padding(16),
		s.Radius(20),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Gap(12),
		s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.98)),
		s.Exit(s.Opacity(0), s.Y(-8), s.Scale(0.97)),
		ui.Animate(trM3Card),
	)

	styleM3TonalCard = s.Of(
		s.Width(s.Fill),
		s.Padding(16),
		s.Radius(18),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(10),
		s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.98)),
		ui.Animate(trM3Card),
	)

	styleM3SearchBar = s.Of(
		s.Width(s.Fill),
		s.MinHeight(50),
		s.Padding(4, 6, 4, 14),
		s.Radius(25),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Align(s.Center),
		s.Gap(8),
		ui.Animate(trM3Press),
	)

	styleM3IconBtn48 = s.Of(
		s.Width(48),
		s.Height(48),
		s.Radius(24),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.TextColor(s.Palette.Text),
		s.Cursor(s.CursorPointer),
		s.Pressed(s.Scale(0.90), s.Background(colorSubtle)),
		ui.Animate(trM3Press),
	)

	styleM3FilledBtn = s.Of(
		s.MinHeight(48),
		s.Padding(0, 20),
		s.Radius(24),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(8),
		s.Background(colorBrandBg),
		s.TextColor(colorOnBrand),
		s.FontSize(14),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		s.Shadow(shadowBrand),
		s.Pressed(s.Scale(0.95), s.Background(colorBrandBgHover)),
		s.Disabled(s.Opacity(0.42)),
		ui.Animate(trM3Press),
	)

	styleM3TonalBtn = s.Of(
		s.MinHeight(44),
		s.Padding(0, 16),
		s.Radius(22),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Background(colorBrandSoft),
		s.TextColor(colorBrandFg),
		s.FontSize(13),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		s.Pressed(s.Scale(0.94)),
		s.Disabled(s.Opacity(0.42)),
		ui.Animate(trM3Press),
	)

	styleM3OutlinedBtn = s.Of(
		s.MinHeight(44),
		s.Padding(0, 16),
		s.Radius(22),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorderStrong),
		s.TextColor(s.Palette.Text),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Pressed(s.Scale(0.94), s.Background(colorSubtle)),
		s.Disabled(s.Opacity(0.42)),
		ui.Animate(trM3Press),
	)

	styleM3FilterChip = s.Of(
		s.MinHeight(36),
		s.Padding(0, 14),
		s.Radius(10),
		s.Position(s.Relative),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.TextMuted),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Pressed(s.Scale(0.93)),
		ui.Animate(trM3Press),
	)

	styleM3FilterChipActive = s.Of(
		s.Background(colorBrandSoft),
		s.BorderColor(colorAccentBorder),
		s.TextColor(colorBrandFg),
		s.FontWeight(s.Semibold),
	)

	styleM3AccountMediaCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Padding(8),
		s.Radius(16),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Justify(s.SpaceBetween),
		s.Gap(6),
		ui.Animate(trM3Press),
	)

	styleM3QueueCard = s.Of(
		s.Width(s.Fill),
		s.Padding(14),
		s.Radius(16),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(10),
		s.Enter(s.Opacity(0), s.Y(16), s.Scale(0.97)),
		s.Exit(s.Opacity(0), s.X(36)),
		ui.Animate(trM3Card),
	)
)
