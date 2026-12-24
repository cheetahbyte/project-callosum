package main

import (
	"cmp"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	questionPollBusy = 2 * time.Second
	questionPollIdle = 10 * time.Second
)

// question is one an assistant waits for, with the reply being prepared.
type question struct {
	runtime.UserQuestion
	option  *ui.Signal[string]
	custom  *ui.Signal[string]
	sending *ui.Signal[bool]
	problem *ui.Signal[string]
}

// poll is a read repeated on a timer, one at a time. History can be briefly
// busy, and the next read makes up for it, so only repeated failures count.
type poll struct {
	reading  bool
	failures int
}

// done ends a read and reports whether its error is to be shown.
func (p *poll) done(err error) bool {
	p.reading = false
	if err == nil {
		p.failures = 0
		return false
	}
	p.failures++
	return p.failures == 3
}

func (a *app) pollQuestions() {
	a.refreshQuestions()
	wait := questionPollIdle
	if a.anyLive() || a.anyWork() || len(a.questions.Peek()) > 0 {
		wait = questionPollBusy
	}
	a.ui.After(wait, a.pollQuestions)
}

// anyWork reports whether work an assistant started may still be going.
func (a *app) anyWork() bool {
	for _, c := range a.helpers {
		for _, t := range c.turns.Peek() {
			if slices.ContainsFunc(t.work.Peek(), func(w runtime.ProjectWorkItem) bool { return w.Outcome == "running" }) {
				return true
			}
		}
	}
	return false
}

func (a *app) refreshQuestions() {
	if a.questionsPoll.reading {
		return
	}
	a.questionsPoll.reading = true
	n := a.questionsN
	go func() {
		waiting, err := a.back.questions(a.ctx)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if a.questionsPoll.done(err) {
				a.notice.Set("Could not read waiting questions: " + err.Error())
			}
			if err == nil && n == a.questionsN {
				a.takeQuestions(waiting)
			}
		})
	}()
}

// takeQuestions keeps the reply being prepared for a question still waiting.
func (a *app) takeQuestions(waiting []runtime.UserQuestion) {
	shown := a.questions.Peek()
	next := make([]*question, len(waiting))
	for i, w := range waiting {
		if at := slices.IndexFunc(shown, func(q *question) bool { return reflect.DeepEqual(q.UserQuestion, w) }); at >= 0 {
			next[i] = shown[at]
			continue
		}
		next[i] = &question{UserQuestion: w, option: ui.NewSignal(""), custom: ui.NewSignal(""), sending: ui.NewSignal(false), problem: ui.NewSignal("")}
	}
	a.questions.Set(next)
}

// questionsOf follows the questions of a chat: its own, and those of work it
// started. The chat of that work shows them too.
func (a *app) questionsOf(c *chat) []*question {
	id := c.id.Get()
	if id == "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(a.questions.Get()), func(q *question) bool {
		return q.ConversationID != id && q.CodingConversationID != id
	})
}

func (a *app) answer(q *question) {
	reply := runtime.UserAnswer{Custom: strings.TrimSpace(q.custom.Peek())}
	if reply.Custom == "" {
		reply.OptionID = q.option.Peek()
	}
	if reply == (runtime.UserAnswer{}) || q.sending.Peek() {
		return
	}
	q.sending.Set(true)
	q.problem.Set("")
	go func() {
		err := a.back.answer(a.ctx, q.ID, reply)
		a.ui.Post(func() {
			q.sending.Set(false)
			switch {
			case errors.Is(err, runtime.ErrQuestionUnavailable):
				a.notice.Set("Your answer was not used: the question was answered elsewhere, or the work asking it ended.")
			case err != nil:
				q.problem.Set("Could not send your answer: " + err.Error())
				return
			}
			a.questionsN++ // a read begun before the answer still has the question
			a.questions.Set(slices.DeleteFunc(slices.Clone(a.questions.Peek()), func(x *question) bool { return x == q }))
		})
	}()
}

func (a *app) questionsView(c *chat) {
	waiting := ui.NewMemoFunc(func() []*question { return a.questionsOf(c) }, slices.Equal)
	ui.Show(func() bool { return len(waiting.Get()) > 0 }, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(420), s.Margin(0, 0, 8, 0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.For(waiting, func(q *question) string { return q.ID }, func(q *question) { a.questionCard(c, q) })
			})
		})
	})
}

func (a *app) questionCard(c *chat, q *question) {
	fill, mark := colText, colCanvas
	if c.assistant != "" {
		fill, mark = bubbleColor(c.look), s.Hex("#FFFFFF")
	}
	ui.Column().Label("Question").Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(18), s.Background(colReply), s.BorderWidth(1), s.BorderColor(colOutline)).Children(func() {
		from := cmp.Or(q.Assistant, "The assistant") + " asks"
		if q.Project != "" {
			from += " about " + q.Project
		}
		ui.Text(from).Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Text(q.Question).Selectable().Style(s.FontSize(14), s.FontWeight(s.Semibold), s.LineHeight(1.43))
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, option := range q.Options {
				q.optionView(option, fill)
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(8)).Children(func() {
			ui.TextArea(q.custom).Placeholder("Or write your own answer").Lines(1, 5).OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					a.answer(q)
					return true
				}
				return false
			}).Label("Your own answer").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(32), s.Padding(7, 12), s.Radius(12), s.Background(colComposer), s.BorderWidth(0), s.FontSize(14), s.Focused(s.BorderWidth(0)))
			ready := ui.NewMemo(func() bool {
				return !q.sending.Get() && (q.option.Get() != "" || strings.TrimSpace(q.custom.Get()) != "")
			})
			ui.Box().Label("Answer").Role(ui.RoleButton).Style(s.Height(32), s.Padding(0, 14), s.Radius(12), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(fill), s.TextColor(mark), s.When(func() bool { return !ready.Get() }, s.Background(fill.Mix(colReply, 0.55)))).
				OnClick(func() { a.answer(q) }).Children(func() {
				ui.Text("Answer").Style(s.FontSize(13), s.FontWeight(s.Medium))
			})
		})
		ui.Show(func() bool { return q.problem.Get() != "" }, func() {
			ui.Text(q.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed))
		})
	})
}

// optionView never preselects the recommended option. Writing an answer
// replaces the choice.
func (q *question) optionView(option runtime.QuestionOption, accent s.Color) {
	chosen := func() bool { return q.option.Get() == option.ID && strings.TrimSpace(q.custom.Get()) == "" }
	ui.Row().Label("Option "+option.Label).Role(ui.RoleRadio).Checked(chosen).Style(s.Width(s.Fill), s.Padding(9, 12), s.Gap(10), s.Align(s.Start), s.Radius(12), s.Background(colStrip), s.BorderWidth(1),
		s.BorderColor(colOutline), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected)), s.When(chosen, s.BorderColor(accent), s.Background(colSelected))).
		OnClick(func() {
			q.custom.Set("")
			q.option.Set(option.ID)
		}).Children(func() {
		ui.Box().Style(square(16), s.Margin(2, 0, 0, 0), s.Radius(8), s.BorderWidth(1.5), s.BorderColor(colMuted), s.When(chosen, s.BorderWidth(5), s.BorderColor(accent), s.Background(s.Hex("#FFFFFF"))))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(option.Label).Style(s.FontSize(14), s.LineHeight(1.43))
			if q.Recommended == option.ID {
				ui.Text("Recommended: "+q.Reason).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(colMuted))
			}
			if option.Preview != "" {
				ui.Text(option.Preview).Style(s.Width(s.Fill), s.Margin(4, 0, 0, 0), s.Padding(8, 10), s.Radius(8), s.Background(colCanvas), s.FontSize(12), s.LineHeight(1.45), s.Font("Menlo"), s.TextColor(colSecondary))
			}
		})
	})
}
