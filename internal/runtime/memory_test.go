package runtime_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestMarkdownMemoryTriggerReadsEditsInScopeAndForgetSurvivesRestart(t *testing.T) {
	t.Setenv("CALLOSUM_MEMORY_DIR", t.TempDir()) // Explicit runtimes must ignore it.
	rt, workspace, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bob")
	r := assign(t, rt, a.ID, "triage the build")
	other := assign(t, rt, a.ID, "triage releases")
	remember(t, rt, a.ID, "", "ASSISTANT_NOTE")
	remember(t, rt, a.ID, other.ID, "OTHER_RESPONSIBILITY_NOTE")
	remember(t, rt, b.ID, "", "OTHER_ASSISTANT_NOTE")
	note := remember(t, rt, a.ID, r.ID, "ORIGINAL_BUILD_NOTE")
	root := filepath.Join(data, "memory", a.ID)
	path := filepath.Join(root, "responsibilities", r.ID, note.ID+".md")
	const edited = "## Edited build note\n\nUse the synthetic fixture.\n"
	editNote(t, path, "ORIGINAL_BUILD_NOTE", edited)
	if err := os.WriteFile(filepath.Join(root, "unregistered.md"), []byte("UNREGISTERED_NOTE"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt = reopen(data, workspace)
	view := inspectAssistant(t, rt, a.ID)
	index := slices.IndexFunc(view.Responsibilities, func(v runtime.ResponsibilityView) bool { return v.ID == r.ID })
	if index < 0 {
		t.Fatalf("inspection omitted responsibility %s", r.ID)
	}
	if got := view.Responsibilities[index].Memory; len(got) != 1 || got[0].ID != note.ID || got[0].Text != edited {
		t.Fatalf("inspected memory = %+v, want the edited note %s", got, note.ID)
	}
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "edited")
	checkMemoryInput(t, promptOf(gateway.requests()[0]), []string{"ASSISTANT_NOTE", edited},
		[]string{"ORIGINAL_BUILD_NOTE", "OTHER_RESPONSIBILITY_NOTE", "OTHER_ASSISTANT_NOTE", "UNREGISTERED_NOTE"})

	if _, err := rt.Forget(t.Context(), note.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("forgotten file stat = %v, want not exist", err)
	}
	rt = reopen(data, workspace)
	trigger(t, rt, gateway, r.ID, "forgotten")
	checkMemoryInput(t, promptOf(gateway.requests()[1]), []string{"ASSISTANT_NOTE"}, []string{edited, "ORIGINAL_BUILD_NOTE"})
}

func TestMarkdownMemoryProjectTurnReadsEditWithoutRewritingHistory(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bob")
	addAgent(t, rt, p.ID, a.ID)
	addAgent(t, rt, p.ID, b.ID)
	r := assign(t, rt, a.ID, "triage the build")
	remember(t, rt, a.ID, r.ID, "RESPONSIBILITY_ONLY_NOTE")
	remember(t, rt, b.ID, "", "OTHER_AGENT_NOTE")
	note := remember(t, rt, a.ID, "", "ORIGINAL_AGENT_NOTE")
	gateway := done(t)
	work := assignWork(t, rt, gateway, p.ID, a.ID, "write release notes", "release-notes")

	editNote(t, filepath.Join(data, "memory", a.ID, note.ID+".md"), "ORIGINAL_AGENT_NOTE", "EDITED_AGENT_NOTE")
	rt = reopen(data, workspace)
	agentTurn(t, rt, gateway, p.ID, a.ID, work.ConversationID, "revise the notes")
	request := gateway.requests()[1]
	checkMemoryInput(t, lastText(request), []string{"EDITED_AGENT_NOTE", "revise the notes"},
		[]string{"ORIGINAL_AGENT_NOTE", "OTHER_AGENT_NOTE", "RESPONSIBILITY_ONLY_NOTE"})
	checkMemoryInput(t, assistantFollowUpMessages(request), []string{"ORIGINAL_AGENT_NOTE"}, nil)
}

func TestMarkdownMemoryNamedFollowUpReadsEditWithoutRewritingHistory(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	note := remember(t, rt, a.ID, r.ID, "ORIGINAL_FOLLOWUP_NOTE")
	gateway := done(t)
	initial := trigger(t, rt, gateway, r.ID, "initial")

	path := filepath.Join(data, "memory", a.ID, "responsibilities", r.ID, note.ID+".md")
	editNote(t, path, "ORIGINAL_FOLLOWUP_NOTE", "EDITED_FOLLOWUP_NOTE")
	rt = reopen(data, workspace)
	work, result, err := rt.FollowUpByName(deadline(t), "ada", "What next?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model()})
	if err != nil || result.Outcome != inference.OutcomeCompleted || work.ConversationID != initial.ConversationID {
		t.Fatalf("follow-up: work=%+v outcome=%v error=%v", work, result.Outcome, err)
	}
	checkMemoryInput(t, assistantFollowUpMessages(gateway.requests()[1]), []string{"EDITED_FOLLOWUP_NOTE", "What next?"}, nil)
	turns, err := rt.Turns(t.Context(), initial.ConversationID)
	if err != nil || len(turns) != 2 || !strings.Contains(turns[0].Prompt, "ORIGINAL_FOLLOWUP_NOTE") || turns[1].Prompt != "What next?" {
		t.Fatalf("durable turns = %+v, %v", turns, err)
	}
}

func TestMarkdownMemoryRootUsesInjectedEnvironmentUnlessOverridden(t *testing.T) {
	for _, override := range []bool{false, true} {
		name := "injected environment"
		if override {
			name = "explicit option"
		}
		t.Run(name, func(t *testing.T) {
			_, workspace, data := host(t, runtime.Seams{})
			configured := filepath.Join(t.TempDir(), "environment")
			opt := runtime.Options{DataDir: data, Workspace: workspace, Environment: func(key string) string {
				if key == "CALLOSUM_MEMORY_DIR" {
					return configured
				}
				return ""
			}}
			wantRoot := configured
			if override {
				opt.MemoryDir = filepath.Join(t.TempDir(), "option")
				wantRoot = opt.MemoryDir
			}
			rt := runtime.New(opt)
			a := createAssistant(t, rt, "ada")
			note := remember(t, rt, a.ID, "", "CONFIGURED_ROOT_NOTE")

			opt.Workspace = ""
			storeOnly := runtime.New(opt)
			if _, err := storeOnly.CommandRun(t.Context(), strings.Repeat("a", 32)); !errors.Is(err, runtime.ErrRunNotFound) {
				t.Fatalf("command lookup in configured store = %v, want run not found", err)
			}
			path, err := storeOnly.MemoryPath(t.Context(), note.ID)
			if err != nil || !filepath.IsAbs(path) {
				t.Fatalf("memory path = %q, %v; want absolute path", path, err)
			}
			wantPath, err := filepath.EvalSymlinks(filepath.Join(wantRoot, a.ID, note.ID+".md"))
			if err != nil {
				t.Fatal(err)
			}
			if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != wantPath {
				t.Fatalf("resolved memory path = %q, %v; want %q", resolved, err, wantPath)
			}
			if count, err := storeOnly.MigrateMemory(t.Context()); err != nil || count != 0 {
				t.Fatalf("migration of an already file-backed store = %d, %v; want 0, nil", count, err)
			}
		})
	}
}

// editNote changes an existing managed file, like an editor outside Callosum.
func editNote(t *testing.T, path, before, after string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Clean(path))
	if err != nil || string(got) != before {
		t.Fatalf("managed Markdown = %q, %v; want %q", got, err, before)
	}
	if err := os.WriteFile(path, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}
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
