package main

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type cleanupPanel struct {
	loading bool
	problem string // why the last change failed
}

// workspaceEntry is one row for a checkout, whatever the overview and the
// cleanup check each know about it.
type workspaceEntry struct {
	at         runtime.ProjectCheckout
	name       string
	state      string // why it cannot be worked in
	cleanup    string
	activity   string
	retirement string
	branch     string // of the retirement
	managed    bool
	kept       bool
}

func (e workspaceEntry) retired() bool { return e.retirement != "" }

func (e workspaceEntry) icon() *icon {
	switch {
	case e.retired():
		return iconArchive
	case e.at.Unavailable != "" || e.at.Branch == "" && e.at.Commit == "":
		return iconFolder
	}
	return iconBranch
}

func (b *backend) cleanup(ctx context.Context, project string) (*runtime.WorkspaceCleanupView, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	view, err := b.runtime(project).ReadWorkspaceCleanup(ctx)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func restorable(r runtime.WorkspaceRetirement) bool {
	return r.State == "retired" || r.State == "partial" || r.State == "retiring"
}

func retirementState(r runtime.WorkspaceRetirement) string {
	state, ok := map[string]string{"retiring": "Archiving", "retired": "Archived", "partial": "Partly archived", "abandoned": "Not archived", "restored": "Restored"}[r.State]
	if !ok {
		state = r.State
	}
	return state + " " + r.UpdatedAt.Local().Format("2 Jan 15:04")
}

func (p *overviewPage) entries() []workspaceEntry {
	record, activity := p.record.Get(), p.activity.Get()
	var items []runtime.WorkspaceCleanupItem
	var retirements []runtime.WorkspaceRetirement
	if record != nil {
		items, retirements = record.Checkouts, record.Retirements
	}
	var out []workspaceEntry
	for _, at := range p.workspaces.Get() {
		e := workspaceEntry{at: at, name: revision(at), activity: activity[at.Path]}
		if at.Unavailable != "" {
			e.state = "Unavailable: " + at.Unavailable
		}
		if i := slices.IndexFunc(items, func(x runtime.WorkspaceCleanupItem) bool { return x.Path == at.Path }); i >= 0 {
			item := items[i]
			e.name = cmp.Or(e.name, item.Branch)
			switch {
			case at.Unavailable != "":
			case !item.Primary:
				e.cleanup, e.managed, e.kept = cleanupStatus(item), item.Ownership == "managed", item.Kept
			case at.Path != p.project:
				e.cleanup = "Primary checkout"
			}
		}
		if i := slices.IndexFunc(retirements, func(r runtime.WorkspaceRetirement) bool { return r.Path == at.Path && restorable(r) }); i >= 0 {
			r := retirements[i]
			e.name, e.branch, e.state, e.retirement = cmp.Or(r.Branch, e.name), r.Branch, retirementState(r), r.ID
			e.cleanup, e.managed = "", false
		}
		e.name = cmp.Or(e.name, filepath.Base(at.Path))
		out = append(out, e)
	}
	for _, r := range retirements {
		listed := slices.ContainsFunc(out, func(e workspaceEntry) bool { return e.at.Path == r.Path })
		if listed || !restorable(r) {
			continue
		}
		out = append(out, workspaceEntry{
			at: runtime.ProjectCheckout{Path: r.Path, Unavailable: "the workspace is no longer listed"}, name: cmp.Or(r.Branch, filepath.Base(r.Path)),
			branch: r.Branch, state: retirementState(r), retirement: r.ID,
		})
	}
	names := map[string]int{}
	for _, e := range out {
		names[e.name]++
	}
	for i, e := range out {
		if base := filepath.Base(e.at.Path); names[e.name] > 1 && base != e.name {
			out[i].name = e.name + " in " + base
		}
	}
	return out
}

func pageAction(title string, action func()) {
	ui.Row().Label(title).Role(ui.RoleButton).Style(styleRow, s.Width(s.Auto), s.NoShrink(true)).OnClick(action).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.TextColor(colSecondary))
	})
}

func (a *app) inspectCleanup(p *overviewPage) {
	a.updateCleanup(p, "", nil)
}

func (a *app) updateCleanup(p *overviewPage, action string, change func(context.Context, *runtime.Runtime) error) {
	if p.cleanup.Peek().loading {
		return
	}
	p.cleanup.Set(&cleanupPanel{loading: true})
	go func() {
		result := &cleanupPanel{}
		if change != nil {
			ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
			if err := change(ctx, a.back.runtime(p.project)); err != nil {
				result.problem = "Could not " + action + ": " + archiveWords(err.Error())
			}
			cancel()
		}
		record, unchecked := a.back.cleanup(a.ctx, p.project)
		a.ui.Post(func() {
			p.cleanup.Set(result)
			p.setRecord(record, unchecked)
			a.loadOverview(p, false)
		})
	}()
}

func (a *app) cleanupProblems(p *overviewPage) {
	problem := func(text func() string, dismiss func()) {
		ui.Show(func() bool { return text() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, overviewInset, 6, overviewInset), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(text).Selectable().Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(colRed))
				if dismiss != nil {
					iconButton(iconClose, "Dismiss problem", 12, dismiss)
				}
			})
		})
	}
	problem(p.unchecked.Get, nil)
	problem(func() string { return p.cleanup.Get().problem }, func() {
		if !p.cleanup.Peek().loading {
			p.cleanup.Set(&cleanupPanel{})
		}
	})
}

func (a *app) cleanupSettings(p *overviewPage) {
	open := ui.NewSignal(false)
	button := iconButton(iconSettings, "Cleanup settings", 15, func() { open.Set(!open.Peek()) }).Role(ui.RoleButton).Expanded(open)
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Label("Automatic cleanup").Style(stylePopover, s.Width(340), s.Padding(14), s.Gap(10))
		setup := ui.NewSignal(false)
		ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("Automatic cleanup").Style(s.Grow(1), s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Show(func() bool { return p.cleanup.Get().loading },
				func() { ui.Spinner().Label("Checking workspaces").Style(square(14)) },
				func() { iconButton(iconRefresh, "Refresh statuses", 14, func() { a.inspectCleanup(p) }) })
		})
		a.cleanupProblems(p)
		ui.DynamicOn(p.record.Get, func(record *runtime.WorkspaceCleanupView) {
			if record != nil {
				a.cleanupPolicy(p, record, setup)
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

func (a *app) cleanupPolicy(p *overviewPage, record *runtime.WorkspaceCleanupView, setup *ui.Signal[bool]) {
	policy, target := record.Policy, record.Target.Branch
	busy := func() bool { return p.cleanup.Get().loading }
	configure := func(next runtime.WorkspaceCleanupPolicy) {
		setup.Set(false)
		a.updateCleanup(p, "change automatic cleanup", func(ctx context.Context, rt *runtime.Runtime) error {
			_, err := rt.SetWorkspaceCleanup(ctx, next)
			return err
		})
	}
	if policy.Enabled {
		grace := policy.Grace.String()
		if strings.HasSuffix(grace, "h0m0s") {
			grace = strings.TrimSuffix(grace, "h0m0s") + " hours"
		}
		ui.Text("Cleanup into "+policy.Target+" · "+grace+" grace").Style(s.FontSize(13), s.TextColor(colSecondary))
		if policy.DeleteBranch {
			cleanupNote("Also deletes merged local branches.")
		}
		if policy.GitHub {
			cleanupNote("GitHub squash checks: " + policy.Repository)
		}
		overviewButton("Turn off", "Turn off automatic cleanup", func() { configure(runtime.WorkspaceCleanupPolicy{}) }).Style(s.AlignSelf(s.Start)).Disabled(busy)
		return
	}
	ui.Text("Automatic cleanup is off").Style(s.FontSize(13), s.TextColor(colSecondary))
	if target == "" {
		cleanupNote("Choose a target branch with callosum workspace cleanup enable --target BRANCH.")
		return
	}
	ui.Show(setup, func() {
		cleanupNote("Archive clean, managed checkouts 24 hours after merging into " + target + ". You can restore them. The host checks even when the app is closed.")
		cleanupNote("Keep all local branches. No GitHub requests.")
		ui.Row().Style(s.Gap(8)).Children(func() {
			overviewButton("Enable for "+target, "Enable for "+target, func() { configure(runtime.WorkspaceCleanupPolicy{Enabled: true, Target: target}) }).
				Style(s.Background(colBlue), s.TextColor(s.Hex("#FFFFFF")), s.Hover(s.Background(colBlue), s.Opacity(0.9)), s.Pressed(s.Background(colBlue), s.Opacity(0.8))).Disabled(busy)
			overviewButton("Cancel", "Cancel cleanup setup", func() { setup.Set(false) })
		})
	}, func() {
		overviewButton("Set up…", "Set up cleanup", func() { setup.Set(true) }).Style(s.AlignSelf(s.Start)).Disabled(busy)
	})
}

func archivedToggle(p *overviewPage, count func() int) {
	title := func() string { return fmt.Sprintf("Archived workspaces (%d)", count()) }
	ui.Row().Label(title).Role(ui.RoleButton).Expanded(p.archived).Style(styleRow, s.Gap(10), s.TextColor(colMuted)).OnClick(func() { p.archived.Set(!p.archived.Peek()) }).Children(func() {
		ui.Box().Style(square(16), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			iconView(iconForward, colMuted).Style(square(10), s.When(p.archived, s.Rotate(90)))
		})
		ui.Text(title).Style(s.FontSize(13), s.SingleLine(true))
	})
}

var retireWord = regexp.MustCompile(`(^|\s)(retired|retirement|retire)([\s,.;:]|$)`)

// archiveWords puts a message of the runtime into the words of this page. A
// path in it stays as it is.
func archiveWords(text string) string {
	text = strings.ReplaceAll(text, "a retired ", "an archived ")
	words := map[string]string{"retired": "archived", "retirement": "archiving", "retire": "archive"}
	return retireWord.ReplaceAllStringFunc(text, func(match string) string {
		word := strings.Trim(match, " \t\n,.;:")
		return strings.Replace(match, word, words[word], 1)
	})
}

func cleanupNote(text string) {
	ui.Text(text).Selectable().Style(s.FontSize(12), s.LineHeight(1.35), s.TextColor(colMuted))
}

func cleanupStatus(item runtime.WorkspaceCleanupItem) string {
	if item.Ownership != "managed" {
		return "Not managed by Callosum"
	}
	if item.Kept {
		return "Excluded from cleanup"
	}
	if item.Activity == "in_use" {
		return "In use"
	}
	if len(item.Blockers) > 0 {
		short := map[string]string{
			"untracked_files": "Untracked files", "unstaged_files": "Uncommitted changes", "staged_files": "Uncommitted changes",
			"ignored_files": "Ignored files", "conflicts": "Merge conflicts", "not_merged": "Not merged", "unused_branch": "No commits yet",
			"locked": "Locked", "git_operation": "Git operation in progress",
		}[item.Blockers[0].Code]
		return cmp.Or(short, sentence(archiveWords(item.Blockers[0].Detail)))
	}
	if item.RetireAt != nil {
		return "Archives " + item.RetireAt.Local().Format("2 Jan 15:04")
	}
	return sentence(item.Merge.State)
}

func sentence(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func (a *app) workspaceRow(p *overviewPage, e workspaceEntry) {
	at := e.at
	chosen := func() bool { return p.only.Get() == at.Path }
	usable := at.Unavailable == "" && !e.retired()
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Row().Label("Workspace "+at.Path).Role(ui.RoleButton).AccessSelected(chosen).Tooltip(at.Path).Style(styleOverviewRow, s.When(chosen, styleRowSelected)).
			OnClick(func() { a.showWorkspace(p, at.Path) }).Children(func() {
			iconView(e.icon(), colMuted).Style(square(16))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				color := colText
				if !usable {
					color = colSecondary
				}
				ui.Text(e.name).Style(s.FontSize(14), s.TextColor(color), s.SingleLine(true))
				a.workspaceNote(p, e)
			})
			a.cleanupActions(p, e)
			if usable {
				iconButton(iconNewChat, "New session in "+at.Path, 15, func() { a.newSession(p, at) })
			}
		})
		ui.Show(chosen, func() { workspaceDetails(p, e) })
	})
}

func (a *app) cleanupActions(p *overviewPage, e workspaceEntry) {
	if e.retired() {
		overviewButton("Restore workspace", "Restore workspace "+e.name, func() {
			a.updateCleanup(p, "restore "+e.name, func(ctx context.Context, rt *runtime.Runtime) error { return rt.RestoreWorkspace(ctx, e.retirement) })
		}).Disabled(func() bool { return p.cleanup.Get().loading })
	}
	if !e.managed {
		return
	}
	title, change := "Exclude from automatic cleanup", (*runtime.Runtime).KeepWorkspace
	if e.kept {
		title, change = "Allow automatic cleanup", (*runtime.Runtime).ReleaseWorkspace
	}
	label := "Actions for " + e.name
	ui.ButtonBase().Label(label).Tooltip(label).Style(styleIconButton).Children(func() {
		iconView(iconMore, colMuted).Style(square(15))
	}).PopoverMenuButton(func(m *ui.Menu) {
		m.Item(title).Disabled(p.cleanup.Get().loading).OnClick(func() {
			a.updateCleanup(p, "change automatic cleanup of "+e.name, func(ctx context.Context, rt *runtime.Runtime) error { return change(rt, ctx, e.at.Path) })
		})
	}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4}, Panel: stylePopover, Item: s.Of(s.Radius(9), s.FontSize(13))})
}

func (a *app) workspaceNote(p *overviewPage, e workspaceEntry) {
	count := "No sessions"
	switch {
	case e.at.Sessions == 1:
		count = "1 session"
	case e.at.Sessions > 1:
		count = fmt.Sprintf("%d sessions", e.at.Sessions)
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		sessionStatus(e.name, e.activity)
		note := func(text string, color s.Color) ui.Element {
			return ui.Text(text).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true), s.MinWidth(0))
		}
		if e.activity != "" {
			note("·", colMuted)
		}
		switch {
		case e.retired():
			note(e.state, colMuted)
			note("·", colMuted)
		case e.state != "":
			note(e.state, colRed).Label(e.name + " · unavailable")
			note("·", colMuted)
		case e.cleanup != "" && (e.cleanup != "In use" || e.activity == ""):
			note(e.cleanup, colMuted).Label(e.name + " · " + e.cleanup)
			note("·", colMuted)
		case e.at.Path == p.project:
			note("Project folder", colMuted)
			note("·", colMuted)
		}
		note(count, colMuted).Style(s.NoShrink(true))
	})
}

func workspaceDetails(p *overviewPage, e workspaceEntry) {
	ui.DynamicOn(p.record.Get, func(record *runtime.WorkspaceCleanupView) {
		ui.Column().Label("Details of "+e.name).Style(s.Width(s.Fill), s.Padding(8, overviewInset, 12, 34), s.Gap(4)).Children(func() {
			detailLine("Path", e.at.Path)
			detailLine("Commit", e.at.Commit[:min(shortCommit, len(e.at.Commit))])
			if !e.retired() {
				detailLine("Problem", sentence(e.at.Unavailable))
			}
			if record == nil {
				return
			}
			if e.cleanup != "" {
				detailLine("Cleanup", cleanupReasons(record.Checkouts, e.at.Path))
			}
			for _, r := range record.Retirements {
				if r.Path == e.at.Path {
					retirementDetails(r)
				}
			}
		})
	})
}

func detailLine(name, text string) {
	if text == "" {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
		ui.Text(name).Style(s.Width(64), s.NoShrink(true), s.FontSize(12), s.LineHeight(1.35), s.TextColor(colMuted))
		ui.Text(text).Selectable().Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.35), s.TextColor(colSecondary))
	})
}

func cleanupReasons(items []runtime.WorkspaceCleanupItem, path string) string {
	i := slices.IndexFunc(items, func(x runtime.WorkspaceCleanupItem) bool { return x.Path == path })
	if i < 0 {
		return ""
	}
	var reasons []string
	for _, b := range items[i].Blockers {
		if b.Code == "kept" {
			b.Detail = "excluded from automatic cleanup"
		}
		reasons = append(reasons, sentence(archiveWords(b.Detail)))
	}
	return cmp.Or(strings.Join(reasons, "\n"), cleanupStatus(items[i]))
}

func retirementDetails(r runtime.WorkspaceRetirement) {
	if restorable(r) {
		detailLine("Recovery", r.RecoveryPath)
	}
	outcome := []string{retirementState(r)}
	for _, step := range r.Steps {
		outcome = append(outcome, strings.TrimSpace(sentence(step.Name)+": "+step.Outcome+" "+archiveWords(step.Detail)))
	}
	detailLine("History", strings.Join(outcome, "\n"))
}
