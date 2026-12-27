//go:build preview

package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestTodayPreviewRoutesDecisionAndFeedback(t *testing.T) {
	root, err := os.MkdirTemp("../..", ".demo-") //nolint:usetesting // A long generated temp path exceeds the macOS socket limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	projects := []string{filepath.Join(dir, "Voice Notes"), filepath.Join(dir, "Handbook")}
	for _, path := range projects {
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, home: dir, project: projects[0], config: filepath.Join(dir, "preview.json"), back: &backend{home: dir, dataDir: dir}}
	done := make(chan struct{})
	finish := sync.OnceFunc(func() { close(done) })
	server := httptest.NewServer(previewModel(done))
	t.Cleanup(server.Close)
	t.Cleanup(finish)
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	f.back.environment = func(key string) string { return env[key] }
	f.serve(f.back.home)
	f.serve(projects[0])
	f.serve(projects[1])
	if err = seedToday(t.Context(), f.back, projects); err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.records(todayName)
	w.until("live decision", func() bool { w.Advance(2 * time.Second); return len(f.today().Decisions) == 1 })
	d := f.today().Decisions[0]
	w.records(todayName)
	w.shows(d.Question)
	w.shows("Benchmark 100 voice notes")
	texts := w.Texts()
	if !slices.Contains(texts, "Handbook") || !slices.Contains(texts, "Voice Notes") || !w.HasText("Check links in the onboarding guide, Done") || !w.HasText("Verify offline transcription, Done") {
		t.Fatalf("expected distinct project labels, got %v", w.Texts())
	}
	for _, outcome := range f.today().Outcomes {
		expected := "Voice Notes"
		if outcome.Title == previewReports[1].title {
			expected = "Handbook"
		}
		if outcome.Project != expected {
			t.Fatalf("%s belongs to %s, got %s", outcome.Title, expected, outcome.Project)
		}
	}
	w.snapshot("demo-today")
	w.click("Answer " + d.Question)
	w.showsChat(d.ConversationID)
	w.click("Option Invite beta testers")
	w.click("Send answer")
	w.shows("The beta invitation is ready")
	w.records(feedbackName)
	w.snapshot("demo-feedback")
	feedback, err := f.back.runtime(f.project).ReadFeedback(t.Context(), "")
	if err != nil || len(feedback.Entries) < 2 {
		t.Fatalf("feedback: %+v %v", feedback, err)
	}
	for _, r := range feedback.Entries {
		w.shows(r.Problem)
	}
	w.click(feedback.Entries[0].Problem + ", Agent blocked")
	w.showsChat(feedback.Entries[0].ConversationID)
	finish()
	w.until("completed demo work", func() bool {
		v := f.today()
		return len(v.Active) == 0 && len(v.Decisions) == 0 && len(v.Outcomes) >= 4
	})
}
