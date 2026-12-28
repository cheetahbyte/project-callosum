package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const attachReceipt = `{"status":"attached","name":"a.txt","mime":"text/plain","size":1}`

func runAttach(t *testing.T, d Durable, args string) (*fixture, *fakeStore, []ReplyFile) {
	t.Helper()
	f := newFixture(t, scripted(toolReply("", callBlock("a", "attach_file", args)), reply("done", soma.StopEnd, nil)))
	store := newFakeStore()
	var got []ReplyFile
	d.RunID, d.Recorder = "run-fixture", store
	if d.Call == nil {
		d.Call = (&handler{}).call
	}
	d.AttachFile = func(_ context.Context, file ReplyFile) (string, error) {
		got = append(got, file)
		return attachReceipt, nil
	}
	runDurable(t, f, d, nil)
	return f, store, got
}

func pinnedRemote() *remoteFixture {
	return &remoteFixture{fixed: true, fn: func(_ context.Context, c RemoteCall) RemoteResult { return remoteReport(c, "ok", `{}`) }}
}

func toolSchema(t *testing.T, f *fixture, name string) (properties, required []string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.bodies[0].Request.Tools {
		if s.Name != name {
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage
			Required   []string
			Additional *bool `json:"additionalProperties"`
		}
		if err := json.Unmarshal(s.Schema, &schema); err != nil || schema.Additional == nil || *schema.Additional {
			t.Fatalf("%s schema is not strict: %s", name, s.Schema)
		}
		for p := range schema.Properties {
			properties = append(properties, p)
		}
		slices.Sort(properties)
		return properties, schema.Required
	}
	t.Fatalf("%s is not offered", name)
	return nil, nil
}

func TestAttachFileSchemaNamesAComputerOnlyWhenNoneIsPinned(t *testing.T) {
	for name, c := range map[string]struct {
		d    Durable
		want []string
	}{
		"automatic": {Durable{}, []string{"computer", "path", "screenshot", "workspace"}},
		"pinned":    {Durable{Remote: pinnedRemote(), RemoteOnly: true}, []string{"path", "screenshot"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := runAttach(t, c.d, `{"path":"a.txt"}`)
			properties, required := toolSchema(t, f, "attach_file")
			if !slices.Equal(properties, c.want) || len(required) != 0 {
				t.Errorf("fields = %v, required = %v, want %v", properties, required, c.want)
			}
		})
	}
}

func TestAttachFilePassesOneValidatedSourceAndReturnsOnlyAReceipt(t *testing.T) {
	for args, want := range map[string]ReplyFile{
		`{"path":"./out/a.txt"}`:                                 {Path: "out/a.txt"},
		`{"path":"a.txt","computer":"cmp_a","workspace":"docs"}`: {Path: "a.txt", Computer: "cmp_a", Workspace: "docs"},
		`{"screenshot":"op-1"}`:                                  {Screenshot: "op-1"},
	} {
		f, store, got := runAttach(t, Durable{}, args)
		if !slices.Equal(got, []ReplyFile{want}) {
			t.Errorf("%s attached %+v, want %+v", args, got, want)
		}
		if m := sentResult(t, f, 1, "a"); m.IsError || m.Text() != attachReceipt {
			t.Errorf("%s result = %+v", args, m)
		}
		if op := store.opEnds[0]; op.Name != "attach_file" || op.Outcome != ToolOK || !op.Dispatched {
			t.Errorf("%s operation = %+v", args, op)
		}
	}
}

func TestAttachFileRejectsAmbiguousAndForeignSources(t *testing.T) {
	automatic := []string{
		`{}`, `{"path":""}`, `{"path":"a","screenshot":"op"}`, `{"path":"a","computer":"cmp_a"}`, `{"path":"a","workspace":"docs"}`,
		`{"screenshot":"op","computer":"cmp_a","workspace":"docs"}`, `{"computer":"cmp_a","workspace":"docs"}`,
		`{"path":"../a"}`, `{"path":"/etc/passwd"}`, `{"path":"../a","computer":"cmp_a","workspace":"docs"}`,
		`{"path":"a","run":"other"}`, `{"path":["a"]}`,
	}
	pinned := []string{`{}`, `{"path":"../a"}`, `{"path":"a","computer":"cmp_a","workspace":"docs"}`, `{"path":"a","screenshot":"op"}`}
	check := func(mode string, d Durable, args string) {
		t.Run(mode+" "+args, func(t *testing.T) {
			f, store, got := runAttach(t, d, args)
			if len(got) != 0 || store.opEnds[0].Outcome != ToolRejected {
				t.Errorf("attached %+v, operation %+v", got, store.opEnds[0])
			}
			if m := sentResult(t, f, 1, "a"); !m.IsError || strings.Contains(m.Text(), "use shell") {
				t.Errorf("result = %+v", m)
			}
		})
	}
	for _, args := range automatic {
		check("automatic", Durable{}, args)
	}
	for _, args := range pinned {
		check("pinned", Durable{Remote: pinnedRemote(), RemoteOnly: true}, args)
	}
}

func TestAttachFileFailureIsToldToTheModelAndTheRunContinues(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", callBlock("a", "attach_file", `{"path":"a.txt"}`)), reply("done", soma.StopEnd, nil)))
	store := newFakeStore()
	res := runDurable(t, f, Durable{RunID: "run-fixture", Recorder: store, Call: (&handler{}).call,
		AttachFile: func(context.Context, ReplyFile) (string, error) { return "", errors.New("the file is empty") }}, nil)
	if m := sentResult(t, f, 1, "a"); !m.IsError || m.Text() != "the file is empty" || res.Outcome != OutcomeCompleted {
		t.Errorf("result = %+v, run = %+v", m, res)
	}
}

func TestAttachFileNeedsASavedAgentRun(t *testing.T) {
	attach := func(context.Context, ReplyFile) (string, error) {
		t.Error("a file was attached")
		return "", nil
	}
	text := newFixture(t, scripted(reply("done", soma.StopEnd, nil)))
	runDurable(t, text, Durable{RunID: "run-fixture", Recorder: newFakeStore(), AttachFile: attach}, nil)
	if n := len(text.bodies[0].Request.Tools); n != 0 {
		t.Errorf("a text-only run is offered %d tools", n)
	}
	f := newFixture(t, scripted(toolReply("", callBlock("a", "attach_file", `{"path":"a.txt"}`)), reply("done", soma.StopEnd, nil)))
	ctx, _ := deadlineCtx(t, 5e9)
	if _, err := runAgent(ctx, f.config(), "go", nil, (&handler{}).call); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(toolNames(f, 0), "attach_file") || !sentResult(t, f, 1, "a").IsError {
		t.Error("an ephemeral run can attach files")
	}
}

func TestPinnedMachineOffersItsDesktopWithoutATarget(t *testing.T) {
	remote := pinnedRemote()
	f := newFixture(t, scripted(
		toolReply("", callBlock("d", "computer_desktop", `{"action":"type","window":7,"text":"typed"}`)),
		toolReply("", callBlock("e", "computer_desktop", `{"computer":"cmp_b","action":"apps"}`)),
		reply("done", soma.StopEnd, nil)))
	store := newFakeStore()
	runDurable(t, f, Durable{RunID: "run-fixture", Recorder: store, Call: (&handler{}).call, Remote: remote, RemoteOnly: true}, nil)
	properties, required := toolSchema(t, f, "computer_desktop")
	if slices.Contains(properties, "computer") || slices.Contains(properties, "workspace") || !slices.Equal(required, []string{"action"}) {
		t.Errorf("fields = %v, required = %v", properties, required)
	}
	seen := remote.seen()
	if len(seen) != 1 || seen[0].Name != "computer_desktop" || seen[0].RunID != "run-fixture" {
		t.Fatalf("dispatched %+v", seen)
	}
	if store.intents[0].Action != "type" || strings.Contains(fmt.Sprintf("%+v", store.intents), "typed") {
		t.Errorf("intents = %+v", store.intents)
	}
	if store.opEnds[1].Outcome != ToolRejected {
		t.Errorf("a call naming another computer settled as %+v", store.opEnds[1])
	}
}
