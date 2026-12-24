package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/cheetahbyte/project-callosum/internal/review"
)

func (a *app) reviewView() {
	ui.Column().Style(s.Width(reviewWidth), s.NoShrink(true), s.Height(s.Fill), s.Background(colCanvas), s.BorderWidth(0, 0, 0, 1), s.BorderColor(colBorder)).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Padding(0, 10, 0, 20), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Changes").Style(s.FontSize(14), s.FontWeight(s.Medium))
			ui.Text(func() string { return a.report.Get().Branch }).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Show(a.reviewLoading, func() { ui.Spinner().Style(square(13)) })
			iconButton(iconRefresh, "Refresh changes", 15, a.loadReview)
			iconButton(iconPanel, "Hide review", 16, a.toggleReview)
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 12, 16, 12), s.Gap(1)).Children(func() {
				ui.Dynamic(func() {
					report, problem := a.report.Get(), a.reviewProblem.Get()
					switch {
					case problem != "":
						reviewNote(problem)
					case report.Root != "" && len(report.Files) == 0:
						reviewNote("No uncommitted changes")
					}
					for _, f := range report.Files {
						fileView(f)
					}
				})
			})
		})
	})
}

func reviewNote(text string) {
	ui.Text(text).Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(8))
}

func fileView(f review.File) {
	open := ui.NewSignal(false)
	added, removed := diffStat(f.Diff)
	ui.Row().Label(f.Path).Tooltip(f.Path).Style(styleRow).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		sfIcon(iconForward, colMuted).Style(square(13), s.TextColor(colMuted), s.When(open, s.Rotate(90)))
		ui.Text(f.Path).Style(styleRowText, s.FontSize(13))
		ui.Textf("+%d", added).Style(s.FontSize(12), s.TextColor(colGreen))
		ui.Textf("−%d", removed).Style(s.FontSize(12), s.TextColor(colRed))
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
