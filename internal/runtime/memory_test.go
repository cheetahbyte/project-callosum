package runtime_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func soulPath(t *testing.T, rt *runtime.Runtime, id string) string {
	t.Helper()
	path, err := rt.MemoryPath(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "SOUL.md")
}

func TestOutsideEditsOfBothFilesReachTheNextChatTurnOfThatAssistantOnly(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bob")
	remember(t, rt, b.ID, "OTHER_MEMORY")
	setMemory(t, rt, a.ID, "ORIGINAL_MEMORY")
	gateway := done(t)
	chat := func(message string) string {
		t.Helper()
		if _, err := reopen(data, workspace).AssistantChat(deadline(t), a.ID, message, runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
			t.Fatal(err)
		}
		reqs := gateway.requests()
		return encode(t, reqs[len(reqs)-1])
	}
	checkMemoryInput(t, chat("first"), []string{"ORIGINAL_MEMORY"}, []string{"OTHER_MEMORY"})

	setMemory(t, rt, a.ID, "EDITED_MEMORY")
	// The header may be written by hand and hold lines of the user's own.
	soul := "---\nversion: 1\nname: Ada\ndescription: 'Keeps the GARDEN_JOURNAL'\nmood: calm\n---\n\nEDITED_INSTRUCTIONS\n"
	if err := os.WriteFile(soulPath(t, rt, a.ID), []byte(soul), 0o600); err != nil {
		t.Fatal(err)
	}
	checkMemoryInput(t, chat("second"), []string{"EDITED_MEMORY", "GARDEN_JOURNAL", "EDITED_INSTRUCTIONS", "first"}, []string{"ORIGINAL_MEMORY", "OTHER_MEMORY"})
}

func TestDamagedAssistantFilesRefuseWorkBeforeAnyModelRequest(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(elsewhere, []byte("LINKED_TEXT"), 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(text string) func(string) error {
		return func(path string) error { return os.WriteFile(path, []byte(text), 0o600) }
	}
	link := func(path string) error { return errors.Join(os.Remove(path), os.Symlink(elsewhere, path)) }
	for _, tc := range []struct {
		name, file string
		damage     func(string) error
	}{
		{"missing memory", "MEMORY.md", os.Remove},
		{"oversized memory", "MEMORY.md", write(strings.Repeat("é", 32_001))},
		{"binary memory", "MEMORY.md", write("a\x00b")},
		{"linked memory", "MEMORY.md", link},
		{"missing soul", "SOUL.md", os.Remove},
		{"linked soul", "SOUL.md", link},
		{"soul without a header", "SOUL.md", write("just text")},
		{"soul without a description", "SOUL.md", write("---\nversion: 1\nname: ada\n---\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			a := createAssistant(t, rt, "ada")
			path := filepath.Join(filepath.Dir(soulPath(t, rt, a.ID)), tc.file)
			if err := tc.damage(path); err != nil {
				t.Fatal(err)
			}
			gateway := done(t)
			_, err := rt.AssistantChat(deadline(t), a.ID, "hello", runtime.AgentRunOptions{Model: gateway.model()})
			if !errors.Is(err, runtime.ErrAssistantFile) || !strings.Contains(err.Error(), tc.file) || strings.Contains(err.Error(), "LINKED_TEXT") {
				t.Errorf("chat = %v, want an error naming %s", err, tc.file)
			}
			if n := len(gateway.requests()); n != 0 {
				t.Errorf("requests = %d, want none", n)
			}
			// The assistant stays inspectable, and its file findable, for repair.
			if view := inspectAssistant(t, rt, a.ID); (view.MemoryProblem != "") != (tc.file == "MEMORY.md") {
				t.Errorf("view = %+v", view)
			}
			if got, err := rt.MemoryPath(t.Context(), a.ID); err != nil || filepath.Dir(got) != filepath.Dir(path) {
				t.Errorf("path for repair = %q, %v", got, err)
			}
		})
	}
}

func TestProjectTurnReadsEditedMemoryWithoutRewritingHistory(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bob")
	addAgent(t, rt, p.ID, a.ID)
	addAgent(t, rt, p.ID, b.ID)
	remember(t, rt, b.ID, "OTHER_AGENT_NOTE")
	remember(t, rt, a.ID, "ORIGINAL_AGENT_NOTE")
	gateway := done(t)
	work := assignWork(t, rt, gateway, p.ID, a.ID, "write release notes", "release-notes")

	setMemory(t, rt, a.ID, "EDITED_AGENT_NOTE")
	agentTurn(t, reopen(data, workspace), gateway, p.ID, a.ID, work.ConversationID, "revise the notes")
	request := gateway.requests()[1]
	checkMemoryInput(t, lastText(request), []string{"EDITED_AGENT_NOTE", "revise the notes"}, []string{"ORIGINAL_AGENT_NOTE", "OTHER_AGENT_NOTE"})
	checkMemoryInput(t, assistantFollowUpMessages(request), []string{"ORIGINAL_AGENT_NOTE"}, nil)
}

func TestTriggerAndRememberKeepWhatTheUserWrote(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	setMemory(t, rt, a.ID, "# Mine\n\nhand-written")
	remember(t, rt, a.ID, "appended fact")
	if got, want := inspectAssistant(t, rt, a.ID).Memory, "# Mine\n\nhand-written\n\nappended fact\n"; got != want {
		t.Fatalf("memory = %q, want %q", got, want)
	}
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "")
	checkMemoryInput(t, promptOf(gateway.requests()[0]), []string{"hand-written", "appended fact"}, nil)

	full := strings.Repeat("x", 32_000)
	setMemory(t, rt, a.ID, full)
	if err := rt.Remember(t.Context(), a.ID, "one more"); err == nil {
		t.Error("an append beyond the limit was accepted")
	}
	if inspectAssistant(t, rt, a.ID).Memory != full {
		t.Error("a refused append changed the file")
	}
}

func TestStaleProfileSaveKeepsTheOutsideEdit(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	a := createAssistant(t, rt, "ada")
	loaded, err := rt.AssistantProfile(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	header := "---\nversion: 1\nname: ada\ndescription: gardener\nmood: calm\n---\n"
	path := soulPath(t, rt, a.ID)
	if err = os.WriteFile(path, []byte(header+"edited outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded.Instructions = "stale draft"
	if err = rt.SetAssistantProfile(ctx, a.ID, loaded); !errors.Is(err, runtime.ErrAssistantProfileChanged) {
		t.Fatalf("stale save = %v", err)
	}
	fresh, err := rt.AssistantProfile(ctx, a.ID)
	if err != nil || fresh.Instructions != "edited outside" || fresh.Description != "gardener" {
		t.Fatalf("profile after a refused save = %+v, %v", fresh, err)
	}
	fresh.Instructions = "saved"
	if err = rt.SetAssistantProfile(ctx, a.ID, fresh); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Clean(path)); err != nil || string(b) != header+"saved" {
		t.Fatalf("SOUL.md = %q, %v; want the user's header kept", b, err)
	}
}

func TestNamedFollowUpReadsEditedMemory(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	remember(t, rt, a.ID, "ORIGINAL_NOTE")
	gateway := done(t)
	initial := trigger(t, rt, gateway, r.ID, "initial")
	setMemory(t, rt, a.ID, "EDITED_NOTE")
	work, result, err := reopen(data, workspace).FollowUpByName(deadline(t), "ada", "What next?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model()})
	if err != nil || result.Outcome != inference.OutcomeCompleted || work.ConversationID != initial.ConversationID {
		t.Fatalf("follow-up: work=%+v outcome=%v error=%v", work, result.Outcome, err)
	}
	checkMemoryInput(t, assistantFollowUpMessages(gateway.requests()[1]), []string{"EDITED_NOTE", "What next?"}, []string{"ORIGINAL_NOTE"})
}

func checkMemoryInput(t *testing.T, input string, want, unwanted []string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(input, text) {
			t.Errorf("model input missing %q", text)
		}
	}
	for _, text := range unwanted {
		if strings.Contains(input, text) {
			t.Errorf("model input unexpectedly contains %q", text)
		}
	}
}

func TestMainChatEditsOwnFiles(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("r1", "read", `{"path":"MEMORY.md"}`))
		case 2:
			return calls(callBlock("r2", "read", `{"path":"SOUL.md"}`))
		case 1, 3:
			var file struct{ Revision, Content string }
			if err := json.Unmarshal([]byte(lastText(req)), &file); err != nil {
				t.Error(err)
			}
			path, text, id := "MEMORY.md", "SAVED_FACT", "w1"
			if n == 3 {
				path, text, id = "SOUL.md", file.Content+"\nSAVED_RULE\n", "w2"
			}
			args, _ := json.Marshal(map[string]string{"path": path, "content": text, "revision": file.Revision})
			return calls(callBlock(id, "write", string(args)))
		default:
			return answer("done")
		}
	})
	for _, msg := range []string{"Remember my preference and update your standing instructions", "check"} {
		if _, err := reopen(data, workspace).AssistantChat(deadline(t), a.ID, msg, runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
			t.Fatal(err)
		}
	}
	profile, err := rt.AssistantProfile(t.Context(), a.ID)
	if err != nil || !strings.Contains(profile.Instructions, "SAVED_RULE") {
		t.Fatalf("standing instructions not saved: %v", err)
	}
	memory, err := os.ReadFile(filepath.Join(filepath.Dir(soulPath(t, rt, a.ID)), "MEMORY.md"))
	if err != nil || string(memory) != "SAVED_FACT" {
		t.Fatalf("memory not saved: %v", err)
	}
	reqs := gateway.requests()
	checkMemoryInput(t, encode(t, reqs[0]), []string{"MEMORY.md", "SOUL.md"}, nil)
	checkMemoryInput(t, encode(t, reqs[len(reqs)-1]), []string{"SAVED_FACT", "SAVED_RULE"}, nil)
}
