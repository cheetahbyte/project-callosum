//go:build darwin || linux

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func integrationDefinition(t *testing.T, name, mode string, timeoutSeconds int) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path, log := filepath.Join(dir, "private-definition.json"), filepath.Join(dir, "server.log")
	raw, err := json.Marshal(map[string]any{
		"name": name, "command": []string{os.Args[0]}, "start_timeout_seconds": timeoutSeconds,
		"env": map[string]string{mcptest.ModeEnv: mode, mcptest.LogEnv: log, "EXAMPLE_SECRET": "fixture-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func TestIntegrationRegistryPersistsAndDiscoversOnlyOnTest(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	ctx := t.Context()
	empty, err := rt.Integrations(ctx, "list", "", "")
	wire, marshalErr := json.Marshal(empty)
	if err != nil || marshalErr != nil || string(wire) != `{"version":1,"servers":[],"tools":[]}` {
		t.Fatalf("empty registry = %s, %v, %v", wire, err, marshalErr)
	}
	a, err := rt.CreateAssistant(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt.CreateAssistant(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	first, log := integrationDefinition(t, "alpha", mcptest.ModeDefault, 5)
	second, otherLog := integrationDefinition(t, "beta", mcptest.ModeDefault, 5)
	for _, op := range [][3]string{{"add", second, ""}, {"add", first, ""}, {"assign", "alpha", a.ID}, {"assign", "alpha", a.ID}, {"assign", "alpha", b.ID}, {"assign", "beta", a.ID}, {"unassign", "alpha", b.ID}} {
		if _, opErr := rt.Integrations(ctx, op[0], op[1], op[2]); opErr != nil {
			t.Fatalf("%s: %v", op[0], opErr)
		}
	}
	if _, duplicateErr := rt.Integrations(ctx, "add", first, ""); duplicateErr == nil {
		t.Fatal("duplicate add accepted")
	}
	rt = reopen(data, t.TempDir())
	view, err := rt.Integrations(ctx, "list", "", "")
	if err != nil || view.Version != 1 || len(view.Servers) != 2 || view.Servers[0].Name != "alpha" || view.Servers[1].Name != "beta" || !slices.Equal(view.Servers[0].AssistantIDs, []string{a.ID}) || !slices.Equal(view.Servers[1].AssistantIDs, []string{a.ID}) || len(view.Tools) != 0 {
		t.Fatalf("reloaded registry = %+v, %v", view, err)
	}
	if readMCPLog(t, log) != "" || readMCPLog(t, otherLog) != "" {
		t.Fatal("non-test action started a server")
	}
	view, err = rt.Integrations(ctx, "test", "alpha", "")
	if err != nil || !slices.Equal(view.Tools, mcptest.Tools) || !strings.Contains(readMCPLog(t, log), "start pid=") || readMCPLog(t, otherLog) != "" {
		t.Fatalf("test = %+v, %v", view, err)
	}
	if _, removeErr := rt.Integrations(ctx, "remove", "alpha", ""); removeErr != nil {
		t.Fatal(removeErr)
	}
	view, err = rt.Integrations(ctx, "add", first, "")
	if err != nil || len(view.Servers) != 2 || len(view.Servers[0].AssistantIDs) != 0 {
		t.Fatalf("re-add retained assignments: %+v, %v", view, err)
	}
}

func TestIntegrationRegistryRefusesUntrustedStorageAndDefinitions(t *testing.T) {
	rt, ws, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	def, log := integrationDefinition(t, "demo", mcptest.ModeDefault, 5)
	raw, err := os.ReadFile(def) //nolint:gosec // G304: integrationDefinition created this fixture under t.TempDir.
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(ws, "private-definition.json")
	if err := os.WriteFile(inside, raw, 0o600); err != nil { //nolint:gosec // G703: host supplies a temporary workspace; the fixture filename is constant.
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias.json")
	if err := os.Symlink(inside, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{inside, alias, "private-definition.json"} {
		_, err := rt.Integrations(ctx, "add", path, "")
		if err == nil || strings.Contains(err.Error(), "private-definition.json") || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatalf("unsafe definition error = %v", err)
		}
	}
	if err := os.Chmod(def, 0o666); err != nil { //nolint:gosec // G302: deliberately make the temporary fixture writable to verify rejection.
		t.Fatal(err)
	}
	if _, err := rt.Integrations(ctx, "add", def, ""); err == nil {
		t.Fatal("accepted group/world writable file")
	}
	if err := os.Chmod(def, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Integrations(ctx, "add", def, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, append(raw, '\n'), 0o600); err != nil { //nolint:gosec // G703: mutate the existing t.TempDir fixture to verify change detection.
		t.Fatal(err)
	}
	if view, err := rt.Integrations(ctx, "list", "", ""); err != nil || len(view.Servers) != 1 {
		t.Fatalf("list consulted modified file: %+v, %v", view, err)
	}
	if _, err := rt.Integrations(ctx, "test", "demo", ""); err == nil || !strings.Contains(err.Error(), "changed") || readMCPLog(t, log) != "" {
		t.Fatalf("modified definition test = %v", err)
	}
	redirect := filepath.Join(t.TempDir(), "redirect")
	if err := os.Symlink(ws, redirect); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{filepath.Join(ws, "state"), filepath.Join(redirect, "state")} {
		if _, err := reopen(data, ws).Integrations(ctx, "add", def, ""); err == nil {
			t.Fatal("accepted integration data directory in workspace")
		}
	}
	if _, err := os.Stat(filepath.Join(ws, "state")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrote registry within workspace: %v", err)
	}
	data := t.TempDir()
	if err := os.Symlink(inside, filepath.Join(data, "history.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := reopen(data, ws).Integrations(ctx, "list", "", ""); err == nil {
		t.Fatal("accepted symlinked registry database")
	}
}

func TestIntegrationRegistryRequiresActiveAssistantIDs(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	def, _ := integrationDefinition(t, "demo", mcptest.ModeDefault, 5)
	if _, err := rt.Integrations(ctx, "add", def, ""); err != nil {
		t.Fatal(err)
	}
	a, createErr := rt.CreateAssistant(ctx, "archivable")
	if createErr != nil {
		t.Fatal(createErr)
	}
	if _, err := rt.Integrations(ctx, "assign", "demo", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RemoveAssistant(ctx, a.Name); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"assign", "unassign"} {
		for _, id := range []string{a.Name, a.ID, "unknown", ""} {
			if _, err := rt.Integrations(ctx, op, "demo", id); err == nil {
				t.Fatalf("%s accepted a missing, invalid or inactive ID", op)
			}
		}
	}
	view, err := rt.Integrations(ctx, "list", "", "")
	if err != nil || len(view.Servers) != 1 || len(view.Servers[0].AssistantIDs) != 0 {
		t.Fatalf("listed archived assignment: %+v, %v", view, err)
	}
}

func TestIntegrationDiscoveryFailureAndCancellationAreSafe(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	def, log := integrationDefinition(t, "slow", mcptest.ModeSlowStart, 1)
	if _, err := rt.Integrations(t.Context(), "add", def, ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := rt.Integrations(ctx, "test", "slow", ""); err == nil || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), def) || strings.Contains(err.Error(), "fixture-secret") || !strings.Contains(readMCPLog(t, log), "start pid=") {
		t.Fatalf("discovery failure = %v", err)
	}
	// Use a longer startup timeout to cancel a discovery that really started.
	held, heldLog := integrationDefinition(t, "held", mcptest.ModeSlowStart, 30)
	if _, err := rt.Integrations(t.Context(), "add", held, ""); err != nil {
		t.Fatal(err)
	}
	wait, finish := context.WithTimeout(t.Context(), 5*time.Second)
	defer finish()
	stopped, stop := context.WithCancel(wait)
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, err := rt.Integrations(stopped, "test", "held", "")
		done <- err
	}()
	for !strings.Contains(readMCPLog(t, heldLog), "start pid=") {
		select {
		case err := <-done:
			t.Fatalf("discovery ended before cancellation: %v", err)
		case <-wait.Done():
			t.Fatal("discovery did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled discovery = %v", err)
		}
	case <-wait.Done():
		t.Fatal("discovery did not stop after cancellation")
	}
}

func TestIntegrationRegistryPreservesPinnedMemoryPath(t *testing.T) {
	// Keep the configured spelling of Darwin's /var or /tmp system alias.
	rt := runtime.New(runtime.Options{DataDir: filepath.Join(t.TempDir(), "data"), Workspace: t.TempDir()})
	a := createAssistant(t, rt, "ada")
	remember(t, rt, a.ID, "", "remembered")
	if _, err := rt.Integrations(t.Context(), "list", "", ""); err != nil {
		t.Fatal(err)
	}
}
