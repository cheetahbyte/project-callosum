package main

import (
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	replyWidth  = 648
	faceSize    = 56
	headerRoom  = 96 // what the face and name cover at the top of the chat
	datePause   = time.Hour
	composerRow = 44
)

var headerFade = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: colCanvas, At: 0}, {Color: colCanvas.Alpha(0.85), At: 0.45}, {Color: colCanvas.Alpha(0), At: 1}}}

// dateTurns dates the first turn and each that follows a pause.
func dateTurns(turns []*turn, now time.Time) {
	var previous time.Time
	for _, t := range turns {
		label := ""
		if !t.sent.IsZero() {
			if previous.IsZero() || t.sent.Sub(previous) >= datePause {
				label = dateLabel(t.sent, now)
			}
			previous = t.sent
		}
		t.dated.Set(label)
	}
}

func daysBefore(at, now time.Time) int {
	midnight := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(midnight(now).Sub(midnight(at)).Hours() / 24)
}

func dateLabel(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	switch days := daysBefore(at, now); {
	case days <= 0:
		return "Today " + at.Format("15:04")
	case days == 1:
		return "Yesterday " + at.Format("15:04")
	case days < 7:
		return at.Format("Monday 15:04")
	case at.Year() == now.Year():
		return at.Format("2 January 15:04")
	default:
		return at.Format("2 January 2006 15:04")
	}
}

func dateView(t *turn) {
	ui.Show(func() bool { return t.dated.Get() != "" }, func() {
		ui.Text(t.dated).Style(s.AlignSelf(s.Center), s.FontSize(12), s.TextColor(colMuted), s.Padding(10, 0, 4, 0))
	})
}

// messages are the starts of the parts of a reply that are bubbles of their
// own: each update given while working, then the answer.
func messages(text string, ends []int) []int {
	starts, start := []int(nil), 0
	for _, end := range append(slices.Clone(ends), len(text)) {
		if end <= start || end > len(text) || (end < len(text) && !utf8.RuneStart(text[end])) {
			continue
		}
		if strings.TrimSpace(text[start:end]) != "" {
			starts = append(starts, start)
		}
		start = end
	}
	return starts
}

func message(text string, ends []int, start int) (part string, last bool) {
	for _, end := range ends {
		if end > start && end < len(text) && utf8.RuneStart(text[end]) {
			return strings.TrimSpace(text[start:end]), false
		}
	}
	if start > len(text) {
		return "", true
	}
	return strings.TrimSpace(text[start:]), true
}

// surface is what a chat is drawn on.
type surface bool

const (
	onCanvas surface = false
	onGlass  surface = true
)

func (a *app) messengerTurn(c *chat, t *turn, on surface) {
	reply := styleReply
	if on == onGlass {
		reply = s.Of(styleReply, styleOnGlass)
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
		dateView(t)
		mine := func(text string) {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 9, 0)).Children(func() {
				ui.Text(text).Selectable().Style(s.MaxWidth(bubbleWidth), s.Padding(9, 16), s.Radius(18), s.Background(func() s.Color { return bubbleColor(c.look.Get()) }), s.TextColor(s.Hex("#FFFFFF")), s.FontSize(14), s.LineHeight(1.43))
			})
		}
		if t.prompt != "" {
			mine(t.prompt)
		}
		a.sentAttachments(c, t)
		ui.Show(func() bool { return c.newFrom.Get() == t.id }, newMessages)
		starts := ui.NewMemoFunc(func() []int { return messages(t.text.Get(), t.ends.Get()) }, slices.Equal)
		ui.For(starts, func(start int) int { return start }, func(start int) {
			ui.Box().Style(reply).Children(func() {
				a.messengerReply(c, func() string {
					part, _ := message(t.text.Get(), t.ends.Get(), start)
					return part
				}, func() bool {
					_, last := message(t.text.Get(), t.ends.Get(), start)
					return t.done.Get() || !last
				})
			})
		})
		a.replyFiles(c, t, on)
		ui.For(t.steering, func(m string) string { return m }, mine)
		ui.Show(func() bool { return !t.done.Get() }, func() {
			busy := ui.NewMemo(func() bool {
				steps := t.steps.Get()
				return on == onCanvas || (len(steps) > 0 && steps[len(steps)-1].state != "finished")
			})
			ui.Row().Style(reply, s.Align(s.Center), s.Gap(9), s.TextColor(colMuted)).OnClick(func() { a.reopenQuestions(c) }).Children(func() {
				ui.Show(busy, func() {
					ui.Spinner().Style(square(13))
					ui.Text(func() string {
						if steps := t.steps.Get(); len(steps) > 0 && steps[len(steps)-1].state != "finished" {
							if len(a.questionsOf(c)) > 0 {
								return "Waiting for your answer"
							}
							return steps[len(steps)-1].label
						}
						return "Thinking"
					}).Style(s.FontSize(14), s.SingleLine(true), s.MinWidth(0))
				}, typingDots)
			})
		})
		ui.For(t.work, func(w runtime.ProjectWorkItem) string { return w.RunID }, func(w runtime.ProjectWorkItem) {
			ui.Box().Style(s.Width(s.Fill), s.MaxWidth(replyWidth)).Children(func() { a.workRow(c, w) })
		})
		ui.Show(func() bool { return t.failure.Get() != "" }, func() {
			ui.Text(t.failure).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.MaxWidth(replyWidth), s.Padding(2, 16))
		})
		ui.Show(func() bool { return t.done.Get() && t.outcome.Get() != outcomeCompleted && t.failure.Get() == "" }, func() {
			ui.Text(func() string { return t.heading(a.now.Get()) }).Style(s.FontSize(12), s.TextColor(colMuted), s.Padding(2, 16))
		})
	})
}

// typingDots says that a reply is on its way, one dot after the other.
func typingDots() {
	const size, gap, period = 8, 4, 1.2
	ui.Box().Label("Thinking").Style(s.Width(3*size+2*gap), s.Height(20)).Draw(func(p *ui.Painter, r ui.Rect) {
		at := math.Mod(float64(p.Now().UnixMilli())/1000, period) / period
		for i := range 3 {
			strength := 0.35
			if !p.ReduceMotion() {
				strength += 0.45 * math.Pow(math.Max(math.Cos(2*math.Pi*(at-float64(i)*0.18)), 0), 2)
			}
			dot := ui.Rect{X: r.X + float32(i)*(size+gap), Y: r.Y + (r.H-size)/2, W: size, H: size}
			p.Fill(dot, colMuted.Alpha(float32(strength)), size/2)
		}
		if !p.ReduceMotion() {
			p.AnimationFrame()
		}
	})
}

func newMessages() {
	rule := func() { ui.Box().Style(s.Grow(1), s.Height(1), s.Background(colOutline)) }
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(9), s.Padding(4, 0, 12, 0)).Children(func() {
		rule()
		ui.Text("New messages").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colMuted))
		rule()
	})
}

// messengerHeader floats the assistant's face and name over its chat. The name
// opens the settings of the chat.
func (a *app) messengerHeader(c *chat) {
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(headerRoom), ui.GradientFill(headerFade)).PassThrough(true)
	ui.Row().Style(s.Position(s.Absolute), s.Top(5), s.Left(0), s.Right(0), s.Justify(s.Center)).PassThrough(true).Children(func() {
		ui.Column().Style(s.Align(s.Center)).PassThrough(true).Children(func() {
			a.faceView(c, faceSize)
			name := ui.Row().Label("Settings of "+c.title.Peek()).Style(s.Align(s.Center), s.Gap(3), s.Height(26), s.Padding(0, 9), s.Radius(13),
				s.Background(colSidebar), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(a.toggleModels).Children(func() {
				ui.Text(c.title).Style(s.FontSize(14), s.FontWeight(s.Medium))
				iconView(iconForward, colMuted).Style(square(12), s.TextColor(colMuted))
			})
			a.modelPopover(name, c, ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 6})
		})
	})
}

func (a *app) messengerComposer(c *chat) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(6, 24, 16, 24), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
			a.questionsView(c)
			problemView(c)
			field := a.messengerField(c, false)
			field.Ref(&a.composer)
		})
	})
}

// messengerField is the message field of an assistant's chat with its buttons.
func (a *app) messengerField(c *chat, glass bool) (field ui.Element) {
	box := ui.Column().Style(s.Width(s.Fill), s.MinHeight(composerRow), s.Justify(s.Center), s.Radius(composerRow/2), s.Background(colComposer), s.BorderWidth(1),
		s.BorderColor(colOutline), s.Padding(7), s.Gap(8))
	if glass {
		box.Style(styleOnGlass)
	}
	composerDrop(box, c, func() {
		ui.Show(func() bool { return len(c.files.Get()) > 0 }, func() { attachments(c) })
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			a.attachButton(c).Style(s.AlignSelf(s.End))
			field = a.messageField(c, "Send a message", nil).Style(s.Grow(1), s.MinWidth(0))
			ui.DynamicOn(c.look.Get, func(look runtime.AvatarItem) {
				a.sendButton(c, bubbleColor(look), s.Hex("#FFFFFF"), nil).Style(s.AlignSelf(s.End))
			})
		})
	})
	return field
}
