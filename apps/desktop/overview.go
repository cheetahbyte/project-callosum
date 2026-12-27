package main

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	overviewSessions = 50
	shortCommit      = 8
)

// overviewPage is the overview of one project. It stands among the chats of the
// window, so that Back and Forward reach it.
type overviewPage struct {
	cleanup    *ui.Signal[*cleanupPanel]
	record     *ui.Signal[*runtime.WorkspaceCleanupView] // the last cleanup check, or nil
	unchecked  *ui.Signal[string]                        // why there is no record
	archived   *ui.Signal[bool]                          // the archived workspaces are shown
	activity   *ui.Signal[map[string]string]             // the most urgent session status of each workspace
	project    string
	workspaces *ui.Signal[[]runtime.ProjectCheckout]
	sessions   *ui.Signal[[]runtime.OverviewSession]
	next       *ui.Signal[string]
	only       *ui.Signal[string] // the workspace whose sessions are shown, or "" for all
	known      *ui.Signal[bool]   // the workspaces were read once
	loading    *ui.Signal[bool]
	problem    *ui.Signal[string]
	request    int
}

// placement ties a chat to the exact checkout it was opened in from an overview.
type placement struct {
	project  string
	identity string
	checkout *ui.Signal[runtime.ProjectCheckout]
}

func newPlacement(project string, at runtime.ProjectCheckout) *placement {
	return &placement{project: project, identity: at.Identity, checkout: ui.NewSignal(at)}
}

func (b *backend) overview(ctx context.Context, project string, opt runtime.OverviewOptions) (runtime.ProjectOverview, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(project).ReadProjectOverview(ctx, opt)
}

func (b *backend) checkout(ctx context.Context, project, path, identity string) (runtime.ProjectCheckout, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(project).CheckProjectCheckout(ctx, path, identity)
}

// savedSession reads a session even if its checkout is gone.
func (b *backend) savedSession(ctx context.Context, id string) (runtime.ConversationView, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(b.home).ReadAnyConversation(ctx, id)
}

func (a *app) showOverview(dir string) {
	c := a.overviews[dir]
	if c == nil {
		c = newChat()
		c.workspace = dir
		c.title.Set(a.projectName(dir))
		c.page = &overviewPage{
			cleanup: ui.NewSignal(&cleanupPanel{}), unchecked: ui.NewSignal(""), archived: ui.NewSignal(false), record: ui.NewSignal[*runtime.WorkspaceCleanupView](nil),
			activity: ui.NewSignalFunc[map[string]string](nil, maps.Equal),
			project:  dir, next: ui.NewSignal(""), only: ui.NewSignal(""), known: ui.NewSignal(false), loading: ui.NewSignal(false), problem: ui.NewSignal(""),
			workspaces: ui.NewSignalFunc[[]runtime.ProjectCheckout](nil, slices.Equal), sessions: ui.NewSignalFunc[[]runtime.OverviewSession](nil, slices.Equal),
		}
		a.overviews[dir] = c
	}
	a.show(c)
}

// loadOverview reads the page again, or adds the sessions after those shown.
// Only the latest read of a page is shown.
func (a *app) loadOverview(p *overviewPage, older bool) {
	p.request++
	request := p.request
	shown := p.sessions.Peek()
	opt := runtime.OverviewOptions{Workspace: p.only.Peek(), Limit: max(overviewSessions, len(shown))}
	if older {
		opt.After, opt.Limit = p.next.Peek(), overviewSessions
	}
	p.loading.Set(true)
	go func() {
		view, err := a.back.readPage(a.ctx, p.project, opt)
		a.ui.Post(func() {
			if request != p.request {
				return
			}
			p.loading.Set(false)
			p.problem.Set("")
			if err != nil {
				p.problem.Set("Could not read this project: " + err.Error())
				return
			}
			p.known.Set(true)
			p.takeRecord(view.record, view.unchecked)
			if !older {
				p.activity.Set(view.activity)
			}
			p.workspaces.Set(view.Workspaces)
			p.next.Set(view.Next)
			if older {
				view.Sessions = append(slices.Clone(shown), view.Sessions...)
			}
			p.sessions.Set(view.Sessions)
		})
	}()
}

type overviewRead struct {
	runtime.ProjectOverview
	activity  map[string]string
	record    *runtime.WorkspaceCleanupView
	unchecked error // why there is no record
}

func (b *backend) readPage(ctx context.Context, project string, opt runtime.OverviewOptions) (overviewRead, error) {
	view, err := b.overview(ctx, project, opt)
	if err != nil {
		return overviewRead{}, err
	}
	recent := view.Sessions
	if opt.Workspace != "" {
		all, allErr := b.overview(ctx, project, runtime.OverviewOptions{Limit: overviewSessions})
		if allErr != nil {
			return overviewRead{}, allErr
		}
		recent = all.Sessions
	}
	page := overviewRead{ProjectOverview: view, activity: workspaceActivity(recent)}
	if inGit(view.Workspaces) {
		page.record, page.unchecked = b.cleanup(ctx, project)
	}
	return page, nil
}

// inGit is false for a plain folder, which has no cleanup to check.
func inGit(workspaces []runtime.ProjectCheckout) bool {
	return slices.ContainsFunc(workspaces, func(at runtime.ProjectCheckout) bool {
		return at.Commit != "" || at.Branch != "" || at.Unavailable != ""
	})
}

func (p *overviewPage) takeRecord(record *runtime.WorkspaceCleanupView, unchecked error) {
	if p.cleanup.Peek().loading {
		return
	}
	p.setRecord(record, unchecked)
}

func (p *overviewPage) setRecord(record *runtime.WorkspaceCleanupView, unchecked error) {
	p.record.Set(record)
	p.unchecked.Set("")
	if unchecked != nil {
		p.unchecked.Set("Could not check workspace statuses: " + archiveWords(unchecked.Error()))
	}
}

func workspaceActivity(sessions []runtime.OverviewSession) map[string]string {
	active := map[string]string{}
	for _, x := range sessions {
		if x.Status != "" && active[x.Workspace] != runtime.SessionWaiting {
			active[x.Workspace] = x.Status
		}
	}
	return active
}

func (a *app) showWorkspace(p *overviewPage, path string) {
	if p.only.Peek() == path {
		path = ""
	}
	p.only.Set(path)
	p.sessions.Set(nil)
	p.next.Set("")
	a.loadOverview(p, false)
}

func (a *app) openSession(p *overviewPage, session runtime.OverviewSession) {
	a.openIn(projectThread{ThreadItem: session.ThreadItem, Project: p.project}, newPlacement(p.project, session.Checkout))
	a.checkPlace(a.chats[session.ID])
}

// newSession opens a draft. Nothing starts before it is sent.
func (a *app) newSession(p *overviewPage, at runtime.ProjectCheckout) {
	c := a.drafts[at.Path]
	if c == nil || c.id.Peek() != "" {
		c = newChat()
		c.workspace = at.Path
		a.drafts[at.Path] = c
	}
	c.place = newPlacement(p.project, at)
	a.show(c)
	a.checkPlace(c)
}

// checkPlace shows the checkout as it is now rather than as it was listed.
func (a *app) checkPlace(c *chat) {
	place, path := c.place, c.workspace
	go func() {
		now, err := a.back.checkout(a.ctx, place.project, path, place.identity)
		if err != nil && now.Unavailable == "" {
			now = runtime.ProjectCheckout{Path: path, Unavailable: err.Error()}
		}
		a.ui.Post(func() { place.checkout.Set(now) })
	}()
}

func revision(at runtime.ProjectCheckout) string {
	if at.Branch != "" {
		return at.Branch
	}
	if at.Commit != "" {
		return "detached at " + at.Commit[:min(shortCommit, len(at.Commit))]
	}
	return ""
}

func placeText(at runtime.ProjectCheckout) string {
	name := filepath.Base(at.Path)
	if at.Unavailable != "" {
		return name + " · unavailable"
	}
	if r := revision(at); r != "" {
		return name + " · " + r
	}
	return name
}

func (a *app) placeStrip(c *chat) {
	at := c.place.checkout
	ui.Column().Label("Workspace of this session").Style(s.Width(s.Fill), s.Padding(0, composerInset, 8, composerInset), s.Gap(3)).Children(func() {
		ui.Row().Tooltip(c.workspace).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			iconView(iconFolder, colMuted).Style(square(14))
			ui.Text(func() string { return placeText(at.Get()) }).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0))
			ui.Show(func() bool { return c.isNew() && len(c.turns.Get()) == 0 }, func() { a.chatDestination(c) })
		})
		ui.Show(func() bool { return at.Get().Unavailable != "" }, func() {
			ui.Text(func() string { return "New work here is refused: " + at.Get().Unavailable }).Selectable().Style(s.FontSize(13), s.TextColor(colRed))
		})
	})
}

func (a *app) overviewView(p *overviewPage) {
	entries := ui.NewMemoFunc(p.entries, slices.Equal)
	listed := func(retired bool) *ui.Memo[[]workspaceEntry] {
		return ui.NewMemoFunc(func() []workspaceEntry {
			return slices.DeleteFunc(slices.Clone(entries.Get()), func(e workspaceEntry) bool { return e.retired() != retired })
		}, slices.Equal)
	}
	present, retired := listed(false), listed(true)
	entry := func(path string) workspaceEntry {
		if i := slices.IndexFunc(entries.Get(), func(e workspaceEntry) bool { return e.at.Path == path }); i >= 0 {
			return entries.Get()[i]
		}
		return workspaceEntry{at: runtime.ProjectCheckout{Path: path}, name: filepath.Base(path)}
	}
	ui.ScrollView().Label("Project overview").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 24, 32, 24)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
				ui.Text(a.projectName(p.project)).Tooltip(p.project).Style(s.FontSize(28), s.LetterSpacing(-0.2), s.SingleLine(true), s.Padding(0, overviewInset))
				ui.Show(func() bool { return p.problem.Get() != "" }, func() {
					ui.Text(p.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(10, overviewInset, 0, overviewInset))
				})
				overviewHeading(func() string { return "Workspaces" }, func() bool { return p.loading.Get() && !p.known.Get() }, func() {
					ui.Show(func() bool { return inGit(p.workspaces.Get()) }, func() { a.cleanupSettings(p) })
				})
				a.cleanupProblems(p)
				row := func(e workspaceEntry) { a.workspaceRow(p, e) }
				ui.For(present, func(e workspaceEntry) workspaceEntry { return e }, row)
				ui.Show(func() bool { return len(retired.Get()) > 0 }, func() {
					archivedToggle(p, func() int { return len(retired.Get()) })
					ui.Show(p.archived, func() { ui.For(retired, func(e workspaceEntry) workspaceEntry { return e }, row) })
				})
				overviewHeading(func() string {
					if only := p.only.Get(); only != "" {
						return "Sessions in " + entry(only).name
					}
					return "Sessions"
				}, p.loading.Get, func() {
					ui.Show(func() bool { return p.only.Get() != "" }, func() {
						overviewButton("Show all", "Show all sessions", func() { a.showWorkspace(p, "") })
					})
				})
				ui.For(p.sessions, func(x runtime.OverviewSession) runtime.OverviewSession { return x }, func(x runtime.OverviewSession) {
					a.sessionRow(p, x, func() workspaceEntry { return entry(x.Workspace) })
				})
				ui.Show(func() bool { return p.known.Get() && !p.loading.Get() && len(p.sessions.Get()) == 0 }, func() {
					ui.Text("No sessions").Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(4, overviewInset))
				})
				ui.Show(func() bool { return p.next.Get() != "" }, func() {
					ui.Row().Label("Show older sessions").Role(ui.RoleButton).Style(styleRow, s.TextColor(colMuted)).OnClick(func() { a.loadOverview(p, true) }).Children(func() {
						ui.Text("Show older sessions").Style(styleRowText)
					})
				})
			})
		})
	})
}

const overviewInset = 8

var (
	styleOverviewRow    = s.Of(styleRow, s.Height(46), s.Gap(10))
	styleOverviewButton = s.Of(
		s.Height(26), s.Padding(0, 10), s.Radius(7), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Background(colControl), s.TextColor(colText), s.Hover(s.Background(colOutline)), s.Pressed(s.Background(colSelected)),
	)
)

func overviewHeading(title func() string, loading func() bool, actions func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Margin(24, 0, 6, 0), s.Padding(0, overviewInset), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(colText), s.SingleLine(true), s.MinWidth(0))
		ui.Show(loading, func() { ui.Spinner().Label("Loading").Style(square(13)) })
		ui.Box().Style(s.Grow(1))
		actions()
	})
}

func overviewButton(title, label string, action func()) ui.Element {
	return ui.ButtonBase().Label(label).Style(styleOverviewButton).OnClick(action).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.SingleLine(true))
	})
}

func sessionStatus(of, status string) {
	switch status {
	case runtime.SessionLive:
		ui.Spinner().Label(workingStatus).Style(square(12))
		ui.Text(workingStatus).Label(of+" · "+workingStatus).Style(s.FontSize(12), s.TextColor(colText), s.NoShrink(true))
	case runtime.SessionWaiting:
		ui.Box().Style(square(7), s.Radius(4), s.Background(colUnread))
		ui.Text(waitingStatus).Label(of+" · "+waitingStatus).Style(s.FontSize(12), s.TextColor(colActive), s.NoShrink(true))
	}
}

func overviewTime(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	switch {
	case at.Year() != now.Year():
		return at.Format("2 Jan 2006")
	case at.YearDay() != now.YearDay():
		return at.Format("2 Jan")
	}
	return at.Format("15:04")
}

func (a *app) sessionRow(p *overviewPage, x runtime.OverviewSession, place func() workspaceEntry) {
	ui.Row().Label("Session " + x.Title).Role(ui.RoleButton).Tooltip(x.Workspace).Style(styleOverviewRow).OnClick(func() { a.openSession(p, x) }).Children(func() {
		iconView(iconChat, colMuted).Style(square(16))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(x.Title).Style(s.FontSize(14), s.TextColor(colText), s.SingleLine(true))
			ui.Text(func() string {
				if at := place(); at.state != "" {
					return at.name + " · " + at.state
				}
				return place().name
			}).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true))
		})
		if x.Status != "" {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() { sessionStatus(x.Title, x.Status) })
			return
		}
		ui.Text(overviewTime(x.Updated, time.Now())).Tooltip(x.Updated.Local().Format("2 Jan 2006 15:04")).Style(s.FontSize(12), s.TextColor(colMuted), s.NoShrink(true))
	})
}
