package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
)

func init() { mcptest.Main() }

func TestAssistantSettingsCreateAndArchiveOnChosenHost(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	local := f.back.runtime(f.back.home)
	b := f.box()
	remote := b.back.runtime(b.back.home)
	w := f.paired(b)
	w.settings("Assistants")
	w.click("New assistant")
	w.click("Assistant name")
	w.Type("Taylor")
	w.click("Create assistant")
	w.shows("Standing instructions")
	w.click("All assistants")
	w.shows("Configure Taylor on This Mac")
	w.click("New assistant")
	w.click("Assistant name")
	w.Type("Taylor")
	w.click("Create assistant")
	w.shows("already exists")
	w.click("Lives on MiniPC")
	w.snapshot("assistant-create")
	w.click("Create assistant")
	w.shows("Standing instructions")
	done, err := remote.ReadAssistant(ctx, "Taylor")
	if err != nil {
		t.Fatal(err)
	}
	if err = remote.Remember(ctx, done.Assistant.ID, "Keep me"); err != nil {
		t.Fatal(err)
	}
	project, err := remote.CreateProject(ctx, "Orchard")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = remote.AddProjectAgent(ctx, project.ID, done.Assistant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = remote.Assign(ctx, done.Assistant.ID, "Keep the tests green"); err != nil {
		t.Fatal(err)
	}
	w.click("Back to app")
	w.shows("Taylor on MiniPC")
	w.click("Taylor on MiniPC")
	w.configure("Taylor on MiniPC")
	w.click("More actions")
	w.click("Remove assistant…")
	w.shows("Remove Taylor from MiniPC?")
	w.click("Cancel")
	w.click("More actions")
	w.click("Remove assistant…")
	w.shows("Finish these first")
	w.snapshot("assistant-remove")
	w.click("Unassign Orchard")
	w.shows("End Keep the tests green")
	w.until("the project to go", func() bool { return !w.HasText("Unassign Orchard") && !w.app.editingAssistant.Peek().busy.Peek() })
	w.click("End Keep the tests green")
	w.until("no blockers", func() bool { return !w.HasText("Finish these first") && !w.app.editingAssistant.Peek().busy.Peek() })
	w.click("Remove assistant")
	w.shows("Configure Taylor on This Mac")
	if w.HasText("Configure Taylor on MiniPC") {
		t.Fatal("archived assistant is still listed")
	}
	w.click("Back to app")
	w.shows("What should we build")
	if slices.ContainsFunc(w.app.history, func(c *chat) bool { return c.assistant == done.Assistant.ID }) {
		t.Fatal("removed chat still navigable")
	}
	if _, err = local.ReadAssistant(ctx, "Taylor"); err != nil {
		t.Fatal(err)
	}
	archived, err := remote.InspectAssistant(ctx, done.Assistant.ID)
	if err != nil || !strings.Contains(archived.Memory, "Keep me") {
		t.Fatalf("history: %v %v", archived, err)
	}
	again := f.open()
	again.shows("mini on MiniPC")
	again.shows("Taylor")
	if again.HasText("Taylor on MiniPC") {
		t.Fatal("removed chat came back")
	}
	again.configure("Taylor")
	again.click("More actions")
	again.click("Remove assistant…")
	again.click("Remove assistant")
	again.shows("Configure mini on MiniPC")
	if _, err = local.ReadAssistant(ctx, "Taylor"); err == nil {
		t.Fatal("local assistant still active")
	}
}

func TestAssistantSettingsModelReachesHostedChat(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	w := f.paired(b)
	w.configure("mini on MiniPC")
	if n := f.discoveries.Load(); n != 0 {
		t.Fatalf("discovered before opening model picker: %d", n)
	}
	w.click("Chat model")
	w.shows("ada-other")
	w.click("ada-other")
	w.click("Low")
	w.snapshot("assistant-model")
	again := f.open()
	again.shows("mini on MiniPC")
	again.click("mini on MiniPC")
	again.shows("Message mini")
	again.send("Which model?")
	again.shows("Hello ada.")
	if turns := f.soma.Turns(); len(turns) != 1 || turns[0].Model != "ada-other" || turns[0].Effort != "low" {
		t.Fatalf("provider saw %+v", turns)
	}
	again.configure("mini on MiniPC")
	again.click("Chat model")
	again.shows("ada-other")
	again.click("Default model")
	if got := again.app.current.Peek().choice.Peek(); got != (modelChoice{}) {
		t.Fatalf("did not reset: %+v", got)
	}
	if got := again.app.choice.Peek(); got != (modelChoice{}) {
		t.Fatalf("changed other chats: %+v", got)
	}
}

func TestAssistantSettingsIntegrations(t *testing.T) {
	for _, paired := range []bool{false, true} {
		t.Run(map[bool]string{false: "local", true: "paired"}[paired], func(t *testing.T) {
			f := newFixture(t)
			id := f.assistant()
			name := "callo"
			owner := f.back
			var w *window
			if paired {
				b := f.box()
				id, name, owner = b.id, "mini on MiniPC", b.back
				w = f.paired(b)
			} else {
				w = f.open()
			}
			log := filepath.Join(t.TempDir(), "starts")
			owned := "This Mac"
			if paired {
				owned = "MiniPC"
			}
			w.configure(name)
			w.click("Projects & tools")
			w.shows("No MCP servers added")
			w.click("Manage servers")
			w.shows("No servers yet")
			w.click("Add server")
			w.until("the dialog", func() bool { return w.Focused("Server name") })
			if paired {
				w.shows("is sent to MiniPC.")
			} else if w.HasText("is sent to") {
				t.Fatal("the dialog did not start on the assistant's runtime")
			}
			w.typeServer("notes", os.Args[0])
			w.variables(mcptest.ModeEnv, mcptest.ModeDefault, mcptest.LogEnv, log, "SECRET", "fixture-private")
			w.click("Add server")
			w.shows("More actions for notes on " + owned)
			w.shows("Not used")
			w.click("Back to app")
			w.configure(name)
			w.click("Projects & tools")
			w.shows("notes")
			w.click("Assign notes")
			w.until("the assignment", func() bool {
				saved, listErr := owner.runtime(owner.home).Integrations(t.Context(), "list", "", "")
				return listErr == nil && len(saved.Servers) == 1 && len(saved.Servers[0].AssistantIDs) == 1 && w.Checked("Assign notes")
			})
			if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatal("server started without Test")
			}
			rt := owner.runtime(owner.home)
			servers, err := rt.Integrations(t.Context(), "list", "", "")
			if err != nil || len(servers.Servers) != 1 || !slices.Equal(servers.Servers[0].AssistantIDs, []string{id}) {
				t.Fatalf("assignments: %+v, %v", servers, err)
			}
			again := f.open()
			again.configure(name)
			again.click("Projects & tools")
			again.until("the saved assignment", func() bool { return again.HasText("Assign notes") && again.Checked("Assign notes") })
			again.snapshot("assistant-integrations")
			again.click("Manage servers")
			again.shows("More actions for notes on " + owned)
			again.Resize(820, 680)
			again.click("More actions for notes on " + owned)
			again.click("Test")
			again.shows("echo")
			if again.HasText("fixture-private") || again.HasText(os.Args[0]) {
				t.Fatal("definition exposed")
			}
			again.Resize(1320, 860)
			again.click("More actions for notes on " + owned)
			again.click("Remove…")
			again.shows("will lose access.")
			again.click("Remove server")
			again.shows("No servers yet")
			if stored := definitionCopies(t, owner); len(stored) != 0 {
				t.Fatalf("copies left: %v", stored)
			}
			servers, err = rt.Integrations(t.Context(), "list", "", "")
			if err != nil || len(servers.Servers) != 0 {
				t.Fatalf("removed: %+v %v", servers, err)
			}
		})
	}
}

func TestAssistantSettingsDisconnectedOwnerDoesNotUseLocalRuntime(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	w := f.paired(b)
	w.configure("mini on MiniPC")
	b.stop()
	w.click("Chat model")
	w.shows("Could not load models")
	if f.discoveries.Load() != 0 || w.HasText("ada-other") {
		t.Fatal("used the local model catalog")
	}
	w.click("All assistants")
	w.click("New assistant")
	w.click("Lives on MiniPC")
	w.click("Assistant name")
	w.Type("RemoteOnly")
	w.click("Create assistant")
	w.shows("Could not save")
	w.shows("RemoteOnly")
	if _, err := f.back.runtime(f.back.home).ReadAssistant(t.Context(), "RemoteOnly"); err == nil {
		t.Fatal("unexpected local assistant")
	}
}
