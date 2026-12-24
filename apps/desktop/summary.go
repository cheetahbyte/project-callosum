package main

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	summaryWidth = 300
	// summaryFrom is the window width that leaves the text of a chat its room
	// between the sidebar and the summary.
	summaryFrom  = sidebarWidth + summaryWidth + 640
	shownSources = 5
)

// summarized reports whether the chat has a summary: a saved one of this Mac.
func (a *app) summarized() bool {
	c := a.current.Get()
	return c.assistant == "" && c.workRun == "" && c.host == "" && c.id.Get() != ""
}

// summaryBeside reports whether the summary has a column of its own. Without
// the room its button opens it over the chat.
func (a *app) summaryBeside() bool {
	return a.summaryOpen.Get() && a.summaryFits() && a.summarized()
}

func (a *app) summaryFits() bool {
	return !a.reviewOpen.Get() && a.ui.Size().Get().Width >= summaryFrom
}

func (a *app) summaryButton() {
	over := ui.NewSignal(false)
	on := func() bool { return over.Get() || a.summaryBeside() }
	button := iconButton(iconSummary, "Summary", 16, func() {
		if !a.summaryFits() {
			over.Set(!over.Peek())
			a.loadReview()
			return
		}
		a.summaryOpen.Set(!a.summaryOpen.Peek())
		a.cfg.HideSummary = !a.summaryOpen.Peek()
		a.save()
		a.loadReview()
	}).Style(s.Radius(14), s.When(on, s.Background(colControl)))
	ui.PopoverBase(button, over, func(panel ui.Element) {
		panel.Label("Summary of this chat").Style(stylePopover, s.Width(summaryWidth), s.Radius(16), s.Padding(4, 8, 12, 8))
		a.summaryContent(func() { over.Set(false) })
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 8})
}

func (a *app) summaryView() {
	ui.Column().Label("Summary of this chat").Style(s.Width(summaryWidth), s.NoShrink(true), s.Height(s.Fill), s.Background(colCanvas), s.BorderWidth(0, 0, 0, 0.5), s.BorderColor(colBorder)).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Padding(0, 10, 0, 20), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Summary").Style(s.FontSize(14), s.FontWeight(s.Medium), s.Grow(1))
			a.summaryButton()
			iconButton(iconPanel, "Show review", 16, a.toggleReview)
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 10, 16, 12)).Children(func() { a.summaryContent(func() {}) })
		})
	})
}

func (a *app) summaryContent(leave func()) {
	heading := func(title string) {
		ui.Text(title).Style(s.FontSize(14), s.TextColor(colMuted), s.Grow(1))
	}
	top := s.Of(s.Width(s.Fill), s.Height(28), s.Padding(0, 0, 0, 8), s.Align(s.Center))
	row := s.Of(styleRow, s.Gap(10))
	ui.Row().Style(top, s.Margin(4, 0, 0, 0)).Children(func() { heading("Changes") })
	ui.Dynamic(func() {
		report, problem := a.report.Get(), a.reviewProblem.Get()
		switch {
		case problem != "":
			ui.Text(problem).Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(4, 8))
			return
		case report.Root == "":
			ui.Text("Reading changes…").Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(4, 8))
			return
		}
		added, removed, partial := 0, 0, false
		for _, f := range report.Files {
			plus, minus := diffStat(f.Diff)
			added, removed, partial = added+plus, removed+minus, partial || f.Truncated
		}
		hint := "View uncommitted changes"
		if partial {
			hint += ". Large ones are counted only in part"
		}
		name := a.projectName(a.projectOf(a.current.Get(), report.Root))
		if report.Branch != "" {
			name += " · " + report.Branch
		}
		ui.Row().Label("Uncommitted changes").Role(ui.RoleButton).Tooltip(name + "\n" + hint).Style(row).OnClick(func() {
			leave()
			a.showReview()
		}).Children(func() {
			sfIcon(iconBranch, colText).Style(square(15))
			fadedText(name)
			ui.Text("+"+grouped(added)).Style(s.FontSize(13), s.TextColor(colGreen), s.NoShrink(true))
			ui.Text("-"+grouped(removed)).Style(s.FontSize(13), s.TextColor(colRed), s.NoShrink(true), s.Margin(0, 0, 0, -6))
		})
	})
	c := a.current.Peek()
	ui.Row().Style(top, s.Margin(10, 0, 0, 0)).Children(func() {
		heading("Sources")
		iconButton(iconPlus, "Add a source", 14, func() {
			leave()
			a.attachFiles(c)
		})
	})
	all := ui.NewSignal(false)
	ui.Dynamic(func() {
		sources := c.sources()
		if len(sources) == 0 {
			ui.Text("Files you attach appear here").Style(s.FontSize(13), s.TextColor(colFaint), s.Padding(4, 8))
			return
		}
		shown := sources
		if !all.Get() && len(sources) > shownSources {
			shown = sources[:shownSources]
		}
		for _, name := range shown {
			ui.Row().Tooltip(name).Style(row, s.Cursor(s.CursorDefault), s.Hover(s.Background(s.Transparent))).Children(func() {
				sfIcon(iconAttach, colMuted).Style(square(14))
				fadedText(name)
			})
		}
		if len(shown) < len(sources) {
			ui.Row().Label("View all sources").Role(ui.RoleButton).Style(row, s.TextColor(colMuted)).OnClick(func() { all.Set(true) }).Children(func() {
				ui.Textf("View all %d", len(sources)).Style(s.FontSize(14))
			})
		}
	})
}

// projectOf is the project a chat is listed under. The chat may work in a
// checkout of its own, whose folder has a generated name.
func (a *app) projectOf(c *chat, folder string) string {
	for _, t := range a.threads.Get() {
		if t.ID == c.id.Get() {
			return t.Project
		}
	}
	return folder
}

// sources names the files sent in the chat, the latest first.
func (c *chat) sources() []string {
	var names []string
	for _, t := range slices.Backward(c.turns.Get()) {
		sent := t.files
		if saved := t.sentFiles.Get(); len(saved) > 0 {
			sent = attachmentNames(saved)
		}
		for _, name := range sent {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

func attachmentNames(files []runtime.AttachmentItem) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return names
}

// grouped writes a count as 9,446.
func grouped(n int) string {
	digits := strconv.Itoa(n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}
