package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	recordRetry = 5 * time.Second
	recordFold  = 8 // rows of a long section shown at first
)

// recordPage lists recorded work of all projects on this Mac. Each read
// replaces the list. If one fails, the last list stays and is marked as old.
type recordPage struct {
	title    string
	sections []*recordSection
	read     func(context.Context) (recordView, error)
	readAt   *ui.Signal[time.Time] // of the list shown, or zero
	loading  *ui.Signal[bool]
	problem  *ui.Signal[string] // why the last read failed
	opening  *ui.Signal[string] // the key of the row being opened
	missed   *ui.Signal[recordMiss]
	filter   *ui.Signal[string]
	request  int
}

type recordSection struct {
	title, none string
	rows        *ui.Signal[[]recordRow]
	problem     *ui.Signal[string]
	folds       bool // a long list starts with its first rows
	whole       *ui.Signal[bool]
}

type recordMiss struct{ key, reason string }

// recordRow leads to the exact conversation it names.
type recordRow struct {
	key, title string
	note       string // the state in full, for assistive technology
	status     string // the state as shown
	detail     string // where the work belongs
	when       string
	workaround string
	suggestion string
	session    string // the title of the session a report came from
	place      string // the project and branch of a report
	look       recordLook
	blocked    bool // there is nothing to open
	recordTarget
}

type recordLook int

const (
	lookPlain recordLook = iota
	lookDecision
	lookDead
	lookRunning
	lookQuiet
	lookDone
	lookFailed
	lookStopped
	lookAgent
	lookUser
)

func (l recordLook) icon() (*icon, s.Color) {
	switch l {
	case lookDecision:
		return iconQuestion, colActive
	case lookDead:
		return iconQuestion, colMuted
	case lookQuiet:
		return iconClock, colOrange
	case lookDone:
		return iconDone, colGreen
	case lookFailed:
		return iconFailed, colRed
	case lookStopped:
		return iconStopped, colMuted
	case lookAgent:
		return iconFeedback, colMuted
	case lookUser:
		return iconAccount, colMuted
	default:
		return iconChat, colMuted
	}
}

func (l recordLook) statusColor() s.Color {
	switch l {
	case lookDead, lookFailed:
		return colRed
	case lookQuiet:
		return colOrange
	case lookRunning:
		return colText
	default:
		return colMuted
	}
}

type recordTarget struct {
	conversation, run, workspace string
	chatTitle                    string
	question                     string // set for one that can be answered
}

type recordView struct {
	readAt   time.Time
	rows     [][]recordRow // by section
	problems []string      // by section
}

func newRecordPage(title string, read func(context.Context) (recordView, error), sections ...*recordSection) *recordPage {
	return &recordPage{
		title: title, sections: sections, read: read, readAt: ui.NewSignal(time.Time{}), loading: ui.NewSignal(false),
		problem: ui.NewSignal(""), opening: ui.NewSignal(""), missed: ui.NewSignal(recordMiss{}),
	}
}

func newRecordSection(title, none string) *recordSection {
	return &recordSection{title: title, none: none, rows: ui.NewSignalFunc[[]recordRow](nil, slices.Equal), problem: ui.NewSignal(""), whole: ui.NewSignal(false)}
}

func newRecordChat(p *recordPage) *chat {
	c := newChat()
	c.records = p
	c.title.Set(p.title)
	return c
}

// leaveRecords makes a row still being opened stale, so that it cannot replace
// what the user went to since.
func (a *app) leaveRecords() {
	a.visit++
	if p := a.current.Peek().records; p != nil {
		p.opening.Set("")
	}
	if p := a.current.Peek().automations; p != nil {
		p.opening.Set(0)
	}
}

func (a *app) refreshRecords() {
	p := a.current.Peek().records
	if p == nil || a.ui == nil || p.opening.Peek() != "" {
		return
	}
	p.request++
	request := p.request
	p.loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		view, err := p.read(ctx)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if request != p.request {
				return
			}
			p.loading.Set(false)
			if err != nil {
				p.problem.Set(err.Error())
				a.ui.After(recordRetry, func() {
					if request == p.request && a.current.Peek().records == p {
						a.refreshRecords()
					}
				})
				return
			}
			p.take(view)
		})
	}()
}

func (p *recordPage) take(view recordView) {
	p.problem.Set("")
	p.missed.Set(recordMiss{})
	p.readAt.Set(view.readAt)
	for i, section := range p.sections {
		section.rows.Set(view.rows[i])
		section.problem.Set(view.problems[i])
	}
}

var (
	errConversationGone = errors.New("Conversation unavailable")                    //nolint:staticcheck // Shown to the user as it is.
	errQuestionGone     = errors.New("This question no longer waits for an answer") //nolint:staticcheck // Shown to the user as it is.
)

// recordFound is what a row leads to, as the runtime has it now.
type recordFound struct {
	assistant *runtime.AssistantItem // set for the main chat of an assistant
	checkout  runtime.ProjectCheckout
	prompt    string
	questions []runtime.UserQuestion
}

func (b *backend) findRecord(ctx context.Context, t recordTarget) (recordFound, error) {
	var found recordFound
	view, err := b.savedSession(ctx, t.conversation)
	if errors.Is(err, runtime.ErrConversationNotFound) {
		return found, errConversationGone
	}
	if err != nil {
		return found, err
	}
	if len(view.Turns) > 0 {
		found.prompt = firstLine(view.Turns[0].Prompt)
	}
	if t.question != "" {
		if found.questions, err = b.questions(ctx); err != nil {
			return found, err
		}
		if !slices.ContainsFunc(found.questions, func(q runtime.UserQuestion) bool { return q.ID == t.question }) {
			return found, errQuestionGone
		}
	}
	owner, err := b.runtime(b.home).AssistantChatOwner(ctx, t.conversation)
	if err != nil {
		return found, err
	}
	if owner != "" {
		items, listErr := b.assistants(ctx)
		if listErr != nil {
			return found, listErr
		}
		at := slices.IndexFunc(items, func(x runtime.AssistantItem) bool { return x.ID == owner })
		if at < 0 {
			return found, errConversationGone
		}
		found.assistant = &items[at]
		return found, nil
	}
	found.checkout, err = b.checkout(ctx, t.workspace, t.workspace, "")
	if errors.Is(err, runtime.ErrCheckoutUnavailable) {
		found.checkout.Path = t.workspace
		found.checkout.Unavailable = cmp.Or(found.checkout.Unavailable, err.Error())
		return found, nil
	}
	return found, err
}

// openRecord goes to the conversation of a row once the runtime confirms it.
func (a *app) openRecord(p *recordPage, row recordRow) {
	if row.blocked || row.question != "" && p.problem.Peek() != "" {
		return
	}
	a.visit++
	visit, asked := a.visit, a.questionsN
	p.opening.Set(row.key)
	p.missed.Set(recordMiss{})
	go func() {
		found, err := a.back.findRecord(a.ctx, row.recordTarget)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if visit != a.visit {
				return
			}
			p.opening.Set("")
			if err != nil {
				p.missed.Set(recordMiss{key: row.key, reason: err.Error()})
				return
			}
			if row.question != "" && asked == a.questionsN {
				a.questionsN++ // a read begun earlier may lack the question
				a.takeQuestions(found.questions)
			}
			a.goToRecord(row.recordTarget, found)
		})
	}()
}

func (a *app) goToRecord(t recordTarget, found recordFound) {
	if found.assistant != nil {
		x := assistant{AssistantItem: *found.assistant}
		c := a.assistantChat(x)
		c.id.Set(t.conversation)
		c.asked, c.goal = t.question, t.run
		a.openAssistant(x)
		a.revealGoal(c)
		return
	}
	c := a.chats[t.conversation]
	if c == nil {
		c = newChat()
		c.id.Set(t.conversation)
		c.workspace = t.workspace
		c.title.Set(cmp.Or(a.threadTitle(t.conversation), t.chatTitle, found.prompt))
		a.chats[t.conversation] = c
	}
	c.asked, c.goal = t.question, t.run
	var place *placement
	switch {
	case c.place != nil:
		a.checkPlace(c)
	case !a.isLoose(t.workspace):
		place = newPlacement(t.workspace, found.checkout)
	}
	a.openIn(projectThread{ThreadItem: runtime.ThreadItem{ID: t.conversation}}, place)
	a.revealGoal(c)
}

func (a *app) threadTitle(id string) string {
	threads := a.threads.Peek()
	if at := slices.IndexFunc(threads, func(t projectThread) bool { return t.ID == id }); at >= 0 {
		return threads[at].Title
	}
	return ""
}

// revealGoal scrolls to the turn a row was about. The latest one needs no
// scrolling: a chat opens at its end.
func (a *app) revealGoal(c *chat) {
	turns := c.turns.Peek()
	at := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == c.goal })
	if c.goal == "" || at < 0 {
		return
	}
	c.goal = ""
	if at == len(turns)-1 {
		return
	}
	a.ui.After(0, func() {
		if a.current.Peek() == c && a.list != nil && a.list.Valid() {
			a.list.HoldPlace()
			a.list.ScrollTo(at, s.Start)
		}
	})
}

func (a *app) recordsRow(c *chat, glyph *icon) {
	title := c.title.Peek()
	shown := func() bool { return a.current.Get() == c }
	ui.Row().Label("Open "+title).Role(ui.RoleButton).AccessSelected(shown).Style(styleRow, s.When(shown, styleRowSelected)).OnClick(func() { a.show(c) }).Children(func() {
		iconView(glyph, colText).Style(square(16))
		ui.Text(title).Style(styleRowText)
	})
}

func (a *app) recordsView(p *recordPage) {
	ui.ScrollView().Label(p.title).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 24, 32, 24)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Padding(0, overviewInset)).Children(func() {
					ui.Text(p.title).Style(s.FontSize(28), s.LetterSpacing(-0.2))
					ui.Show(func() bool { return p.loading.Get() && p.readAt.Get().IsZero() }, func() { ui.Spinner().Label("Loading " + p.title).Style(square(13)) })
				})
				ui.Show(func() bool { return p.problem.Get() != "" }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(10, overviewInset, 0, overviewInset), s.Gap(3), s.FontSize(13)).Children(func() {
						ui.Show(func() bool { return !p.readAt.Get().IsZero() }, func() {
							ui.Text(func() string { return "Last read at " + p.readAt.Get().Local().Format("15:04") }).Style(s.TextColor(colSecondary))
						})
						ui.Text(func() string { return "Could not reach the runtime: " + p.problem.Get() }).Selectable().Style(s.TextColor(colRed))
					})
				})
				for _, section := range p.sections {
					a.recordSectionView(p, section)
				}
			})
		})
	})
}

// listed are the rows of a section that pass the filter of the page.
func (p *recordPage) listed(section *recordSection) []recordRow {
	rows := section.rows.Get()
	if p.filter == nil || p.filter.Get() == "" {
		return rows
	}
	return slices.DeleteFunc(slices.Clone(rows), func(r recordRow) bool { return r.workspace != p.filter.Get() })
}

func (a *app) recordSectionView(p *recordPage, section *recordSection) {
	listed := ui.NewMemoFunc(func() []recordRow { return p.listed(section) }, slices.Equal)
	folded := func() int {
		if !section.folds || section.whole.Get() {
			return 0
		}
		return max(len(listed.Get())-recordFold, 0)
	}
	shown := ui.NewMemoFunc(func() []recordRow { return listed.Get()[:len(listed.Get())-folded()] }, slices.Equal)
	title := func() string {
		if p.filter != nil && p.filter.Get() != "" {
			return section.title + " in " + placeOf(section.rows.Get(), p.filter.Get())
		}
		return section.title
	}
	overviewHeading(title, func() bool { return false }, func() {
		if p.filter != nil {
			recordFilter(p, section)
		}
	})
	ui.Show(func() bool { return section.problem.Get() != "" }, func() {
		ui.Text(section.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(4, overviewInset))
	})
	ui.For(shown, func(row recordRow) recordRow { return row }, func(row recordRow) { a.recordRowView(p, row) })
	ui.Show(func() bool { return folded() > 0 }, func() {
		more := func() string { return fmt.Sprintf("Show %d more", folded()) }
		ui.Row().Label(more).Role(ui.RoleButton).Style(styleRow, s.Padding(0, overviewInset, 0, recordIndent)).OnClick(func() { section.whole.Set(true) }).Children(func() {
			ui.Text(more).Style(styleRowText, s.FontSize(13), s.TextColor(colMuted))
		})
	})
	ui.Show(func() bool {
		return !p.readAt.Get().IsZero() && section.problem.Get() == "" && len(section.rows.Get()) == 0
	}, func() {
		ui.Text(section.none).Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(4, overviewInset))
	})
}

func placeOf(rows []recordRow, workspace string) string {
	if i := slices.IndexFunc(rows, func(r recordRow) bool { return r.workspace == workspace }); i >= 0 {
		return rows[i].place
	}
	return filepath.Base(workspace)
}

type recordPlace struct {
	workspace, name string
	count           int
}

func recordPlaces(rows []recordRow) []recordPlace {
	var places []recordPlace
	for _, row := range rows {
		if row.workspace == "" {
			continue
		}
		i := slices.IndexFunc(places, func(x recordPlace) bool { return x.workspace == row.workspace })
		if i < 0 {
			i = len(places)
			places = append(places, recordPlace{workspace: row.workspace, name: row.place})
		}
		places[i].count++
	}
	slices.SortStableFunc(places, func(x, y recordPlace) int { return cmp.Compare(x.name, y.name) })
	return places
}

func recordFilter(p *recordPage, section *recordSection) {
	places := ui.NewMemoFunc(func() []recordPlace { return recordPlaces(section.rows.Get()) }, slices.Equal)
	ui.Show(func() bool { return p.filter.Get() != "" }, func() {
		overviewButton("All workspaces", "All workspaces", func() { p.filter.Set("") })
	})
	ui.Show(func() bool { return len(places.Get()) > 1 }, func() {
		open := ui.NewSignal(false)
		button := iconButton(iconFilter, "Filter by workspace", 15, func() { open.Set(!open.Peek()) }).Role(ui.RoleButton).Expanded(open)
		ui.PopoverBase(button, open, func(panel ui.Element) {
			panel.Label("Workspaces").Style(stylePopover, s.Width(280), s.MaxHeight(360))
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				ui.For(places, func(x recordPlace) recordPlace { return x }, func(x recordPlace) {
					chosen := func() bool { return p.filter.Get() == x.workspace }
					ui.Row().Label("Only feedback from "+x.workspace).Role(ui.RoleButton).AccessSelected(chosen).Style(styleMenuItem, s.When(chosen, styleRowSelected)).OnClick(func() {
						p.filter.Set(x.workspace)
						open.Set(false)
					}).Children(func() {
						ui.Text(x.name).TooltipTruncated().Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Text(fmt.Sprint(x.count)).Style(s.FontSize(12), s.TextColor(colMuted), s.NoShrink(true))
					})
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
	})
}

const recordIndent = overviewInset + 16 + 10 // where the text of a row starts

func (a *app) recordRowView(p *recordPage, row recordRow) {
	disabled := func() bool { return row.blocked || row.question != "" && p.problem.Get() != "" }
	missed := func() string {
		if miss := p.missed.Get(); miss.key == row.key {
			return miss.reason
		}
		return ""
	}
	report := row.look == lookAgent || row.look == lookUser
	ui.Row().Label(row.title+", "+row.note).Role(ui.RoleButton).AccessDisabled(disabled).
		Style(styleRow, s.Height(s.Auto), s.MinHeight(46), s.Padding(6, overviewInset), s.Gap(10), s.When(report, s.Padding(10, overviewInset)), s.When(disabled, s.Cursor(s.CursorDefault), s.Hover(s.Background(s.Transparent)))).
		OnClick(func() { a.openRecord(p, row) }).Children(func() {
		ui.Box().Style(square(16), s.AlignSelf(s.Start), s.Margin(9, 0, 0, 0), s.When(report, s.Margin(1, 0, 0, 0))).Children(func() { recordGlyph(p, row) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.When(report, s.Gap(4))).Children(func() {
			ui.Text(row.title).TooltipTruncated().Style(s.FontSize(14), s.LineHeight(1.3), s.MaxLines(3), s.TextColor(colText), s.When(disabled, s.TextColor(colSecondary)))
			recordAdvice("Workaround: ", row.workaround)
			recordAdvice("Suggestion: ", row.suggestion)
			recordSource(row)
			ui.Show(func() bool { return missed() != "" }, func() {
				ui.Text(missed).Style(s.FontSize(12), s.TextColor(colRed))
			})
		})
		if row.when != "" {
			ui.Text(row.when).Style(s.FontSize(12), s.TextColor(colMuted), s.NoShrink(true), s.When(report, s.AlignSelf(s.Start), s.Margin(1, 0, 0, 0)))
		}
		if row.look == lookDecision {
			overviewButton("Answer", "Answer "+row.title, func() { a.openRecord(p, row) }).Disabled(disabled)
		}
	})
}

func recordGlyph(p *recordPage, row recordRow) {
	ui.Show(func() bool { return p.opening.Get() == row.key }, func() { ui.Spinner().Label("Opening").Style(square(14)) }, func() {
		if row.look == lookRunning {
			ui.Spinner().Label(workingStatus).Style(square(14))
			return
		}
		glyph, color := row.look.icon()
		iconView(glyph, color).Style(square(16))
	})
}

func recordAdvice(name, text string) {
	if text != "" {
		ui.Text(name+text).TooltipTruncated().Style(s.FontSize(13), s.LineHeight(1.4), s.MaxLines(2), s.TextColor(colSecondary))
	}
}

func recordSource(row recordRow) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		part := func(text string, color s.Color) ui.Element {
			return ui.Text(text).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true))
		}
		if row.session != "" {
			iconView(iconChat, colSecondary).Style(square(12))
			part(row.session, colSecondary).Style(s.MinWidth(0))
		}
		if row.status != "" {
			part(row.status, row.look.statusColor()).Style(s.NoShrink(true))
		}
		if rest := joinDetail(row.place, row.detail); rest != "" {
			if row.session != "" || row.status != "" {
				part("·", colMuted)
			}
			part(rest, colMuted).Style(s.MinWidth(0))
		}
	})
}
