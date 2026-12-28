//go:build preview

// The preview shows the question card in a window of its own with made-up
// questions. It reads and writes nothing: go run -tags preview ./apps/desktop
package main

import (
	"log"
	"os"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var mockQuestions = []runtime.UserQuestion{
	{
		ID: "clock", Assistant: "callo", Question: "Was möchtest du als Nächstes auf deiner AWTRIX-Uhr sehen?",
		Options: []runtime.QuestionOption{
			{ID: "weather", Label: "Außentemperatur mit Wettersymbol"}, {ID: "mail", Label: "Neue E-Mails mit Absender"},
			{ID: "calendar", Label: "Nächster Kalendertermin"}, {ID: "music", Label: "Spotify mit Fortschrittsbalken"},
		},
	},
	{
		ID: "layout", Assistant: "callo", Project: "project-callosum", Question: "How should finished work appear in the sidebar?",
		Options: []runtime.QuestionOption{
			{ID: "badge", Label: "A badge on the project", Preview: "▸ project-callosum      2\n▸ bot-mascot"},
			{ID: "list", Label: "A separate Finished section", Preview: "Finished\n  Model picker\n  Sidebar refresh"},
			{ID: "none", Label: "Only in my chat"},
		},
		Recommended: "badge", Reason: "You see it without another section to scroll past.",
	},
	{
		ID: "branch", Assistant: "callo", Question: "The tests pass. What should I do with the branch?",
		Options: []runtime.QuestionOption{{ID: "merge", Label: "Merge it into main"}, {ID: "keep", Label: "Leave it for my review"}},
	},
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "events" {
		if err := previewEvents(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "live" || os.Args[1] == "workspaces" || os.Args[1] == "today" || os.Args[1] == "files") {
		if err := livePreview(os.Args[1]); err != nil {
			log.Fatal(err)
		}
		return
	}
	at, last := ui.NewSignal(0), ui.NewSignal("")
	var shown *question
	next := func(result string) {
		last.Set(result)
		at.Set(at.Peek() + 1)
	}
	submit := func(q *question) {
		answer := strings.TrimSpace(q.custom.Peek())
		for _, option := range q.Options {
			if answer == "" && option.ID == q.option.Peek() {
				answer = option.Label
			}
		}
		if answer != "" {
			next("Sent: " + answer)
		}
	}
	view := func() {
		c := ui.Current()
		c.SetTheme(appTheme(true))
		c.Root().Style(s.Background(colCanvas), s.TextColor(colText))
		questionKeys(func() *question { return shown }, submit)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true))
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(4, 20, 20, 20)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth), s.Gap(12)).Children(func() {
						ui.Dynamic(func() {
							q := newQuestion(mockQuestions[at.Get()%len(mockQuestions)])
							shown = q
							ui.Show(func() bool { return !q.closed.Get() }, func() {
								questionCard(q, func() { submit(q) }, func() { next("Skipped") })
							}, func() {
								ui.Text("Closed. Click to open it again.").Style(s.FontSize(13), s.TextColor(colMuted), s.Cursor(s.CursorPointer)).OnClick(func() { q.closed.Set(false) })
							})
						})
						ui.Text(last).Style(s.AlignSelf(s.Center), s.FontSize(12), s.TextColor(colMuted))
					})
				})
			})
		})
	}
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title: "Question preview", Width: 776, Height: 560, MinWidth: 380, MinHeight: 320,
			TitleBarStyle: mygo.TitleBarHiddenInset, TitleBarHeight: topBarHeight, Content: ui.View(view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
