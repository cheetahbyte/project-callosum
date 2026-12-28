package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestLiveUpdatesFoldAboveFinalAnswer(t *testing.T) {
	w := newFixture(t).open()
	tr := newTurn(1, "Check the changes")
	tr.started = w.app.now.Peek()
	w.app.current.Peek().turns.Set([]*turn{tr})
	check := func(parts ...string) {
		t.Helper()
		w.Advance(time.Second)
		text := strings.Join(w.Texts(), "\n")
		for _, part := range parts {
			_, rest, ok := strings.Cut(text, part)
			if !ok {
				t.Fatalf("want %q in order; got %q", parts, w.Texts())
			}
			text = rest
		}
	}
	tr.setText("Inspecting files.")
	tr.part()
	w.Frame()
	tr.setText("Inspecting files.Running tests.")
	check("Inspecting files.", "Running tests.", "Working for")
	tr.part()
	tr.setText("Inspecting files.Running tests.All passed.")
	w.click("Work details")
	tr.operation(wire.Tool{OperationID: "1", Name: "read", Phase: "finished"}, "", "main.go")
	tr.finish(&wire.Result{Outcome: outcomeCompleted, ElapsedMS: 600000, CommentaryEnds: tr.ends.Peek()})
	check("Worked for 10m", "All passed.")
	if w.HasText("Inspecting files.") || w.HasText("Running tests.") {
		t.Fatal("updates not collapsed")
	}
	w.click("Work details")
	check("Worked for 10m", "Read main.go", "All passed.")
	if w.HasText("Inspecting files.") || w.HasText("Running tests.") {
		t.Fatal("completed details include live commentary")
	}
}

func TestWorkDetailsShowActivityInsteadOfRawCommand(t *testing.T) {
	w := newFixture(t).open()
	tr := newTurn(1, "Check the project")
	tr.started = w.app.now.Peek()
	w.app.current.Peek().turns.Set([]*turn{tr})
	tr.operation(wire.Tool{OperationID: "1", Name: "read", Phase: "finished"}, "", "/project/main.go")
	tr.operation(wire.Tool{OperationID: "2", Name: "shell", Phase: "running"}, "go test ./...", "")
	w.Advance(time.Second)
	if !w.HasText("Running tests") || w.HasText("go test ./...") || w.HasText("Working for") {
		t.Fatal(w.Texts())
	}
	w.click("Work details")
	w.Advance(time.Second)
	if !w.HasText("Read main.go") {
		t.Fatal(w.Texts())
	}
	w.snapshot("activity")
}

func TestWrittenFilesStayInReviewNotUnderTheAnswer(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.project, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.writing("notes/one.txt", "two.txt")
	w := f.open()
	w.send("Write the files")
	checkAnswer := func(window *window) {
		t.Helper()
		window.shows("Both are written.")
		if _, ok := window.Find("Changed files of this answer"); ok || window.HasText("View changes") {
			t.Error("the answer duplicates the changes sidebar")
		}
	}
	checkAnswer(w)
	w.click("Work details")
	w.shows("Edited 2 files")
	checkAnswer(w)

	again := f.open()
	again.shows("Write the files")
	again.click("Write the files")
	checkAnswer(again)
	again.until("changes sidebar", func() bool { _, ok := again.Find("Uncommitted changes"); return ok })
	again.click("Uncommitted changes")
	again.shows("one.txt")
	again.shows("two.txt")
	again.shows("Uncommitted")
	again.shows("+1")
	again.snapshot("changes")
}

func TestFinishedStepsAreSummedUpInOneLine(t *testing.T) {
	for _, tc := range []struct {
		want  string
		steps []step
	}{
		{"Edited a file, ran 14 commands", []step{{tool: "shell", count: 14}, {tool: "edit"}}},
		{"Read 2 files, searched files", []step{{tool: "read"}, {tool: "grep"}, {tool: "read"}}},
		{"Ran 3 commands, used another tool, 1 failed", []step{{tool: "shell", count: 3, failed: 1}, {tool: "ask_user"}}},
	} {
		if got := summarize(tc.steps); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestRunningShellShowsRedactedCommandUntilExit(t *testing.T) {
	f := newFixture(t)
	f.shellOnce("shell", "EXAMPLE_TOKEN=private-marker; while [ ! -f release ]; do sleep 0.1; done")
	w := f.open()
	defer f.write("release", "")
	w.send("Run the check")
	w.shows("Running a command")
	w.Advance(time.Second)
	if !w.HasText("while [ ! -f release ]") || w.HasText("private-marker") {
		t.Fatal("expected the redacted command next to the active step")
	}
	f.write("release", "")
	w.idle(1)
	if w.HasText("while [ ! -f release ]") {
		t.Error("finished command still shown as running")
	}
}
