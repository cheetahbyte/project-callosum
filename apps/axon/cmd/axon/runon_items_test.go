package main

import (
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestRunOnItemsOffersLocalAndNewWithoutTasks(t *testing.T) {
	got, err := runOnItems([]byte(`[]`))
	want := []tui.Item{{Label: "Local", Mark: true}, {Label: "New sandbox", Value: ":new"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestRunOnItemsListsRunningTasksInGliaOrder(t *testing.T) {
	items, err := runOnItems([]byte(`[
		{"id":"review_1.2","worktree":"fix/parser","path":"/repo-fix-parser"},
		{"id":"old","stopped":true},
		{"id":"0421-150405","path":"/repo"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("expected two running tasks after local and new, got %+v", items)
	}
	if it := items[2]; it.Label != "fix/parser" || it.Value != "review_1.2" || it.Alias != it.Value || it.Detail != "/repo-fix-parser" {
		t.Errorf("unexpected named worktree: %+v", it)
	}
	if it := items[3]; it.Label != "0421-150405" || it.Value != it.Label || it.Detail != "/repo" {
		t.Errorf("unexpected unnamed task: %+v", it)
	}
}

func TestRunOnItemsRejectsInvalidLists(t *testing.T) {
	for _, data := range []string{`null`, `{}`, `[`, `[{}]`, `[{"id":"--help"}]`} {
		if _, err := runOnItems([]byte(data)); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}

func TestNewSandboxIDUsesTaskID(t *testing.T) {
	got, err := newSandboxID([]byte(`{"id":"0421-150405","sandbox":"other"}`))
	if err != nil || got != "0421-150405" {
		t.Fatalf("got %q, %v; want task ID 0421-150405", got, err)
	}
}

func TestNewSandboxIDRejectsMissingOrUnsafeIDs(t *testing.T) {
	for _, data := range []string{
		`{`, `{}`, `{"id":""}`, `{"id":"-x"}`, `{"id":":new"}`,
		`{"id":"../task"}`, `{"id":"a b"}`, `{"id":"a\u0000b"}`,
	} {
		if id, err := newSandboxID([]byte(data)); err == nil || id != "" {
			t.Errorf("got %q, %v for %s; want no ID and an error", id, err, data)
		}
	}
}
