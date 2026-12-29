package runtime_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAssistantProfilePersistsByStableIDAndClears(t *testing.T) {
	ctx := t.Context()
	opt := runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir(), UserHome: t.TempDir()}
	rt := runtime.New(opt)
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "grace")
	want := runtime.AssistantProfile{Instructions: " Preserve whitespace.\n\nPrefer smaller changes.\n"}
	empty := runtime.AssistantProfile{}
	assertProfile(t, rt, a.ID, empty)
	if err := rt.SetAssistantProfile(ctx, a.Name, want); !errors.Is(err, runtime.ErrAssistantNotFound) {
		t.Fatalf("save by name: %v", err)
	}
	if _, err := rt.AssistantProfile(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantNotFound) {
		t.Fatalf("read by name: %v", err)
	}

	// Profiles are installation-wide and do not require a workspace.
	opt.Workspace = ""
	rt = runtime.New(opt)
	if err := rt.SetAssistantProfile(ctx, a.ID, want); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(opt)
	p := assertProfile(t, rt, a.ID, want)
	assertProfile(t, rt, b.ID, empty)
	p.Revision = ""
	if out, err := json.Marshal(p); err != nil || string(out) != `{"description":"","instructions":" Preserve whitespace.\n\nPrefer smaller changes.\n","skills":[],"revision":""}` {
		t.Fatalf("profile JSON = %s, %v", out, err)
	}
	if err := rt.SetAssistantProfile(ctx, a.ID, empty); err != nil {
		t.Fatal(err)
	}
	assertProfile(t, runtime.New(opt), a.ID, empty)
}

func TestAssistantProfileIgnoresSavedSkillsAndRefusesNewOnes(t *testing.T) {
	ctx := t.Context()
	opt := runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir(), UserHome: t.TempDir()}
	rt := runtime.New(opt)
	a := createAssistant(t, rt, "ada")
	putProfileSkill(t, opt.UserHome, "review")
	want := runtime.AssistantProfile{Instructions: "Existing profile"}
	if err := rt.SetAssistantProfile(ctx, a.ID, want); err != nil {
		t.Fatal(err)
	}
	saveLegacySkills(t, opt.DataDir, a.ID, `["review","gone"]`)
	assertProfile(t, rt, a.ID, want)
	err := rt.SetAssistantProfile(ctx, a.ID, runtime.AssistantProfile{Instructions: "Must not replace", Skills: []string{"review"}})
	if input, ok := errors.AsType[*inference.InputError](err); !ok || input.Field != "skills" {
		t.Fatalf("selection: %v", err)
	}
	assertProfile(t, rt, a.ID, want)
}

// saveLegacySkills writes a selection as earlier versions saved it.
func saveLegacySkills(t *testing.T, dataDir, id, names string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "history.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err = db.ExecContext(t.Context(), `INSERT INTO assistant_profiles (assistant_id, instructions, skills) VALUES (?, '', ?) ON CONFLICT (assistant_id) DO UPDATE SET skills = excluded.skills`, id, names); err != nil {
		t.Fatal(err)
	}
}

func TestAssistantProfileRejectsArchivedIdentity(t *testing.T) {
	ctx := t.Context()
	opt := runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()}
	rt := runtime.New(opt)
	a := createAssistant(t, rt, "ada")
	if err := rt.SetAssistantProfile(ctx, a.ID, runtime.AssistantProfile{Instructions: "Saved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RemoveAssistant(ctx, a.Name); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(opt)
	if _, err := rt.AssistantProfile(ctx, a.ID); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("read archived profile: %v", err)
	}
	if err := rt.SetAssistantProfile(ctx, a.ID, runtime.AssistantProfile{}); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("clear archived profile: %v", err)
	}
	if historical, err := rt.InspectAssistant(ctx, a.ID); err != nil || historical.Assistant.ID != a.ID {
		t.Fatalf("historical identity: %+v, %v", historical.Assistant, err)
	}
}

func putProfileSkill(t *testing.T, root, name string) {
	t.Helper()
	settingsWrite(t, filepath.Join(root, ".agents", "skills", name, "SKILL.md"),
		"---\nname: "+name+"\ndescription: A test skill\n---\nInstruction\n")
}

func assertProfile(t *testing.T, rt *runtime.Runtime, id string, want runtime.AssistantProfile) runtime.AssistantProfile {
	t.Helper()
	got, err := rt.AssistantProfile(t.Context(), id)
	if err != nil || got.Instructions != want.Instructions || !slices.Equal(got.Skills, want.Skills) {
		t.Fatalf("profile = %+v, %v; want %+v", got, err, want)
	}
	return got
}

func TestSetAssistantMemoryChecksRevisionAndAllowsClearing(t *testing.T) {
	ctx := t.Context()
	opt := runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir(), UserHome: t.TempDir()}
	rt := runtime.New(opt)
	a := createAssistant(t, rt, "ada")
	read := func() runtime.MemoryItem {
		t.Helper()
		d, err := runtime.New(opt).ReadAssistantByID(ctx, a.ID)
		if err != nil || d.Memory.Revision == "" {
			t.Fatalf("read memory: %+v, %v", d.Memory, err)
		}
		return d.Memory
	}
	empty := read()
	if err := rt.SetAssistantMemory(ctx, a.ID, "first\n", empty.Revision); err != nil {
		t.Fatal(err)
	}
	first := read()
	if first.Text != "first\n" {
		t.Fatal(first)
	}
	if err := rt.Remember(ctx, a.ID, "second"); err != nil {
		t.Fatal(err)
	}
	if err := rt.SetAssistantMemory(ctx, a.ID, "lost", first.Revision); !errors.Is(err, runtime.ErrAssistantMemoryChanged) {
		t.Fatalf("stale: %v", err)
	}
	both := read()
	for _, bad := range []string{"a\x00b", strings.Repeat("ü", 32001)} {
		if err := rt.SetAssistantMemory(ctx, a.ID, bad, both.Revision); !errors.Is(err, runtime.ErrAssistantTextInvalid) {
			t.Fatalf("invalid: %v", err)
		}
	}
	if got := read(); got.Text != "first\n\nsecond\n" {
		t.Fatal(got)
	}
	if err := rt.SetAssistantMemory(ctx, a.ID, "", both.Revision); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Text != "" {
		t.Fatal(got)
	}
}
