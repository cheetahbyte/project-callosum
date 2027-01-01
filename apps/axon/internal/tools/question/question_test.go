package question

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

type scripted struct {
	replies []core.Reply
	errs    []error
	asked   []core.Prompt
}

func (s *scripted) Ask(_ context.Context, p core.Prompt) (core.Reply, error) {
	i := len(s.asked)
	s.asked = append(s.asked, p)
	if i < len(s.errs) && s.errs[i] != nil {
		var r core.Reply
		if i < len(s.replies) {
			r = s.replies[i]
		}
		return r, s.errs[i]
	}
	return s.replies[i], nil
}

const args = `{"questions":[
 {"question":"Pick one","header":"One","options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]},
 {"question":"Pick many","header":"Many","multiSelect":true,"options":[{"label":"X","description":"x"},{"label":"Y","description":"y"}]},
 {"question":"Free","header":"Free","options":[{"label":"P","description":"p"},{"label":"Q","description":"q"}]}
],"finalQuestion":"Notes?"}`

func run(ctx context.Context, u core.User) core.ToolResult {
	return askTool{}.Run(ctx, core.ToolEnv{User: u}, json.RawMessage(args))
}

func TestResultJSON(t *testing.T) {
	u := &scripted{replies: []core.Reply{{Selected: []int{1}}, {Selected: []int{0, 1}}, {Text: " mine "}, {Text: "  later "}}}
	res := run(context.Background(), u)
	want := `{"cancelled":false,"answers":[` +
		`{"questionIndex":0,"question":"Pick one","kind":"option","selected":["B"]},` +
		`{"questionIndex":1,"question":"Pick many","kind":"multi","selected":["X","Y"]},` +
		`{"questionIndex":2,"question":"Free","kind":"custom","selected":[],"text":"mine"}],` +
		`"additionalContext":{"question":"Notes?","text":"later"}}`
	if res.IsError || res.Blocks[0].Text != want {
		t.Fatalf("got %v %s\nwant %s", res.IsError, res.Blocks[0].Text, want)
	}
	if len(u.asked) != 4 || u.asked[1].Multi != true || len(u.asked[3].Choices) != 0 || u.asked[0].Header != "One" {
		t.Fatalf("prompts = %+v", u.asked)
	}
}

func TestOptionNotesByLabel(t *testing.T) {
	u := &scripted{replies: []core.Reply{
		{Selected: []int{1}, Notes: map[int]string{1: " green ones "}},
		{Selected: []int{0, 1}, Notes: map[int]string{1: "y note", 0: "  "}},
		{Selected: []int{0}}, {},
	}}
	text := run(context.Background(), u).Blocks[0].Text
	var got struct {
		Answers []struct {
			Notes map[string]string `json:"notes"`
		} `json:"answers"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if n := got.Answers[0].Notes; len(n) != 1 || n["B"] != "green ones" {
		t.Fatalf("single notes %v in %s", n, text)
	}
	if n := got.Answers[1].Notes; len(n) != 1 || n["Y"] != "y note" {
		t.Fatalf("multi notes %v in %s", n, text)
	}
	if got.Answers[2].Notes != nil {
		t.Fatalf("notes without any: %s", text)
	}
}

func TestBlankNotesOmitted(t *testing.T) {
	u := &scripted{replies: []core.Reply{{Selected: []int{0}}, {Selected: []int{0}}, {Selected: []int{0}}, {Text: "  "}}}
	text := run(context.Background(), u).Blocks[0].Text
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["additionalContext"]; ok {
		t.Fatalf("additionalContext present: %s", text)
	}
}

func TestDismissedIsCancelledSuccess(t *testing.T) {
	u := &scripted{replies: make([]core.Reply, 4), errs: []error{nil, core.ErrDismissed}}
	res := run(context.Background(), u)
	if res.IsError || res.Blocks[0].Text != `{"cancelled":true,"answers":[]}` {
		t.Fatalf("got %v %s", res.IsError, res.Blocks[0].Text)
	}
}

func TestContextErrorIsAborted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	u := &scripted{replies: make([]core.Reply, 4), errs: []error{ctx.Err()}}
	res := run(ctx, u)
	if !res.IsError || res.Blocks[0].Text != "Operation aborted" {
		t.Fatalf("got %v %s", res.IsError, res.Blocks[0].Text)
	}
}

func TestBackRestoresAndChangesAnswer(t *testing.T) {
	u := &scripted{
		replies: []core.Reply{{Selected: []int{0}}, {}, {Selected: []int{1}}, {Selected: []int{0}}, {Selected: []int{1}}, {Text: "n"}},
		errs:    []error{nil, core.ErrBack},
	}
	text := run(context.Background(), u).Blocks[0].Text
	want := `{"cancelled":false,"answers":[` +
		`{"questionIndex":0,"question":"Pick one","kind":"option","selected":["B"]},` +
		`{"questionIndex":1,"question":"Pick many","kind":"multi","selected":["X"]},` +
		`{"questionIndex":2,"question":"Free","kind":"option","selected":["Q"]}],` +
		`"additionalContext":{"question":"Notes?","text":"n"}}`
	if text != want {
		t.Fatalf("got %s\nwant %s", text, want)
	}
	if len(u.asked) != 6 {
		t.Fatalf("asked %d prompts", len(u.asked))
	}
	if u.asked[0].Back || !u.asked[1].Back || u.asked[0].Prev != nil {
		t.Fatalf("first prompts = %+v", u.asked[:2])
	}
	if p := u.asked[2]; p.Header != "One" || p.Prev == nil || p.Prev.Selected[0] != 0 {
		t.Fatalf("back did not restore the first answer: %+v", p)
	}
	if u.asked[2].Step != 1 || u.asked[3].Step != 2 || u.asked[5].Step != 4 || u.asked[5].Steps != 4 {
		t.Fatalf("steps = %+v", u.asked)
	}
	if u.asked[5].Header != "Notes" || !u.asked[5].Back {
		t.Fatalf("notes prompt %+v", u.asked[5])
	}
}

func TestBackKeepsTheDraftOfTheStepLeft(t *testing.T) {
	draft := core.Reply{Selected: []int{1}, Notes: map[int]string{0: "x"}}
	u := &scripted{
		replies: []core.Reply{{Selected: []int{0}}, draft, {Selected: []int{0}}, {Selected: []int{1}}, {Selected: []int{0}}, {}},
		errs:    []error{nil, core.ErrBack},
	}
	run(context.Background(), u)
	if p := u.asked[3]; p.Header != "Many" || p.Prev == nil || !reflect.DeepEqual(*p.Prev, draft) {
		t.Fatalf("returning to the step left lost its draft: %+v", p.Prev)
	}
}
