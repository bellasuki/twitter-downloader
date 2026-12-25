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

// Studio-grade adaptive light & dark colors.
var (
	colorCanvas       = s.LightDark(s.Hex("#F2F5FA"), s.Hex("#090C12"))
	colorTitleBar     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0E131D"))
	colorCard         = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#121825"))
	colorCard2        = s.LightDark(s.Hex("#F7F9FC"), s.Hex("#172031"))
	colorCardHover    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1C273B"))
	colorSubtle       = s.LightDark(s.Hex("#EAEFF6"), s.Hex("#1E293D"))
	colorBorder       = s.LightDark(s.Hex("#E1E7F0"), s.Hex("#222E44"))
	colorBorderStrong = s.LightDark(s.Hex("#CBD5E1"), s.Hex("#324464"))

	colorBrandBg      = s.Hex("#1D9BF0")
	colorBrandBgHover = s.Hex("#1A8CD8")
	colorBrandSoft    = s.LightDark(s.Hex("#E6F4FE"), s.Hex("#0D2740"))
	colorBrandFg      = s.LightDark(s.Hex("#0B6EC5"), s.Hex("#58B9FF"))
	colorAccentBorder = s.LightDark(s.Hex("#93C5FD"), s.Hex("#2B5C92"))

	colorVideoBg = s.LightDark(s.Hex("#E0F2FE"), s.Hex("#0B2A44"))
	colorVideoFg = s.LightDark(s.Hex("#0369A1"), s.Hex("#67C5FF"))

	colorGIFBg = s.LightDark(s.Hex("#F3E8FF"), s.Hex("#2A124C"))
	colorGIFFg = s.LightDark(s.Hex("#7E22CE"), s.Hex("#C49BFF"))

	colorPhotoBg = s.LightDark(s.Hex("#CCFBF1"), s.Hex("#0D3332"))
	colorPhotoFg = s.LightDark(s.Hex("#0F766E"), s.Hex("#5EEAD4"))

	colorQuoteBg = s.LightDark(s.Hex("#FEF3C7"), s.Hex("#38250A"))
	colorQuoteFg = s.LightDark(s.Hex("#B45309"), s.Hex("#FCD34D"))

	colorOkBg = s.LightDark(s.Hex("#DCFCE7"), s.Hex("#0D3020"))
	colorOkFg = s.LightDark(s.Hex("#15803D"), s.Hex("#5EEAA0"))

	colorWarnBg = s.LightDark(s.Hex("#FEF3C7"), s.Hex("#38250A"))
	colorWarnFg = s.LightDark(s.Hex("#B45309"), s.Hex("#FCD34D"))

	colorErrBg = s.LightDark(s.Hex("#FEE2E2"), s.Hex("#3B1319"))
	colorErrFg = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))

	colorMutedBg = s.LightDark(s.Hex("#E2E8F0"), s.Hex("#212B3E"))
	colorMutedFg = s.LightDark(s.Hex("#475569"), s.Hex("#94A3B8"))

	colorCloseHoverBg = s.Hex("#E81123")
	colorWhite        = s.Hex("#FFFFFF")
	colorScrim        = s.RGBA(8, 12, 20, 0.72)

	shadowSoft = s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: -2, Color: s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(0, 0, 0, 0.35))}
	shadowLift = s.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: -4, Color: s.LightDark(s.RGBA(29, 155, 240, 0.16), s.RGBA(0, 0, 0, 0.55))}
	shadowDial = s.BoxShadow{X: 0, Y: 20, Blur: 48, Spread: -8, Color: s.RGBA(0, 0, 0, 0.55)}
)

// Reusable style bundles with built-in transitions and hover/press micro-interactions.
var (
	styleRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colorCanvas),
	)

	// Custom frameless desktop title bar (48px tall, zero Win32 native chrome).
	styleTitleBar = s.Of(
		s.Width(s.Fill),
		s.Height(48),
		s.Padding(0, 8, 0, 14),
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
		s.Radius(8),
		s.Background(colorBrandBg),
		s.TextColor(colorWhite),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 10, Color: s.RGBA(29, 155, 240, 0.35)}),
	)

	styleWinBtn = s.Of(
		s.Width(36),
		s.Height(30),
		s.Radius(7),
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
		s.Radius(7),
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
		s.Padding(0, 9),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.TextMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorCardHover), s.BorderColor(colorBorderStrong), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Scale(0.96)),
		ui.Animate(trMicro),
	)

	styleNavPill = s.Of(
		s.Height(30),
		s.Padding(0, 11),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Cursor(s.CursorPointer),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(colorSubtle), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Scale(0.96)),
		ui.Animate(trMicro),
	)

	styleNavPillActive = s.Of(
		s.Background(colorBrandSoft),
		s.TextColor(colorBrandFg),
		s.BorderWidth(1),
		s.BorderColor(colorAccentBorder),
		s.Hover(s.Background(colorBrandSoft), s.TextColor(colorBrandFg)),
	)

	styleChipBtn = s.Of(
		s.Padding(3, 9),
		s.Radius(999),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.TextColor(s.Palette.TextMuted),
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorBrandSoft), s.BorderColor(colorAccentBorder), s.TextColor(colorBrandFg), s.Y(-1)),
		s.Pressed(s.Scale(0.95)),
		ui.Animate(trMicro),
	)

	styleActionPrimary = s.Of(
		s.Height(32),
		s.Padding(0, 14),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Background(colorBrandBg),
		s.TextColor(colorWhite),
		s.FontSize(12),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colorBrandBgHover), s.Y(-1), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 12, Color: s.RGBA(29, 155, 240, 0.35)})),
		s.Pressed(s.Scale(0.96)),
		s.Disabled(s.Opacity(0.45)),
		ui.Animate(trMicro),
	)

	styleActionGhost = s.Of(
		s.Height(32),
		s.Padding(0, 11),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Background(colorCard2),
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
		s.Padding(12, 14),
		s.Radius(12),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Gap(10),
	)

	stylePaneCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Radius(12),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Shadow(shadowSoft),
		s.Overflow(s.Clip),
	)

	stylePaneHeader = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Background(colorCard2),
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
		s.Radius(11),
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
		s.Padding(9, 11),
		s.Radius(10),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Gap(11),
		s.Hover(s.BorderColor(colorAccentBorder), s.Y(-1), s.Shadow(shadowLift)),
		s.Enter(s.Opacity(0), s.Y(8)),
		ui.Animate(trCard),
	)

	styleAccountMediaCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.Padding(10),
		s.Radius(12),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Hover(s.BorderColor(colorAccentBorder), s.Background(colorCardHover)),
	)

	styleThumbBox = s.Of(
		s.Width(108),
		s.Height(66),
		s.Shrink(0),
		s.Radius(8),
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
		s.GroupHover(s.Scale(1.14), s.Background(colorBrandBg)),
		ui.Animate(trBouncy),
	)

	styleQueueRow = s.Of(
		s.Width(s.Fill),
		s.Padding(11, 13),
		s.Radius(10),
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
		s.Padding(9, 12),
		s.Radius(10),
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
		s.Radius(14),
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
		s.Radius(14),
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
		s.Radius(10),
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
		s.Padding(6, 16),
		s.Background(colorTitleBar),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	)

	// Material Design 3 (M3) Android mobile tokens: 48dp touch targets, tonal surfaces, tactile springs.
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
		s.TextColor(colorWhite),
		s.FontSize(14),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		s.Shadow(s.BoxShadow{X: 0, Y: 3, Blur: 10, Spread: -2, Color: s.RGBA(29, 155, 240, 0.34)}),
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
