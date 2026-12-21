package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantWatchDispatchRendersOnlyNewResultMetadata(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("private-answer", "") })
	gateway.setenv(t)
	a := field(t, assistantOK(t, "create", "ada"), "assistant=")
	r := field(t, assistantOK(t, "assign", "ada", "private-objective"), "responsibility=")
	assistantOK(t, "remember", "ada", "private-memory")
	assistantOK(t, "trigger", "--trigger-id", "old", r)

	old := seams
	t.Cleanup(func() { seams = old })
	var sleeps int
	const trigger = `future work "quoted"`
	seams.Sleep = func(context.Context, time.Duration) {
		sleeps++
		if sleeps != 1 {
			t.Fatal("watch did not emit the new result on its first scan")
		}
		assistantOK(t, "trigger", "--trigger-id", trigger, r)
	}
	var out watchBrokenOutput
	var diag bytes.Buffer
	if code := run([]string{"assistant", "watch"}, &out, &diag); code != 1 || !strings.Contains(diag.String(), "output closed") {
		t.Fatalf("watch output failure: status %d, stdout %q, stderr %q", code, out.String(), diag.String())
	}
	items, err := hostRuntime().AssistantInbox(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("fixture inbox = %+v, %v", items, err)
	}
	want := fmt.Sprintf("assistant=%s responsibility=%s trigger=%q run=%s conversation=%s outcome=completed\n",
		a, r, trigger, items[0].RunID, items[0].ConversationID)
	if out.String() != want || len(gateway.requests()) != 2 {
		t.Errorf("watch stdout %q, want %q; requests = %d, want 2", out.String(), want, len(gateway.requests()))
	}
}

type watchBrokenOutput struct{ bytes.Buffer }

func (w *watchBrokenOutput) Write(p []byte) (int, error) {
	_, _ = w.Buffer.Write(p)
	return 0, errors.New("output closed")
}

func TestAssistantWatchRejectsUnexpectedArguments(t *testing.T) {
	out, diag, code := assistantRun(t, "watch", "private-arg")
	if code != 2 || out != "" || !strings.Contains(diag, "assistant watch") || strings.Contains(diag, "private-arg") {
		t.Fatalf("watch misuse: status %d, stdout %q, stderr %q", code, out, diag)
	}
}
