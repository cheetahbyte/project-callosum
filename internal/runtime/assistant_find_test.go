package runtime_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestFindAssistantWorkLinksObjectiveAndAnswerMatches(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	objective := assign(t, rt, a.ID, "Investigate a Lunar anomaly")
	answerOnly := assign(t, rt, a.ID, "Check tomorrow's forecast")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return answer("Investigation complete.")
		}
		return answer("Lunar observation confirmed.")
	})
	first := trigger(t, rt, gateway, objective.ID, "first")
	both := trigger(t, rt, gateway, objective.ID, "both")
	latest := trigger(t, rt, gateway, answerOnly.ID, "latest")
	if _, err := rt.EndResponsibility(t.Context(), objective.ID); err != nil {
		t.Fatal(err)
	}

	got, err := reopen(dataDir, workspace).FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: "LUNAR"})
	if err != nil || len(got.Matches) != 3 || got.Truncated {
		t.Fatalf("search = %+v, %v; want three matches", got, err)
	}
	for i, w := range []runtime.AssistantWork{latest, both, first} {
		m := got.Matches[i]
		if m.AssistantID != a.ID || m.AssistantName != a.Name || m.ResponsibilityID != w.ResponsibilityID ||
			m.WorkID != w.ID || m.RunID != w.RunID || m.ConversationID != w.ConversationID ||
			m.Outcome != "completed" || m.ObjectiveMatched != (i != 0) || m.AnswerMatched != (i != 2) {
			t.Errorf("match %d = %+v; want exact links to %+v and correct match fields", i, m, w)
		}
	}
	if len(gateway.requests()) != 3 {
		t.Error("search started inference")
	}
}

func TestFindAssistantWorkScopesToCheckoutAndAssistant(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	ada := createAssistant(t, rt, "ada")
	bob := createAssistant(t, rt, "bob")
	gateway := done(t)
	a := trigger(t, rt, gateway, assign(t, rt, ada.ID, "sample").ID, "ada-local")
	b := trigger(t, rt, gateway, assign(t, rt, bob.ID, "sample").ID, "bob-local")
	other := reopen(dataDir, t.TempDir())
	trigger(t, other, gateway, assign(t, other, ada.ID, "sample").ID, "ada-elsewhere")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	reader := reopen(dataDir, alias)
	all, err := reader.FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: "sample"})
	if err != nil || len(all.Matches) != 2 || all.Matches[0].RunID != b.RunID || all.Matches[1].RunID != a.RunID {
		t.Fatalf("unscoped search = %+v, %v; want both local runs", all, err)
	}
	onlyAda, err := reader.FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: "sample", AssistantName: "ada"})
	if err != nil || len(onlyAda.Matches) != 1 || onlyAda.Matches[0].RunID != a.RunID {
		t.Fatalf("scoped search = %+v, %v; want only Ada's local run", onlyAda, err)
	}
}

func TestFindAssistantWorkValidatesInputAndBoundsResults(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Check 100% coverage")
	other := assign(t, rt, a.ID, "Check 1000 tests")
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "older")
	latest := trigger(t, rt, gateway, r.ID, "latest")
	trigger(t, rt, gateway, other.ID, "newer-nonmatch")
	for _, opt := range []runtime.AssistantFindOptions{
		{Query: " \n"}, {Query: "contains\x00nul"}, {Query: "\xff"}, {Query: strings.Repeat("q", 4097)},
		{Query: "%", Limit: -1}, {Query: "%", Limit: 101}, {Query: "%", AssistantName: " "},
	} {
		got, err := rt.FindAssistantWork(t.Context(), opt)
		if _, ok := errors.AsType[*inference.InputError](err); !ok || len(got.Matches) != 0 {
			t.Errorf("invalid search (query length %d, limit %d) = %+v, %v; want input error", len(opt.Query), opt.Limit, got, err)
		}
	}
	got, err := rt.FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: "%", Limit: 1})
	if err != nil || len(got.Matches) != 1 || got.Matches[0].RunID != latest.RunID || !got.Truncated {
		t.Fatalf("limited search = %+v, %v; want newest literal match and truncation", got, err)
	}
	exact, err := rt.FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: "%", Limit: 2})
	if err != nil || len(exact.Matches) != 2 || exact.Truncated {
		t.Fatalf("search at exact limit = %+v, %v; want two matches without truncation", exact, err)
	}
}

func TestFindAssistantWorkDoesNotSearchPrivateOrUnattributedHistory(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Inspect the fixture")
	remember(t, rt, a.ID, "", "memory-only-marker")
	remember(t, rt, a.ID, r.ID, "scoped-memory-only-marker")
	if err := os.WriteFile(filepath.Join(workspace, "tool-argument-marker.txt"), []byte("tool-result-only-marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("read-one", "read", `{"path":"tool-argument-marker.txt"}`))
		case 1:
			if !strings.Contains(lastText(req), "tool-result-only-marker") {
				t.Error("fixture did not deliver the tool result")
			}
			return answer("fixture inspected")
		default:
			return answer("unattributed-answer-marker")
		}
	})
	w := trigger(t, rt, gateway, r.ID, "inspect-fixture")
	if _, err := rt.Run(deadline(t), runtime.Request{
		Conversation: w.ConversationID, Prompt: "unattributed-prompt-marker", Model: gateway.model(),
	}, nil); err != nil {
		t.Fatal(err)
	}
	reader := reopen(dataDir, workspace)
	for _, query := range []string{
		"memory-only-marker", "scoped-memory-only-marker", "tool-argument-marker", "tool-result-only-marker",
		"unattributed-prompt-marker", "unattributed-answer-marker",
	} {
		got, err := reader.FindAssistantWork(t.Context(), runtime.AssistantFindOptions{Query: query})
		if err != nil || len(got.Matches) != 0 || got.Truncated {
			t.Errorf("search %q = %+v, %v; want no matches", query, got, err)
		}
	}
}

func TestFindAssistantWorkShowsOnlyPastRuns(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Inspect a recent report")
	reader := reopen(dataDir, workspace)
	query := runtime.AssistantFindOptions{Query: "report"}
	gateway := done(t)
	observed := false
	w, _, err := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{
		Model: gateway.model(), Observe: func(event runtime.Event) {
			if event.Kind != runtime.EventAccepted {
				return
			}
			observed = true
			got, err := reader.FindAssistantWork(t.Context(), query)
			if err != nil || len(got.Matches) != 0 {
				t.Errorf("search during accepted run = %+v, %v; want no matches", got, err)
			}
		},
	})
	if err != nil || !observed {
		t.Fatalf("fixture trigger = %+v, %v; observed acceptance: %t", w, err, observed)
	}
	got, err := reader.FindAssistantWork(t.Context(), query)
	if err != nil || len(got.Matches) != 1 || got.Matches[0].RunID != w.RunID {
		t.Fatalf("search after run = %+v, %v; want finished run %s", got, err, w.RunID)
	}
}
