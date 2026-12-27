//go:build preview

package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestEventsDemoInvestigatesFailuresAndKeepsTheResults(t *testing.T) {
	root, err := os.MkdirTemp("../..", ".demo-") //nolint:usetesting // A long generated temp path exceeds the macOS socket limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "Voice Notes")
	if err = os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(eventsModel(previewModel(nil)))
	t.Cleanup(server.Close)
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	f := &fixture{t: t, home: dir, project: project, back: &backend{home: dir, dataDir: dir, environment: func(k string) string { return env[k] }}}
	if err = seedEvents(t.Context(), f.back, project); err != nil {
		t.Fatal(err)
	}
	f.serve(project)
	f.serve(dir)
	var opened []string
	demo, stop, err := startEventsDemo(context.WithoutCancel(t.Context()), f.back, project, server.URL, func(ctx context.Context) *app {
		a := newApp(ctx, f.back, &config{path: filepath.Join(dir, "preview.json"), Project: project, Projects: []string{project}, AssistantModels: map[string]modelChoice{}, Seen: map[string]string{}, MenuBar: &menuBarConfig{}})
		a.system.openURL = func(url string) { opened = append(opened, url) }
		return a
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	w := &window{Tester: ui.NewTester(demo.view, 1320, 860), t: t, app: demo.shown.Peek()}
	comes := func(text string) {
		t.Helper()
		w.until(text, func() bool { w.Advance(200 * time.Millisecond); return w.HasText(text) })
	}

	w.automations()
	w.shows("When a build fails")
	w.snapshot("demo-events-empty")
	w.click("Fail a CI build")
	comes("Build failed on main, Mira is investigating")
	w.click("Open investigation of Build failed on main")
	comes("Working for")
	w.snapshot("demo-events-working")
	comes("The recording limit is too low.")
	comes("the listener answered started")
	w.snapshot("demo-events-answer")
	w.click("Open build page")
	if len(opened) != 1 || !strings.HasPrefix(opened[0], server.URL+"/builds/") {
		t.Errorf("opened %q", opened)
	}
	w.click("Show event in Automations")
	comes("Build failed on main, Investigated by Mira")
	w.click("Send it again")
	comes("Build failed on main, Repeated, already investigated")
	w.click("Fail a local build")
	comes("Build failed on local-build-43, Investigated by Mira")

	w.click("Reopen app")
	w.app = demo.shown.Peek()
	comes("Build failed on local-build-43, Investigated by Mira")
	w.until("both investigations in the sidebar", func() bool { return len(w.app.threads.Peek()) == 2 && !w.HasText("No chats") })
	w.snapshot("demo-events-history")
	w.click("Open investigation of Build failed on local-build-43")
	comes("The recording limit is too low.")

	got, err := f.back.runtime(project).EventDeliveries(t.Context(), 10)
	if err != nil || len(got) != 3 || got[0].Disposition != runtime.EventStarted || got[1].Disposition != runtime.EventDuplicate || got[1].RunID != got[2].RunID {
		t.Fatalf("deliveries %+v, %v", got, err)
	}
	view, err := f.back.conversation(t.Context(), project, got[0].ConversationID)
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].ActivitySummary) != 1 || view.Turns[0].ActivitySummary[0].Count != 2 {
		t.Fatalf("the investigation did not read both files: %+v, %v", view, err)
	}
}
