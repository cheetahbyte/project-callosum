package rpc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

// questionReceipt retains no prompt or answer text. Receipts live for this
// driver's lifetime, so an old retry cannot resolve a later open question.
type questionReceipt struct {
	reason string
	digest [sha256.Size]byte
}

type resolutionResult struct {
	QuestionID string `json:"question_id"`
	Reason     string `json:"reason"`
	Duplicate  bool   `json:"duplicate"`
}

type question struct {
	frame       questionFrame
	id          string
	operationID string
	ctx         context.Context
	choiceCount int
	multi       bool
	back        bool
	result      chan answer
}

type answer struct {
	reply core.Reply
	err   error
}

type questionChoice struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type questionFrame struct {
	Type        string           `json:"type"`
	OperationID string           `json:"operation_id"`
	QuestionID  string           `json:"question_id"`
	Header      string           `json:"header"`
	Question    string           `json:"question"`
	Choices     []questionChoice `json:"choices"`
	Multi       bool             `json:"multi"`
	Step        int              `json:"step,omitempty"`
	Steps       int              `json:"steps,omitempty"`
	Back        bool             `json:"back,omitempty"`
	Previous    *previousAnswer  `json:"previous,omitempty"`
}

// previousAnswer is the answer given before to a question the user returned
// to: one of selected or text.
type previousAnswer struct {
	Selected []int          `json:"selected,omitempty"`
	Text     string         `json:"text,omitempty"`
	Notes    map[int]string `json:"notes,omitempty"`
}

type questionClosed struct {
	Type        string `json:"type"`
	OperationID string `json:"operation_id"`
	QuestionID  string `json:"question_id"`
	Reason      string `json:"reason"`
}

func (d *driver) Ask(ctx context.Context, p core.Prompt) (core.Reply, error) {
	d.mu.Lock()
	if err := ctx.Err(); err != nil {
		d.mu.Unlock()
		return core.Reply{}, err
	}
	if d.active == nil {
		d.mu.Unlock()
		return core.Reply{}, errors.New("no active operation for the question")
	}
	d.nextQ++
	q := &question{
		id: fmt.Sprintf("q%d", d.nextQ), operationID: d.active.id, ctx: ctx,
		choiceCount: len(p.Choices), multi: p.Multi, back: p.Back, result: make(chan answer, 1),
	}
	choices := make([]questionChoice, len(p.Choices))
	for i, c := range p.Choices {
		choices[i] = questionChoice(c)
	}
	frame := questionFrame{Type: "question", OperationID: q.operationID, QuestionID: q.id, Header: p.Header,
		Question: p.Question, Choices: choices, Multi: p.Multi, Step: p.Step, Steps: p.Steps, Back: p.Back}
	if p.Prev != nil {
		frame.Previous = &previousAnswer{Selected: slices.Clone(p.Prev.Selected), Text: p.Prev.Text, Notes: maps.Clone(p.Prev.Notes)}
	}
	q.frame = frame
	if !d.publish(frame) {
		d.mu.Unlock()
		return core.Reply{}, d.ctx.Err()
	}
	d.questions[q.id] = q
	opCtx := d.active.ctx
	d.mu.Unlock()

	select {
	case a := <-q.result:
		return a.reply, a.err
	case <-ctx.Done():
		d.cancelQuestion(q, ctx.Err())
	case <-opCtx.Done():
		d.cancelQuestion(q, opCtx.Err())
	}
	a := <-q.result
	return a.reply, a.err
}

func (d *driver) cancelQuestion(q *question, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.questions[q.id] != nil {
		d.closeQuestion(q, "cancelled", answer{err: err})
	}
}

func resolutionDigest(reason string, reply core.Reply) [sha256.Size]byte {
	// JSON sorts note keys and preserves selection order. Request IDs and JSON
	// spelling are deliberately not part of a resolution's identity.
	b, _ := json.Marshal(struct {
		Reason   string         `json:"reason"`
		Selected []int          `json:"selected,omitempty"`
		Text     string         `json:"text,omitempty"`
		Notes    map[int]string `json:"notes,omitempty"`
	}{reason, reply.Selected, reply.Text, reply.Notes})
	return sha256.Sum256(b)
}

func (d *driver) pendingQuestions() []questionFrame {
	frames := make([]questionFrame, 0, len(d.questions))
	for _, q := range d.questions {
		frames = append(frames, q.frame)
	}
	slices.SortFunc(frames, func(a, b questionFrame) int {
		if len(a.QuestionID) != len(b.QuestionID) {
			return len(a.QuestionID) - len(b.QuestionID)
		}
		return strings.Compare(a.QuestionID, b.QuestionID)
	})
	return frames
}

func (d *driver) closeQuestion(q *question, reason string, a answer) {
	if d.questionReceipts == nil {
		d.questionReceipts = make(map[string]questionReceipt)
	}
	d.questionReceipts[q.id] = questionReceipt{reason, resolutionDigest(reason, a.reply)}
	delete(d.questions, q.id)
	d.publish(questionClosed{"question_closed", q.operationID, q.id, reason})
	q.result <- a
}

func (d *driver) resolve(r request) *protocolError { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var id string
	var a answer
	reason := "dismissed"
	switch r.Method {
	case "dismiss":
		var p struct {
			QuestionID string `json:"question_id"`
		}
		if err := params(r.Params, &p); err != nil {
			return err
		}
		id, a.err = p.QuestionID, core.ErrDismissed
	case "back":
		// The draft is kept for the user's return; it need not make an answer.
		var p struct {
			QuestionID string         `json:"question_id"`
			Selected   []int          `json:"selected,omitempty"`
			Text       string         `json:"text,omitempty"`
			Notes      map[int]string `json:"notes,omitempty"`
		}
		if err := params(r.Params, &p); err != nil {
			return err
		}
		if len(p.Text) > maxText {
			return invalidParams("Draft text may not exceed 1 MiB.")
		}
		id, a.err, reason = p.QuestionID, core.ErrBack, "back"
		a.reply = core.Reply{Selected: p.Selected, Text: p.Text, Notes: p.Notes}
	default:
		var p struct {
			QuestionID string         `json:"question_id"`
			Selected   []int          `json:"selected,omitempty"`
			Text       *string        `json:"text,omitempty"`
			Notes      map[int]string `json:"notes,omitempty"`
		}
		if err := params(r.Params, &p); err != nil {
			return err
		}
		if (p.Text == nil) == (p.Selected == nil) {
			return invalidParams("Answer requires exactly one of selected or text.")
		}
		if p.Text != nil {
			if len(*p.Text) > maxText || strings.TrimSpace(*p.Text) == "" {
				return invalidParams("Answer text must be nonblank and may not exceed 1 MiB.")
			}
			a.reply.Text = *p.Text
		} else {
			a.reply.Selected = p.Selected
			a.reply.Notes = p.Notes
		}
		id = p.QuestionID
		reason = "answered"
	}
	if id == "" {
		return invalidParams("A question_id is required.")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if receipt, ok := d.questionReceipts[id]; ok {
		if receipt.reason == reason && receipt.digest == resolutionDigest(reason, a.reply) {
			d.replyLocked(r.ID, resolutionResult{id, reason, true}, nil)
			return nil
		}
		d.staleQuestionLocked(r.ID, receipt.reason)
		return nil
	}
	q := d.questions[id]
	if q == nil {
		d.staleQuestionLocked(r.ID, "unknown")
		return nil
	}
	if q.ctx.Err() != nil || d.active == nil || d.active.ctx.Err() != nil {
		d.staleQuestionLocked(r.ID, "cancelled")
		return nil
	}
	if errors.Is(a.err, core.ErrBack) && !q.back {
		return invalidParams("The question has no previous question to go back to.")
	}
	// A draft sent with back may have nothing selected; an answer may not.
	if (reason == "answered" && a.reply.Selected != nil || len(a.reply.Selected) > 0) && !q.validSelection(a.reply.Selected) {
		return invalidParams("Select valid choice indexes in strictly ascending order, and at most one for a single-choice question.")
	}
	if !q.validNotes(a.reply.Notes) {
		return invalidParams("Notes must be on valid choice indexes and may not exceed 1 MiB.")
	}
	if d.replyLocked(r.ID, resolutionResult{id, reason, false}, nil) {
		d.closeQuestion(q, reason, a)
	}
	return nil
}

func (d *driver) staleQuestionLocked(id int64, reason string) {
	d.replyLocked(id, nil, &protocolError{Code: "stale_question", Message: "The question is no longer open.", Reason: reason})
}

func (q *question) validSelection(indexes []int) bool {
	if len(indexes) == 0 || !q.multi && len(indexes) != 1 {
		return false
	}
	prev := -1
	for _, i := range indexes {
		if i <= prev || i >= q.choiceCount {
			return false
		}
		prev = i
	}
	return true
}

// validNotes reports whether every note is on one of the choices and the
// notes together stay within maxText.
func (q *question) validNotes(notes map[int]string) bool {
	size := 0
	for i, n := range notes {
		if i < 0 || i >= q.choiceCount {
			return false
		}
		size += len(n)
	}
	return size <= maxText
}
