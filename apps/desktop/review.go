package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/cheetahbyte/project-callosum/internal/review"
)

// reviewSpace is the width of the changes beside a chat, at most what leaves
// the chat usable.
func reviewSpace(window float32) float32 {
	return min(max(reviewWidth, window*0.383), max(0, window-minChatWidth))
}

// reviewPane is what the parts of the changes beside a chat share.
type reviewPane struct {
	*app
	rows      map[string]reviewFile
	collapsed *ui.Signal[bool]
}

func (p *reviewPane) files() bool {
	return !p.reviewLoading.Get() && p.reviewProblem.Get() == "" && len(p.report.Get().Files) > 0
}

func (p *reviewPane) wide() bool {
	return p.files() && reviewSpace(p.ui.Size().Get().Width) >= reviewTreeFrom
}

func (a *app) reviewView() {
	size := ui.Current().Size()
	p := &reviewPane{app: a, rows: map[string]reviewFile{}, collapsed: ui.NewSignal(false)}
	line := func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.NoShrink(true), s.Background(colBorder))
	}
	ui.Column().Style(s.Dynamic(func() s.Attr { return s.Width(reviewSpace(size.Get().Width)) }),
		s.NoShrink(true), s.Height(s.Fill), s.Background(colCanvas), s.BorderWidth(0, 0, 0, 0.5), s.BorderColor(colBorder)).Children(func() {
		p.tab()
		line()
		p.bar()
		line()
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 8, 16, 8), s.Gap(1)).Children(func() { ui.Dynamic(p.diffs) })
			})
			ui.Show(p.wide, p.tree)
		})
	})
}

func (p *reviewPane) tab() {
	ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Padding(0, 10, 0, 8), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Height(28), s.Width(230), s.MinWidth(0), s.Padding(0, 6, 0, 10), s.Gap(7), s.Radius(9), s.Align(s.Center), s.Background(colControl)).Children(func() {
			sfIcon(iconChanges, colText).Style(square(16))
			ui.Text("Changes").Style(s.FontSize(14), s.Grow(1))
			iconButton(iconClose, "Close changes", 10, p.toggleReview).Style(square(20))
		})
		ui.Box().Style(s.Grow(1))
		iconButton(iconPanel, "Hide review", 16, p.toggleReview).Style(s.Radius(14), s.Background(colControl))
	})
}

func (p *reviewPane) bar() {
	ui.Row().Style(s.Width(s.Fill), s.Height(48), s.NoShrink(true), s.Padding(0, 12, 0, 16), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text("Uncommitted").Style(s.FontSize(13), s.NoShrink(true))
		ui.Show(p.files, func() { ui.Dynamic(p.total) })
		ui.Text(func() string { return p.report.Get().Branch }).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		ui.Show(p.reviewLoading, func() { ui.Spinner().Style(square(13)) })
		ui.Show(func() bool { return p.files() && !p.wide() }, func() {
			ui.PopoverMenuButton("Changed files", func(m *ui.Menu) {
				for _, f := range p.report.Peek().Files {
					m.Item("Jump to " + f.Path).OnClick(func() { p.rows[f.Path].show() })
				}
			})
		})
		ui.Show(p.files, p.collapseButton)
		iconButton(iconRefresh, "Refresh changes", 14, p.loadReview)
	})
}

func (p *reviewPane) total() {
	added, removed := 0, 0
	for _, f := range p.report.Get().Files {
		plus, minus := diffStat(f.Diff)
		added, removed = added+plus, removed+minus
	}
	diffCounts(added, removed)
}

func (p *reviewPane) collapseButton() {
	ui.Row().Label(func() string {
		if p.collapsed.Get() {
			return "Expand all diffs"
		}
		return "Collapse all diffs"
	}).Role(ui.RoleButton).Style(styleIconButton).OnClick(func() {
		p.collapsed.Set(!p.collapsed.Peek())
		for _, row := range p.rows {
			row.open.Set(!p.collapsed.Peek())
		}
	}).Children(func() {
		sfIcon(iconForward, colMuted).Style(square(11), s.When(func() bool { return !p.collapsed.Get() }, s.Rotate(90)))
	})
}

func (p *reviewPane) diffs() {
	clear(p.rows)
	report, problem := p.report.Get(), p.reviewProblem.Get()
	switch {
	case problem != "":
		reviewNote(problem)
	case p.reviewLoading.Get():
		reviewNote("Loading changes…")
	case report.Root != "" && len(report.Files) == 0:
		reviewNote("No uncommitted changes")
	default:
		for i, f := range report.Files {
			p.rows[f.Path] = fileView(f, !p.collapsed.Peek() && i < openDiffs)
		}
	}
}

func (p *reviewPane) tree() {
	ui.ScrollView().Style(s.Width(249), s.NoShrink(true), s.Height(s.Fill), s.BorderWidth(0, 0, 0, 0.5), s.BorderColor(colBorder)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 4, 16, 4)).Children(func() {
			ui.Text("Changed files").Style(s.FontSize(14), s.Padding(7, 8, 6, 12))
			ui.Dynamic(func() {
				for _, f := range p.report.Get().Files {
					added, removed := diffStat(f.Diff)
					ui.Row().Label("Jump to "+f.Path).Role(ui.RoleButton).Tooltip(f.Path).Style(styleRow, s.Height(28), s.Gap(6)).OnClick(func() { p.rows[f.Path].show() }).Children(func() {
						pathText(f.Path)
						diffCounts(added, removed)
					})
				}
			})
		})
	})
}

const (
	reviewTreeFrom = 760
	// openDiffs bounds the diffs laid out at once.
	openDiffs = 25
)

type reviewFile struct {
	open *ui.Signal[bool]
	row  ui.Element
}

func (f reviewFile) show() {
	if f.open != nil {
		f.open.Set(true)
		f.row.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start})
	}
}

func diffCounts(added, removed int) {
	ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
		ui.Textf("+%d", added).Style(s.FontSize(13), s.TextColor(colGreen))
		ui.Textf("-%d", removed).Style(s.FontSize(13), s.TextColor(colRed))
	})
}

func reviewNote(text string) {
	ui.Text(text).Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(8))
}

func fileView(f review.File, shown bool) reviewFile {
	open := ui.NewSignal(shown)
	added, removed := diffStat(f.Diff)
	row := ui.Row().Label(f.Path).Tooltip(f.Path).Style(styleRow, s.Height(36)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		sfIcon(iconForward, colMuted).Style(square(10), s.When(open, s.Rotate(90)))
		pathText(f.Path)
		diffCounts(added, removed)
	})
	ui.Show(open, func() {
		patches, err := editor.ParsePatch(f.Diff)
		if err != nil || len(patches) == 0 {
			note := "No text changes to show"
			if f.Truncated {
				note = "This diff is too large to show"
			}
			reviewNote(note)
			return
		}
		diff := &editor.DiffState{Layout: editor.DiffUnified, FitContent: true, Wrap: true}
		diff.SetPatch(patches[0])
		editor.DiffView(diff).Style(s.Width(s.Fill), s.Radius(8), s.Margin(2, 0, 10, 0))
		if f.Truncated {
			reviewNote("Only the first part is shown")
		}
	})
	return reviewFile{open: open, row: row}
}

func diffStat(diff string) (added, removed int) {
	inHunk := false
	for line := range strings.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case strings.HasPrefix(line, "diff --git"):
			inHunk = false
		case inHunk && line[0] == '+':
			added++
		case inHunk && line[0] == '-':
			removed++
		}
	}
	return added, removed
}

func (a *app) sidebarReview() {
	ui.Row().Label("Code Review").Role(ui.RoleButton).Tooltip("Review checkout changes (⇧⌘R)").
		Style(styleRow, s.When(a.reviewOpen, styleRowSelected)).OnClick(a.toggleReview).Children(func() {
		sfIcon(iconReview, colText).Style(square(16))
		ui.Text("Code Review").Style(styleRowText)
		ui.Show(func() bool {
			return a.reviewOpen.Get() && !a.reviewLoading.Get() && a.reviewProblem.Get() == "" && len(a.report.Get().Files) > 0
		}, func() {
			ui.Text(func() string { return fmt.Sprint(len(a.report.Get().Files)) }).Style(s.FontSize(12), s.TextColor(colMuted))
		})
	})
}
