package main

import (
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
	skippedAnswer    = "The user skipped this question. Use your own judgment."
)

// question is one an assistant waits for, with the reply being prepared.
type question struct {
	runtime.UserQuestion
	option  *ui.Signal[string]
	custom  *ui.Signal[string]
	sending *ui.Signal[bool]
	closed  *ui.Signal[bool] // the card is put away; the question still waits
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

func newQuestion(q runtime.UserQuestion) *question {
	return &question{UserQuestion: q, option: ui.NewSignal(""), custom: ui.NewSignal(""), sending: ui.NewSignal(false), closed: ui.NewSignal(false), problem: ui.NewSignal("")}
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
		next[i] = newQuestion(w)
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
	list := slices.DeleteFunc(slices.Clone(a.questions.Get()), func(q *question) bool {
		return q.ConversationID != id && q.CodingConversationID != id
	})
	if at := slices.IndexFunc(list, func(q *question) bool { return q.ID == c.asked }); at > 0 {
		chosen := list[at]
		list = slices.Insert(slices.Delete(list, at, at+1), 0, chosen)
	}
	return list
}

func (a *app) answer(q *question) {
	reply := runtime.UserAnswer{Custom: strings.TrimSpace(q.custom.Peek())}
	if reply.Custom == "" {
		reply.OptionID = q.option.Peek()
	}
	if reply != (runtime.UserAnswer{}) {
		a.reply(q, reply)
	}
}

// skip lets the assistant go on without a decision. It gets this as the answer.
func (a *app) skip(q *question) {
	a.reply(q, runtime.UserAnswer{Custom: skippedAnswer})
}

func (a *app) reply(q *question, reply runtime.UserAnswer) {
	if q.sending.Peek() {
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
			a.refreshRecords()
		})
	}()
}

func (a *app) questionsView(c *chat) {
	waiting := ui.NewMemoFunc(func() []*question {
		return slices.DeleteFunc(a.questionsOf(c), func(q *question) bool { return q.closed.Get() })
	}, slices.Equal)
	ui.Show(func() bool { return len(waiting.Get()) > 0 }, func() {
		questionKeys(func() *question { return waiting.Peek()[0] }, a.answer)
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(460), s.Margin(0, 0, 8, 0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.For(waiting, func(q *question) string { return q.ID }, func(q *question) {
					questionCard(q, func() { a.answer(q) }, func() { a.skip(q) })
				})
			})
		})
	})
}

// reopenQuestions shows the closed cards of a chat again.
func (a *app) reopenQuestions(c *chat) {
	for _, q := range a.questionsOf(c) {
		q.closed.Set(false)
	}
}

func (q *question) ready() bool {
	return !q.sending.Get() && (q.option.Get() != "" || strings.TrimSpace(q.custom.Get()) != "")
}

// questionKeys chooses an option by its number and sends it with Return, unless
// a text field has the focus.
func questionKeys(current func() *question, submit func(*question)) {
	for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6} {
		ui.Shortcut(0, key, func() {
			if q := current(); i < len(q.Options) {
				q.choose(q.Options[i].ID)
			}
		})
	}
	ui.Shortcut(0, ui.KeyEnter, func() { submit(current()) })
}

func questionCard(q *question, submit, skip func()) {
	ui.Column().Label("Question").Style(s.Width(s.Fill), s.Padding(17), s.Gap(14), s.Radius(20), s.Background(colQuestion), s.BorderWidth(1), s.BorderColor(colOutline)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(20), s.Align(s.Center), s.Gap(9), s.TextColor(colMuted)).Children(func() {
			iconView(iconQuestion, colText).Style(square(16))
			title := "Question"
			if q.Project != "" {
				title += " about " + q.Project
			}
			ui.Text(title).Style(s.FontSize(13.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			iconButton(iconClose, "Close question", 15, func() { q.closed.Set(true) })
		})
		ui.Text(q.Question).Selectable().Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.LineHeight(1.45))
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for i, option := range q.Options {
				q.optionView(i+1, option)
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Width(20), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colMuted)).Children(func() {
				iconView(iconPencil, colText).Style(square(16))
			})
			ui.TextArea(q.custom).Placeholder("Or write your own response").Lines(1, 5).OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					submit()
					return true
				}
				return false
			}).Label("Your own response").Style(styleField, s.Grow(1), s.MinWidth(0), s.MinHeight(28), s.Padding(4, 0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(13.5), s.Focused(s.BorderWidth(0)))
			pill := s.Of(s.Height(28), s.Padding(0, 9), s.Radius(14), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(1), s.BorderColor(colOutline))
			ui.Box().Label("Skip question").Role(ui.RoleButton).Style(pill, s.Hover(s.Background(colOutline))).OnClick(skip).Children(func() {
				ui.Text("Skip").Style(s.FontSize(13.5), s.FontWeight(s.Medium))
			})
			ui.Box().Label("Send answer").Role(ui.RoleButton).Style(pill, s.Background(colText), s.TextColor(colCanvas), s.When(func() bool { return !q.ready() }, s.Background(colDisabled), s.TextColor(colDisabledText))).
				OnClick(submit).Children(func() {
				ui.Text("Send").Style(s.FontSize(13.5), s.FontWeight(s.Medium))
			})
		})
		ui.Show(func() bool { return q.problem.Get() != "" }, func() {
			ui.Text(q.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed))
		})
	})
}

func (q *question) choose(option string) {
	q.custom.Set("")
	q.option.Set(option)
}

// optionView never preselects the recommended option. Writing an answer
// replaces the choice.
func (q *question) optionView(number int, option runtime.QuestionOption) {
	chosen := func() bool { return q.option.Get() == option.ID && strings.TrimSpace(q.custom.Get()) == "" }
	ui.Row().Label("Option "+option.Label).Role(ui.RoleRadio).Checked(chosen).Style(s.AlignSelf(s.Stretch), s.Margin(0, -8), s.Padding(6, 8), s.Gap(8), s.Align(s.Start), s.Radius(10), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colComposer)), s.When(chosen, s.Background(colOutline), s.Hover(s.Background(colOutline)))).
		OnClick(func() { q.choose(option.ID) }).Children(func() {
		ui.Box().Style(square(20), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.BorderWidth(1), s.BorderColor(colOutline), s.Background(colComposer), s.TextColor(colMuted),
			s.When(chosen, s.Background(colText), s.BorderColor(colText), s.TextColor(colCanvas))).Children(func() {
			ui.Textf("%d", number).Style(s.FontSize(12))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(option.Label).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.LineHeight(1.48))
			if q.Recommended == option.ID {
				ui.Text("Recommended: "+q.Reason).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(colMuted))
			}
			if option.Preview != "" {
				ui.Text(option.Preview).Style(s.Width(s.Fill), s.Margin(3, 0, 2, 0), s.Padding(8, 10), s.Radius(8), s.Background(colSidebar), s.FontSize(12), s.LineHeight(1.45), s.Font("Menlo"), s.TextColor(colSecondary))
			}
		})
	})
}
