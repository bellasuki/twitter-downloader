package app

import (
	s "github.com/egoist/mygo/style"
)

// Semantic adaptive colors that follow light and dark desktop/mobile appearances cleanly.
var (
	colorCanvas = s.LightDark(s.Hex("#F5F7FA"), s.Hex("#0F1218"))
	colorCard   = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#171C24"))
	colorCard2  = s.LightDark(s.Hex("#F8FAFC"), s.Hex("#1E2430"))
	colorSubtle = s.LightDark(s.Hex("#EEF2F7"), s.Hex("#232B38"))
	colorBorder = s.LightDark(s.Hex("#E2E8F0"), s.Hex("#2A3342"))

	// Media type & status pill colors (background + text).
	colorVideoBg = s.LightDark(s.Hex("#E0F2FE"), s.Hex("#0C2D48"))
	colorVideoFg = s.LightDark(s.Hex("#0369A1"), s.Hex("#7DD3FC"))

	colorGIFBg = s.LightDark(s.Hex("#F3E8FF"), s.Hex("#2E1065"))
	colorGIFFg = s.LightDark(s.Hex("#7E22CE"), s.Hex("#D8B4FE"))

	colorPhotoBg = s.LightDark(s.Hex("#CCFBF1"), s.Hex("#113A38"))
	colorPhotoFg = s.LightDark(s.Hex("#0F766E"), s.Hex("#5EEAD4"))

	colorQuoteBg = s.LightDark(s.Hex("#FEF3C7"), s.Hex("#3B270C"))
	colorQuoteFg = s.LightDark(s.Hex("#B45309"), s.Hex("#FCD34D"))

	colorOkBg = s.LightDark(s.Hex("#DCFCE7"), s.Hex("#0F3320"))
	colorOkFg = s.LightDark(s.Hex("#15803D"), s.Hex("#86EFAC"))

	colorWarnBg = s.LightDark(s.Hex("#FEF3C7"), s.Hex("#3B270C"))
	colorWarnFg = s.LightDark(s.Hex("#B45309"), s.Hex("#FCD34D"))

	colorErrBg = s.LightDark(s.Hex("#FEE2E2"), s.Hex("#3F1518"))
	colorErrFg = s.LightDark(s.Hex("#B91C1C"), s.Hex("#FCA5A5"))

	colorMutedBg = s.LightDark(s.Hex("#E2E8F0"), s.Hex("#283140"))
	colorMutedFg = s.LightDark(s.Hex("#475569"), s.Hex("#94A3B8"))
)

// Reusable style bundles (allocated once at package init, zero per-frame allocations).
var (
	styleRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colorCanvas),
	)

	styleHeader = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 18),
		s.Background(colorCard),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	)

	styleCompactHeader = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Background(colorCard),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
	)

	styleAppTitle = s.Of(
		s.FontSize(16),
		s.FontWeight(s.Bold),
		s.TextColor(s.Palette.Text),
	)

	styleSubtitle = s.Of(
		s.FontSize(12),
		s.TextColor(s.Palette.TextMuted),
	)

	styleInputSection = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 18, 10, 18),
	)

	styleCompactInputSection = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12, 8, 12),
	)

	styleCard = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(10),
	)

	stylePaneCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Radius(10),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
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
		s.Radius(9),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(10),
	)

	styleMediaRow = s.Of(
		s.Width(s.Fill),
		s.Padding(8, 10),
		s.Radius(8),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Gap(10),
	)

	styleThumbBox = s.Of(
		s.Width(96),
		s.Height(62),
		s.Shrink(0),
		s.Radius(6),
		s.Background(colorSubtle),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
	)

	styleQueueRow = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(8),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(6),
	)

	styleErrorCard = s.Of(
		s.Width(s.Fill),
		s.Padding(8, 12),
		s.Radius(8),
		s.Background(colorErrBg),
		s.BorderWidth(1),
		s.BorderColor(colorErrFg),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
	)

	styleDialogPanel = s.Of(
		s.Width(520),
		s.MaxWidth(s.Percent(92)),
		s.Padding(18, 20),
		s.Radius(12),
		s.Background(colorCard),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(14),
	)

	styleDialogSection = s.Of(
		s.Width(s.Fill),
		s.Padding(12),
		s.Radius(8),
		s.Background(colorCard2),
		s.BorderWidth(1),
		s.BorderColor(colorBorder),
		s.Gap(8),
	)

	stylePill = s.Of(
		s.Padding(2, 7),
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
		s.Padding(7, 18),
		s.Background(colorCard),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colorBorder),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	)
)
