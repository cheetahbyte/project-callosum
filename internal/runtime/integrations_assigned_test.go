//go:build darwin || linux

package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIntegrationAssignedMCPResolvesOnlyCurrentTrustedAssignments(t *testing.T) {
	ctx := t.Context()
	opt := Options{DataDir: filepath.Join(t.TempDir(), "state"), Workspace: t.TempDir()}
	rt := New(opt)
	a, err := rt.CreateAssistant(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt.CreateAssistant(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	def := filepath.Join(t.TempDir(), "server.json")
	raw := []byte(`{"name":"demo","command":["/not-started-by-resolution"]}`)
	if writeErr := os.WriteFile(def, raw, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if _, addErr := rt.Integrations(ctx, "add", def, ""); addErr != nil {
		t.Fatal(addErr)
	}
	if _, assignErr := rt.Integrations(ctx, "assign", "demo", a.ID); assignErr != nil {
		t.Fatal(assignErr)
	}
	rt = New(opt)
	defs, err := rt.assignedMCP(ctx, a.ID)
	if err != nil || len(defs) != 1 || defs[0].Name != "demo" {
		t.Fatalf("assigned definitions = %d, %v", len(defs), err)
	}
	if defs, err := rt.assignedMCP(ctx, b.ID); err != nil || len(defs) != 0 {
		t.Fatalf("another assistant's definitions = %d, %v", len(defs), err)
	}
	inside := filepath.Join(opt.Workspace, "server.json")
	if err := os.Rename(def, inside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(inside, def); err != nil {
		t.Fatal(err)
	}
	if defs, err := rt.assignedMCP(ctx, a.ID); err == nil || len(defs) != 0 {
		t.Fatal("resolved a definition that moved into the workspace despite matching the pin")
	}
	if _, err := rt.Integrations(ctx, "unassign", "demo", a.ID); err != nil {
		t.Fatal(err)
	}
	if defs, err := rt.assignedMCP(ctx, a.ID); err != nil || len(defs) != 0 {
		t.Fatalf("detached definitions = %d, %v", len(defs), err)
	}
	if _, err := rt.RemoveAssistant(ctx, a.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.assignedMCP(ctx, a.ID); !errors.Is(err, ErrAssistantArchived) {
		t.Fatalf("archived assistant: %v", err)
	}
}

func TestAssistantIntegrationsInDefaultHomeLayout(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	opt := Options{UserHome: home, Workspace: home, DataDir: DefaultDataDir("", home)}
	rt := New(opt)
	a, err := rt.CreateAssistant(ctx, "Mira")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.Integrations(ctx, "list", "", ""); !errors.Is(err, errIntegrationStorage) {
		t.Fatalf("home workspace accepted registry: %v", err)
	}
	manager, err := rt.AssistantIntegrationManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.AddIntegrationDefinition(ctx, []byte(`{"name":"demo","command":["/not-started"]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Integrations(ctx, "assign", "demo", a.ID); err != nil {
		t.Fatal(err)
	}
	opt.Workspace, err = assistantChatWorkspace(opt.DataDir, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := New(opt).assignedMCP(ctx, a.ID)
	if err != nil || len(defs) != 1 || defs[0].Name != "demo" {
		t.Fatalf("chat assignments %v %v", defs, err)
	}
	opt.Workspace = filepath.Join(home, "project")
	opt.DataDir = filepath.Join(opt.Workspace, ".callosum")
	if err = os.Mkdir(opt.Workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err = New(opt).AssistantIntegrationManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Integrations(ctx, "list", "", ""); !errors.Is(err, errIntegrationStorage) {
		t.Fatalf("project controls registry: %v", err)
	}
}
