package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	topBarHeight  = 46
	sidebarWidth  = 240
	contentWidth  = 736
	reviewWidth   = 520
	bubbleWidth   = 516
	composerInset = 13
	projectIndent = 33
)

var (
	colCanvas   = s.Hex("#171819")
	colSidebar  = s.Hex("#1D1E1E")
	colBorder   = s.Hex("#262728")
	colSelected = s.Hex("#303030")
	colHover    = s.Hex("#282929")
	colBubble   = s.Hex("#2D2F2E")
	colReply    = s.Hex("#242525")
	colQuestion = s.Hex("#2D2E2F")
	colComposer = s.Hex("#353637")
	colStrip    = s.Hex("#272829")
	colOutline  = s.Hex("#414243")
	colPopover  = s.Hex("#2A2B2C")

	colText      = s.Hex("#F2F2F2")
	colSecondary = s.Hex("#D2D2D2")
	colMuted     = s.Hex("#8E8F90")
	colFaint     = s.Hex("#6A6B6C")

	colOrange = s.Hex("#D9540C")
	colBlue   = s.Hex("#0485FF")
	colBadge  = s.Hex("#1F3B57")
	colLink   = s.Hex("#3E9BF5")
	colGreen  = s.Hex("#40C977")
	colRed    = s.Hex("#FA5B52")
)

func appTheme() *ui.Theme {
	t := *ui.DarkTheme()
	t.Dark = true
	t.Background = colCanvas
	t.Surface = colPopover
	t.SurfaceHover = colHover
	t.SurfacePressed = colSelected
	t.Border = colBorder
	t.BorderStrong = colOutline
	t.Text = colText
	t.TextMuted = colMuted
	t.Accent = colBlue
	t.Focus = colOutline
	t.Scrollbar = s.RGBA(255, 255, 255, 0.16)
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
		CodeBlockBackground: s.Hex("#1E1F20"), CodeBlockBorder: colBorder,
		Code: colText, CodeBackground: s.Hex("#2C2D2E"), InlineCodeMargin: 0.3, InlineCodePadding: 0.2, TableBorder: colBorder, Rule: colBorder,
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
	styleRow = s.Of(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(9), s.Align(s.Center), s.Radius(10), s.NoShrink(true),
		s.TextColor(colSecondary), s.Cursor(s.CursorPointer), s.Hover(s.Background(colHover)),
	)
	styleRowSelected = s.Of(s.Background(colSelected), s.TextColor(colText), s.Hover(s.Background(colSelected)))
	styleRowText     = s.Of(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	stylePopover     = s.Of(
		s.Background(colPopover), s.BorderWidth(1), s.BorderColor(colOutline), s.Radius(14), s.Padding(6), s.Gap(1),
		s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: s.RGBA(0, 0, 0, 0.45)}),
	)
	styleMenuItem = s.Of(
		s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Radius(9),
		s.TextColor(colSecondary), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOutline), s.TextColor(colText)),
	)
	stylePill = s.Of(
		s.Align(s.Center), s.Gap(5), s.Height(28), s.Padding(0, 8), s.Radius(9), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colOutline)),
	)
)

func square(size float32) s.Attr {
	return s.Of(s.Width(size), s.Height(size), s.NoShrink(true))
}
