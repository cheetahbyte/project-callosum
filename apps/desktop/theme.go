package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	topBarHeight  = 46
	sidebarWidth  = 240
	contentWidth  = 737
	reviewWidth   = 520
	minChatWidth  = 410
	bubbleWidth   = 516
	composerInset = 13
	projectIndent = 32
	canvasRadius  = 12
)

var (
	colCanvas   = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#171819"))
	colSidebar  = s.LightDark(s.Hex("#FAFAFA"), s.Hex("#1D1E1E"))
	colBorder   = s.LightDark(s.Hex("#E7E7E7"), s.Hex("#262728"))
	colSelected = s.LightDark(s.Hex("#E4E4E6"), s.Hex("#303030"))
	colHover    = s.LightDark(s.Hex("#EDEDEF"), s.Hex("#282929"))
	colBubble   = s.LightDark(s.Hex("#F1F1F2"), s.Hex("#2D2F2E"))
	colReply    = s.LightDark(s.Hex("#F1F1F2"), s.Hex("#242525"))
	colQuestion = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#2D2E2F"))
	colComposer = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#353637"))
	colEdge     = s.LightDark(s.Hex("#E6E6E6"), s.Hex("#414243"))
	colControl  = s.LightDark(s.Hex("#F2F2F2"), s.Hex("#414243"))
	colStrip    = s.LightDark(s.Hex("#F3F3F3"), s.Hex("#272829"))
	colOutline  = s.LightDark(s.Hex("#D9D9DC"), s.Hex("#414243"))
	colPalette  = s.LightDark(s.Hex("#F2F3F3"), s.Hex("#2A2B2C"))
	colPopover  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#2A2B2C"))

	colText      = s.LightDark(s.Hex("#0D0D0D"), s.Hex("#F2F2F2"))
	colSecondary = s.LightDark(s.Hex("#3C3C3D"), s.Hex("#D2D2D2"))
	colMuted     = s.LightDark(s.Hex("#818182"), s.Hex("#8E8F90"))
	colFaint     = s.LightDark(s.Hex("#98999C"), s.Hex("#6A6B6C"))

	colOrange = s.LightDark(s.Hex("#C2410C"), s.Hex("#D9540C"))
	// Over the material of the sidebar, a tint keeps text readable.
	colGlass        = s.LightDark(s.RGBA(250, 250, 250, 0.82), s.RGBA(24, 25, 25, 0.66))
	colPanel        = s.LightDark(s.RGBA(255, 255, 255, 0.5), s.RGBA(24, 25, 25, 0.66))
	colRaised       = s.LightDark(s.RGBA(255, 255, 255, 0.55), s.RGBA(255, 255, 255, 0.09))
	colPill         = s.LightDark(s.RGBA(250, 252, 253, 0.86), s.RGBA(66, 68, 69, 0.86))
	colRim          = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.15))
	colOver         = s.LightDark(s.RGBA(0, 0, 0, 0.03), s.RGBA(255, 255, 255, 0.055))
	colPressed      = s.LightDark(s.RGBA(0, 0, 0, 0.052), s.RGBA(255, 255, 255, 0.10))
	colDisabled     = s.LightDark(s.Hex("#C9CACC"), s.Hex("#7C7D7E"))
	colDisabledText = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#3A3B3C"))
	colCodeBlock    = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#1E1F20"))
	colCodeSpan     = s.LightDark(s.Hex("#EDEDEF"), s.Hex("#2C2D2E"))
	colShadow       = s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.45))

	colComposerShadow = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(0, 0, 0, 0))

	colBlue        = s.Hex("#0485FF")
	colPlaceholder = s.LightDark(s.Hex("#C3C3C3"), s.Hex("#8E8F90"))
	colUnread      = s.LightDark(s.Hex("#2B69C8"), s.Hex("#3E9BF5"))
	colActive      = s.LightDark(s.Hex("#1E4F96"), s.Hex("#3E9BF5"))
	colBadge       = s.LightDark(s.Hex("#E1EBFB"), s.Hex("#1F3B57"))
	colLink        = s.LightDark(s.Hex("#0A66C2"), s.Hex("#3E9BF5"))
	colGreen       = s.LightDark(s.Hex("#15803D"), s.Hex("#40C977"))
	colRed         = s.LightDark(s.Hex("#D12D24"), s.Hex("#FA5B52"))
)

func appTheme(dark bool) *ui.Theme {
	t, side := *ui.LightTheme(), func(c s.Color) s.Color {
		light, _, _ := c.Pair()
		return light
	}
	if dark {
		t, side = *ui.DarkTheme(), func(c s.Color) s.Color {
			_, dark, _ := c.Pair()
			return dark
		}
	}
	t.Background = side(colCanvas)
	t.Surface = side(colPopover)
	t.SurfaceHover = side(colHover)
	t.SurfacePressed = side(colSelected)
	t.Border = side(colBorder)
	t.BorderStrong = side(colOutline)
	t.Text = side(colText)
	t.TextMuted = side(colMuted)
	t.Accent = colBlue
	t.Focus = side(colOutline)
	t.Scrollbar = side(s.LightDark(s.RGBA(0, 0, 0, 0.2), s.RGBA(255, 255, 255, 0.16)))
	t.Radius = 10
	t.FontSize = 14
	return &t
}

func markdownOptions() *markdown.Options {
	heading := func(size float32) markdown.HeadingStyle {
		return markdown.HeadingStyle{Size: size, Weight: s.Semibold}
	}
	return &markdown.Options{Theme: &markdown.Theme{
		FontSize: 14, LineHeight: 1.38, Text: colText, Muted: colMuted, Link: colLink, Strong: colText,
		Headings:            [6]markdown.HeadingStyle{heading(1.4), heading(1.25), heading(1.14), heading(1), heading(1), heading(1)},
		CodeBlockBackground: colCodeBlock, CodeBlockBorder: colBorder,
		Code: colText, CodeBackground: colCodeSpan, InlineCodeMargin: 0.3, InlineCodePadding: 0.2, TableBorder: colBorder, Rule: colBorder,
	}}
}

// messengerMarkdown is for bubbles: tighter lines, and links that stand out by
// their underline rather than by a color.
func messengerMarkdown() *markdown.Options {
	opts := markdownOptions()
	theme := *opts.Theme
	theme.LineHeight, theme.Link, theme.LinkUnderline = 1.2, colText, true
	theme.CodeBackground, theme.TableBorder, theme.Rule = colOutline, colOutline, colOutline
	theme.Muted, theme.ItemSpacing = colSecondary, 0.1
	opts.Theme = &theme
	return opts
}

var (
	styleReply      = s.Of(s.AlignSelf(s.Start), s.MaxWidth(replyWidth), s.Padding(9, 16), s.Radius(18), s.Background(colReply))
	styleIconButton = s.Of(
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.NoShrink(true),
		s.TextColor(colMuted), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colHover), s.TextColor(colText)), s.Pressed(s.Background(colSelected)),
	)
	// styleOnGlass is for controls on the system's glass: a lighter pane with a
	// hairline rim. The glass plugin sees only what the window itself draws.
	styleOnGlass = s.Of(s.Background(colRaised), s.BorderWidth(1), s.BorderColor(colRim), s.Hover(s.Background(colRaised)))
	styleRow     = s.Of(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Radius(10), s.NoShrink(true),
		s.TextColor(colSecondary), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver)),
	)
	styleRowSelected = s.Of(s.Background(colPressed), s.TextColor(colText), s.Hover(s.Background(colPressed)))
	styleRowText     = s.Of(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	stylePopover     = s.Of(
		s.Background(colPopover), s.BorderWidth(1), s.BorderColor(colEdge), s.Radius(14), s.Padding(6), s.Gap(1),
		s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: colShadow}),
	)
	styleMenuItem = s.Of(
		s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Radius(9),
		s.TextColor(colSecondary), s.Cursor(s.CursorPointer), s.Hover(s.Background(colControl), s.TextColor(colText)),
	)
	// styleField hides the hint of a field that has the focus, or its cursor
	// would stand in the first letter.
	styleField = s.Focused(s.PlaceholderColor(s.Transparent))
	stylePill  = s.Of(
		s.Align(s.Center), s.Gap(5), s.Height(28), s.Padding(0, 8), s.Radius(9), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colControl)),
	)
)

func square(size float32) s.Attr {
	return s.Of(s.Width(size), s.Height(size), s.NoShrink(true))
}
