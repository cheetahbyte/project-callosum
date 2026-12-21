package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantInboxShowsLatestWorkAcrossAssistantsInThisCheckout(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	ada := createAssistant(t, rt, "ada")
	bob := createAssistant(t, rt, "bob")
	alpha := assign(t, rt, ada.ID, "private-objective")
	bravo := assign(t, rt, bob.ID, "other-objective")
	assign(t, rt, bob.ID, "never triggered")
	remember(t, rt, ada.ID, "", "private-memory")
	remember(t, rt, ada.ID, alpha.ID, "private-scoped-memory")
	if err := os.WriteFile(filepath.Join(workspace, "fixture.txt"), []byte("private-tool-result"), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 2 {
			return calls(callBlock("read-fixture", "read", `{"path":"fixture.txt"}`))
		}
		if n == 3 && !strings.Contains(lastText(req), "private-tool-result") {
			t.Error("fixture: scripted read did not return the expected content")
		}
		return answer("private-answer")
	})
	trigger(t, rt, gateway, alpha.ID, "older-alpha")
	wantBravo := trigger(t, rt, gateway, bravo.ID, "bravo")
	wantAlpha := trigger(t, rt, gateway, alpha.ID, "latest-alpha")
	if _, err := rt.EndResponsibility(t.Context(), alpha.ID); err != nil {
		t.Fatal(err)
	}
	other := reopen(dataDir, t.TempDir())
	foreign := assign(t, other, ada.ID, "foreign-objective")
	trigger(t, other, gateway, foreign.ID, "foreign-work")

	// The scope is the canonical workspace key, not the spelling of the path.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	requests := len(gateway.requests())
	reader := reopen(dataDir, alias)
	view, err := reader.ReadInbox(t.Context())
	if err != nil || view.Version != 1 || len(view.Items) != 2 {
		t.Fatalf("read inbox = %+v, %v; want two rows", view, err)
	}
	got, err := reader.AssistantInbox(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("inbox = %+v, %v; want two rows", got, err)
	}
	for i, w := range []runtime.AssistantWork{wantAlpha, wantBravo} {
		item := got[i]
		if item.AssistantID != w.AssistantID || item.AssistantName != []string{"ada", "bob"}[i] || item.ResponsibilityID != w.ResponsibilityID ||
			item.TriggerID != w.ID || !item.TriggeredAt.Equal(w.TriggeredAt) || item.RunID != w.RunID || item.ConversationID != w.ConversationID ||
			item.Outcome != "completed" || item.Live {
			t.Errorf("inbox row %d = %+v, want completed work %+v", i, item, w)
		}
	}
	for i, row := range view.Items {
		w := got[i]
		if row.AssistantID != w.AssistantID || row.AssistantName != w.AssistantName || row.ResponsibilityID != w.ResponsibilityID || row.TriggerID != w.TriggerID || !row.Triggered.Equal(w.TriggeredAt) || row.RunID != w.RunID || row.ConversationID != w.ConversationID || row.Outcome != w.Outcome || row.Live != w.Live {
			t.Errorf("read row %d = %+v, inbox = %+v", i, row, w)
		}
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-objective", "private-memory", "private-scoped-memory", "private-tool-result", "private-answer", "foreign-work"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("inbox exposes %q", secret)
		}
	}
	if len(gateway.requests()) != requests {
		t.Error("reading inbox sent a model request")
	}
}

func TestAssistantInboxDistinguishesLiveAndNotAccepted(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	live := assign(t, rt, a.ID, "live fixture")
	busy := assign(t, rt, a.ID, "busy fixture")
	gateway := done(t)
	trigger(t, rt, gateway, busy.ID, "older-success")

	ctx, cancel := context.WithCancel(deadline(t))
	accepted := make(chan runtime.Accepted, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _, _ = rt.Trigger(ctx, live.ID, runtime.TriggerOptions{
			TriggerID: "live", Model: gateway.model(), Observe: func(e runtime.Event) {
				if e.Kind == runtime.EventAccepted {
					accepted <- *e.Accepted
					<-ctx.Done()
				}
			},
		})
	}()
	defer func() {
		cancel()
		<-finished
	}()
	var link runtime.Accepted
	select {
	case link = <-accepted:
	case <-finished:
		t.Fatal("live fixture ended before acceptance")
	case <-ctx.Done():
		t.Fatal("live fixture timed out before acceptance")
	}
	reader := reopen(dataDir, workspace)
	w, _, err := reader.Trigger(ctx, busy.ID, runtime.TriggerOptions{TriggerID: "busy", Model: gateway.model()})
	if !errors.Is(err, runtime.ErrWorkspaceBusy) || w.ID != "busy" || w.RunID != "" {
		t.Fatalf("busy fixture = %+v, %v; want a recorded trigger without a run", w, err)
	}
	view, err := reader.ReadInbox(ctx)
	if err != nil || len(view.Items) != 2 {
		t.Fatalf("read inbox = %+v, %v; want two rows", view, err)
	}
	if row := view.Items[0]; row.TriggerID != "busy" || row.Outcome != "not_accepted" || row.RunID != "" || row.ConversationID != "" || row.Live {
		t.Errorf("read inbox unaccepted row = %+v", row)
	}
	got, err := reader.AssistantInbox(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("inbox = %+v, %v; want two rows", got, err)
	}
	if row := got[0]; row.TriggerID != "busy" || row.ResponsibilityID != busy.ID || row.Outcome != "not_accepted" ||
		row.RunID != "" || row.ConversationID != "" || row.Live {
		t.Errorf("inbox did not show latest trigger as not accepted: %+v", row)
	}
	if row := got[1]; row.TriggerID != "live" || row.ResponsibilityID != live.ID || row.Outcome != runtime.OutcomeUnfinished ||
		row.RunID != link.RunID || row.ConversationID != link.ConversationID || !row.Live {
		t.Errorf("inbox did not show live run: %+v", row)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the earlier successful run", n)
	}
}
