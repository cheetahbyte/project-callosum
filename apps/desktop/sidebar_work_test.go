package main

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestSidebarFollowsUnopenedWork(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	defer release()
	accepted := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.back.runtime(f.project).Run(t.Context(), runtime.Request{Prompt: "Background review"}, func(e runtime.Event) {
			if e.Kind == runtime.EventAccepted {
				close(accepted)
			}
		})
		done <- err
	}()
	select {
	case <-accepted:
	case err := <-done:
		t.Fatalf("early end: %v", err)
	}
	w := f.open()
	w.shows("Background review")
	if _, ok := w.Find(workingStatus); !ok {
		t.Fatal("no spinner for unopened work")
	}
	if err := w.Hover(workingStatus); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	if !w.HasText("Last activity at") {
		t.Fatal(w.Texts())
	}
	w.click("Activity view")
	w.shows("Priority")
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w.until("completed work leaves priority", func() bool {
		w.Advance(assistantPoll)
		_, ok := w.Find(workingStatus)
		return !ok && !w.HasText("Priority") && w.HasText("Background review")
	})
}

func TestQuietCommandIsStillRunning(t *testing.T) {
	now := time.Now()
	p := runtime.RunProgress{Tool: "shell", LastActivity: now.Add(-20 * time.Minute)}
	if label := progressLabel(p, now); !strings.Contains(label, "Running a command") || !strings.Contains(label, "No new activity for 20m") {
		t.Fatal(label)
	}
}
