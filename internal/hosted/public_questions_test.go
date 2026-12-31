//go:build darwin || linux

package hosted_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const askWhichDay = `{"question":"Which day?","options":[{"id":"mon","label":"Monday","preview":"Early"},{"id":"fri","label":"Friday"}],"recommended":"fri","reason":"More time"}`

func offersQuestions(r somawire.Request) bool {
	for _, tool := range r.Tools {
		if tool.Name == "ask_user" {
			return true
		}
	}
	return false
}

func TestPublicClientAnswersARunsQuestionOnce(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("ask", "ask_user", askWhichDay)
			return
		}
		s.answer("Friday it is.")
	})
	var offered []bool
	var answered string
	e.f.request = func(r somawire.Request) {
		offered = append(offered, offersQuestions(r))
		for _, m := range r.Messages {
			if m.Role == soma.RoleTool {
				answered = dump(m)
			}
		}
	}
	e.serve(e.runtime(runtime.Seams{}))
	c, other := e.open(ctx, callosum.Options{}), e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-ask", Prompt: "Plan", Questions: true}).Run

	q, err := c.AwaitQuestion(ctx, run.RunID)
	if err != nil {
		t.Fatalf("AwaitQuestion: %v", err)
	}
	if q.RunID != run.RunID || q.ConversationID != run.ConversationID || q.Text != "Which day?" || q.Recommended != "fri" || q.Reason != "More time" ||
		len(q.Options) != 2 || q.Options[0] != (callosum.QuestionOption{ID: "mon", Label: "Monday", Preview: "Early"}) {
		t.Fatalf("question = %s", dump(q))
	}
	waiting, err := other.Questions(ctx)
	if err != nil || len(waiting) != 1 || waiting[0].ID != q.ID {
		t.Errorf("another client sees %s, %v; want the same question", dump(waiting), err)
	}
	if err = c.Answer(ctx, q.ID, callosum.Answer{OptionID: "sun"}); !callosum.IsCode(err, callosum.CodeInvalidRequest) {
		t.Errorf("an unknown option = %v, want %s", err, callosum.CodeInvalidRequest)
	}
	if err = other.Answer(ctx, q.ID, callosum.Answer{OptionID: "fri"}); err != nil {
		t.Fatal(err)
	}
	if err = c.Answer(ctx, q.ID, callosum.Answer{Custom: "Never"}); !callosum.IsCode(err, callosum.CodeQuestionUnavailable) {
		t.Errorf("a second answer = %v, want %s", err, callosum.CodeQuestionUnavailable)
	}
	var s screen
	if err = s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s, run.RunID, "Friday it is.", "completed")
	if len(offered) != 2 || !offered[0] || !strings.Contains(answered, "fri") {
		t.Errorf("model was offered questions %v and got %s", offered, answered)
	}
	if _, err = c.AwaitQuestion(ctx, run.RunID); !errors.Is(err, callosum.ErrNoQuestion) {
		t.Errorf("AwaitQuestion of an ended run = %v, want ErrNoQuestion", err)
	}
}

func TestQuestionsAreOptInAndEndWithTheirRun(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.answer("No questions.")
			return
		}
		s.toolCall("ask", "ask_user", askWhichDay)
	})
	var offered []bool
	e.f.request = func(r somawire.Request) { offered = append(offered, offersQuestions(r)) }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	plain := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-plain", Prompt: "Plan"}).Run
	var s screen
	if err := s.follow(ctx, c, plain.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}

	asking := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-ask", Prompt: "Plan", Questions: true, ConversationID: plain.ConversationID}).Run
	q, err := c.AwaitQuestion(ctx, asking.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(offered) != 2 || offered[0] || !offered[1] {
		t.Errorf("questions offered = %v, want them only where the start asked", offered)
	}
	side := client.New(e.path)
	_, err = side.Start(ctx, wire.StartRequest{RequestID: "req-side", Prompt: "Why?", AskDuring: asking.RunID, Questions: true})
	wantCode(t, "questions on a side question", err, wire.CodeInvalidRequest)

	if _, err = c.Cancel(ctx, asking.RunID); err != nil {
		t.Fatal(err)
	}
	var stopped screen
	if err = stopped.follow(ctx, c, asking.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if err = c.Answer(ctx, q.ID, callosum.Answer{OptionID: "fri"}); !callosum.IsCode(err, callosum.CodeQuestionUnavailable) {
		t.Errorf("answering a stopped run = %v, want %s", err, callosum.CodeQuestionUnavailable)
	}
	if waiting, readErr := c.Questions(ctx); readErr != nil || len(waiting) != 0 {
		t.Errorf("waiting = %s, %v; want none", dump(waiting), readErr)
	}
}

func TestPairedClientCannotLetAnOrdinaryRunAsk(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, nil)
	h := e.servePersonal()
	phone := remoteClient(t, h.base, e.pairDevice(ctx, "phone"))
	_, err := phone.Start(ctx, wire.StartRequest{RequestID: "req", Prompt: "Plan", Questions: true})
	wantCode(t, "questions from a paired client", err, wire.CodeInvalidRequest)
}

func TestPublicClientDiscoversModelsAndPartialFailures(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	e.f.other = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(somawire.HeaderProtocol, "2")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/upstreams":
			_, _ = w.Write([]byte(`{"upstreams":["scripted","broken"]}`))
		case r.URL.Query().Get("upstream") == "scripted":
			_, _ = w.Write([]byte(`{"models":[{"id":"test-model","thinking":["off","low"]}]}`))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}
	e.serve(e.runtime(runtime.Seams{}))
	catalog, err := e.open(ctx, callosum.Options{}).Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Upstreams) != 2 || len(catalog.Models) != 1 || catalog.Models[0].Upstream != "scripted" || catalog.Models[0].ID != "test-model" ||
		len(catalog.Models[0].Efforts) == 0 || len(catalog.Failures) != 1 || catalog.Failures[0].Upstream != "broken" || catalog.Failures[0].Message == "" {
		t.Errorf("catalog = %s", dump(catalog))
	}
	e.wantModelRequests(0)
}
