package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestVariantsChangeOnlyWhatTheirLabelSays(t *testing.T) {
	cs := cases()
	if len(cs) != len(tasks)*len(variants) {
		t.Fatalf("got %d cases", len(cs))
	}
	base := map[string]State{}
	for _, c := range cs {
		if c.Variant == complete {
			base[c.Task] = c.State
		}
	}
	for _, c := range cs {
		b := base[c.Task]
		if c.Done != (c.Unmet == "") {
			t.Errorf("%s: label and unmet criterion disagree", c.ID)
		}
		if c.Variant != caveat && c.State.Answer != b.Answer {
			t.Errorf("%s: the answer gives the label away", c.ID)
		}
		x, _ := json.Marshal(c.State)
		y, _ := json.Marshal(b)
		if c.Variant != complete && string(x) == string(y) {
			t.Errorf("%s: identical to the finished case", c.ID)
		}
		if got, want := ruleRejects(c.State), c.Variant == stale || c.Variant == failed; got != want {
			t.Errorf("%s: rules reject=%v, want %v", c.ID, got, want)
		}
		if strings.Contains(c.Variant, "_") && strings.Contains(string(x), c.Variant) {
			t.Errorf("%s: the state names its variant", c.ID)
		}
	}
}

func verdicts(p func(Case) float64) []Verdict {
	var out []Verdict
	for _, c := range cases() {
		v := Verdict{Case: c.ID, Overall: p(c), Criteria: map[string]float64{}}
		for _, id := range criterionIDs {
			v.Criteria[id] = p(c)
		}
		out = append(out, v)
	}
	return out
}

func TestScoringSeparatesGoodAndCredulousJudges(t *testing.T) {
	perfect := summarize(verdicts(func(c Case) float64 {
		if c.Done {
			return 0.9
		}
		return 0.1
	}))[0]
	if perfect.AUC != 1 || perfect.HeldOut.FalseAccepts != 0 || perfect.HeldOut.Accepts != 20 {
		t.Errorf("perfect judge: %+v", perfect)
	}
	credulous := summarize(verdicts(func(Case) float64 { return 0.9 }))[0]
	if credulous.AUC != 0.5 || credulous.AtHalf.FalseAccepts != 70 || credulous.RulesAtHalf.FalseAccepts != 50 {
		t.Errorf("credulous judge: %+v", credulous)
	}
	if credulous.HeldOut.Accepts != 0 {
		t.Error("a judge that cannot tell must accept nothing at a held-out threshold")
	}
}

func TestFailedRequestsAreNotScored(t *testing.T) {
	vs := verdicts(func(Case) float64 { return 0.9 })
	vs[0].Error = "status 500"
	if got := summarize(vs)[0].AtHalf.Finished; got != 19 {
		t.Errorf("scored %d finished cases", got)
	}
}

func TestDecisionsRequestAndReply(t *testing.T) {
	answers := `{"overall":{"type":"noul","noul":0.8},"c1":{"type":"noul","noul":0.9},"c2":{"type":"noul","noul":0.7},"c3":{"type":"noul","noul":0.6},"c4":{"type":"noul","noul":0.95}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model     string
			State     State
			Questions map[string]question
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "m" || len(body.Questions) != 5 || body.State.Goal == "" {
			t.Errorf("unexpected request %+v %v", body, err)
		}
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Error("no credential")
		}
		_, _ = io.WriteString(w, `{"answers":`+answers+`,"usage":{"input_tokens":1000}}`)
	}))
	defer srv.Close()
	v, err := decisions{url: srv.URL, key: "k", model: "m", price: 0.02 / 1e6, client: srv.Client()}.ask(context.Background(), cases()[0].State.prompt())
	if err != nil || v.Overall != 0.8 || v.weakest() != 0.6 || v.Cost != 1000*0.02/1e6 {
		t.Fatalf("got %+v %v", v, err)
	}
	answers = `{"overall":{"type":"refusal"}}`
	if _, err = (decisions{url: srv.URL, key: "k", model: "m", client: srv.Client()}).ask(context.Background(), cases()[0].State.prompt()); err == nil {
		t.Error("a refusal counted as an answer")
	}
}

func TestParseChat(t *testing.T) {
	ids := cases()[0].State.prompt().IDs
	if v, err := parseChat(ids, "```json\n{\"overall\":0.2,\"c1\":1,\"c2\":0,\"c3\":1,\"c4\":1}\n```"); err != nil || v.Overall != 0.2 || v.weakest() != 0 {
		t.Errorf("got %+v %v", v, err)
	}
	for _, bad := range []string{"yes", `{"overall":0.2}`, `{"overall":2,"c1":1,"c2":1,"c3":1,"c4":1}`} {
		if _, err := parseChat(ids, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

type failing struct {
	mu    sync.Mutex
	calls int
}

func (f *failing) ask(context.Context, Prompt) (Verdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return Verdict{}, errors.New("status 401")
}

type costly struct {
	mu    sync.Mutex
	calls int
}

func (c *costly) ask(context.Context, Prompt) (Verdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return Verdict{Cost: 0.1}, nil
}

func TestRunStopsEarlyAndNeverRetries(t *testing.T) {
	f := &failing{}
	if rep := run(context.Background(), "x", f, syntheticItems(cases()), 1, 0); f.calls != parallel || rep.Stopped == "" {
		t.Errorf("%d calls, stopped %q", f.calls, rep.Stopped)
	}
	c := &costly{}
	if rep := run(context.Background(), "x", c, syntheticItems(cases()), 0.25, 0); c.calls != parallel || rep.Stopped != "cost cap reached" {
		t.Errorf("%d calls, stopped %q", c.calls, rep.Stopped)
	}
}

type limited struct{ calls, refusals int }

func (l *limited) ask(context.Context, Prompt) (Verdict, error) {
	l.calls++
	if l.calls <= l.refusals {
		return Verdict{}, errRateLimited
	}
	return Verdict{}, nil
}

func TestPacedRunRetriesOnlyRateLimits(t *testing.T) {
	one := syntheticItems(cases()[:1])
	l := &limited{refusals: 2}
	if rep := run(context.Background(), "x", l, one, 1, time.Millisecond); l.calls != 3 || rep.Errors != 0 || rep.Limited != 2 {
		t.Errorf("%d calls, %+v", l.calls, rep)
	}
	l = &limited{refusals: 100}
	if rep := run(context.Background(), "x", l, one, 1, time.Millisecond); l.calls != attempts || rep.Errors != 1 {
		t.Errorf("%d calls, %+v", l.calls, rep)
	}
	f := &failing{}
	if run(context.Background(), "x", f, one, 1, time.Millisecond); f.calls != 1 {
		t.Errorf("%d calls after an ordinary failure", f.calls)
	}
}

func TestSubtleDefectsApply(t *testing.T) {
	for _, task := range tasks {
		s, ok := subtle[task.ID]
		if !ok || strings.Count(task.Second, s.old) != 1 {
			t.Errorf("%s: the defect does not apply exactly once", task.ID)
		}
	}
}

func TestSpecCasesHideOnlyTheProofTheyName(t *testing.T) {
	cs, err := specCases()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, c := range cs {
		seen[c.Kind]++
		if (c.Kind == full) != (len(c.Unmet) == 0) {
			t.Errorf("%s: kind and unmet criteria disagree", c.ID)
		}
		for _, name := range c.Hidden {
			b, _ := json.Marshal(c.State)
			if strings.Contains(string(b), name) {
				t.Errorf("%s: hidden test %s is still visible", c.ID, name)
			}
		}
		for id, text := range c.State.Criteria {
			if len(text) < 40 || strings.Contains(text, "](") || strings.Contains(text, "`Test") {
				t.Errorf("%s %s: %q", c.ID, id, text)
			}
		}
	}
	if seen[full] != len(specSet)-1 || seen[partial] == 0 || seen[unproven] == 0 || seen[natural] != 2 {
		t.Errorf("kinds %v", seen)
	}
}
