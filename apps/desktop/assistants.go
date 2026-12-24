package main

import (
	"cmp"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const assistantPoll = 10 * time.Second

func newAssistants() *ui.Signal[[]runtime.AssistantItem] {
	return ui.NewSignalFunc[[]runtime.AssistantItem](nil, func(x, y []runtime.AssistantItem) bool { return reflect.DeepEqual(x, y) })
}

func (a *app) assistantChat(item runtime.AssistantItem) *chat {
	c := a.helpers[item.ID]
	if c == nil {
		c = newChat()
		c.assistant = item.ID
		c.choice = ui.NewSignal(a.cfg.AssistantModels[item.ID])
		a.helpers[item.ID] = c
	}
	c.title.Set(item.Name)
	return c
}

func (a *app) openAssistant(item runtime.AssistantItem) {
	c := a.assistantChat(item)
	a.show(c)
	a.noteReplies(c)
	if c.live.Peek() == nil {
		a.load(c)
	}
}

// pollAssistants also finds replies that no message from this app asked for,
// such as reports about finished project work.
func (a *app) pollAssistants() {
	a.refreshAssistants()
	a.ui.After(assistantPoll, a.pollAssistants)
}

func (a *app) refreshAssistants() {
	go func() {
		items, err := a.back.assistants(a.ctx)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if err != nil {
				a.notice.Set("Could not read your assistants: " + err.Error())
				return
			}
			for _, item := range items {
				c := a.assistantChat(item)
				if c.live.Peek() == nil && !c.loading.Peek() {
					a.load(c)
				}
			}
			a.assistants.Set(items)
		})
	}()
}

func settled(t *turn) bool {
	return t.done.Peek() && !slices.Contains([]string{outcomeUnfinished, outcomeLost, "cancelled", "stopped"}, t.outcome.Peek())
}

// noteReplies counts the replies after the last one seen in an assistant's
// chat. What was there before the app first saw the chat is not news.
func (a *app) noteReplies(c *chat) {
	if c.assistant == "" {
		return
	}
	turns := slices.DeleteFunc(slices.Clone(c.turns.Peek()), func(t *turn) bool { return !settled(t) })
	last := ""
	if len(turns) > 0 {
		last = turns[len(turns)-1].runID
	}
	seen, known := a.cfg.Seen[c.assistant]
	at := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == seen })
	if known && a.current.Peek() != c && (seen == "" || at >= 0) {
		c.unread.Set(len(turns) - at - 1)
		return
	}
	c.unread.Set(0)
	if !known || seen != last {
		a.cfg.Seen[c.assistant] = last
		a.save()
	}
}

func (a *app) assistantRow(item runtime.AssistantItem) {
	c := a.assistantChat(item)
	ui.Row().Label(item.Name).Style(styleRow, s.When(func() bool { return a.current.Get() == c }, styleRowSelected)).
		OnClick(func() { a.openAssistant(item) }).Children(func() {
		ui.Icon(avatarIcon(item.Avatar)).Style(square(16))
		ui.Text(item.Name).Style(styleRowText)
		ui.Show(func() bool { return c.live.Get() != nil }, func() { ui.Spinner().Style(square(13)) })
		ui.Show(func() bool { return c.unread.Get() > 0 }, func() {
			ui.Box().Label(func() string { return fmt.Sprintf("%d unread", c.unread.Get()) }).Style(s.Height(18), s.MinWidth(18), s.Padding(0, 5),
				s.Radius(9), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(colBadge), s.TextColor(colLink)).Children(func() {
				ui.Text(func() string {
					if n := c.unread.Get(); n < 100 {
						return strconv.Itoa(n)
					}
					return "99+"
				}).Style(s.FontSize(11), s.FontWeight(s.Medium))
			})
		})
	})
}

var pathData = regexp.MustCompile(`^[A-Za-z0-9\s,.+-]+$`)

// avatarIcon draws an assistant's own outline and eyes, or a plain face for a
// built-in shape.
func avatarIcon(avatar runtime.AvatarItem) *ui.SVG {
	outline, x, y, spacing, scale := `<circle cx="50" cy="50" r="40"/>`, 50.0, 46.0, 25.0, 1.0
	if custom := avatar.CustomAvatar; custom != nil && pathData.MatchString(custom.Body.Path) {
		outline = `<path d="` + custom.Body.Path + `"/>`
		x, y, spacing, scale = float64(custom.Eyes.X), float64(custom.Eyes.Y), float64(custom.Eyes.Spacing), cmp.Or(float64(custom.Eyes.Scale), 1)
	}
	eyes := ""
	for _, side := range []float64{-0.5, 0.5} {
		eyes += fmt.Sprintf(`<ellipse cx="%g" cy="%g" rx="%g" ry="%g" fill="currentColor" stroke="none"/>`, x+side*spacing, y, 4*scale, 7*scale)
	}
	svg, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="2 2 96 96" fill="none" stroke="currentColor" stroke-width="7" stroke-linejoin="round">` + outline + eyes + `</svg>`))
	if err != nil {
		return iconChat.get()
	}
	return svg
}

func (a *app) workRow(w runtime.ProjectWorkItem) {
	state := map[string]string{"completed": "Done", "running": "Working", "failed": "Failed", "cancelled": "Stopped"}[w.Outcome]
	ui.Row().Label("Open work in "+w.ProjectName).Style(s.Width(s.Fill), s.Height(40), s.Padding(0, 14), s.Gap(9), s.Align(s.Center), s.Radius(12),
		s.Background(colStrip), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(func() { a.openWork(w) }).Children(func() {
		ui.Icon(iconFolder.get()).Style(square(16), s.TextColor(colMuted))
		ui.Text(w.ProjectName).Style(styleRowText)
		ui.Text(cmp.Or(state, "Outcome unknown")).Style(s.FontSize(13), s.TextColor(colMuted))
		ui.Icon(iconForward.get()).Style(square(14), s.TextColor(colMuted))
	})
}

func (a *app) openWork(w runtime.ProjectWorkItem) {
	threads := a.threads.Peek()
	if i := slices.IndexFunc(threads, func(t projectThread) bool { return t.ID == w.ConversationID }); i >= 0 {
		a.open(threads[i])
		return
	}
	a.open(projectThread{ThreadItem: runtime.ThreadItem{ID: w.ConversationID, Workspace: w.Workspace, Title: w.ProjectName}, Project: w.Workspace})
}
