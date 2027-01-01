package main

import (
	"context"
	"testing"
)

type directorySession struct {
	coreSession
	paths chan string
}

func (s *directorySession) Chdir(_ context.Context, path string) error {
	s.paths <- path
	return nil
}

func TestCDSendsTheWholePathToTheSession(t *testing.T) {
	for text, want := range map[string]string{
		"/cd /tmp/axon":                  "/tmp/axon",
		"/cd   /tmp/axon":                "/tmp/axon",
		"/cd \t ../axon":                 "../axon",
		"/cd  ~/My Projects/axon  ":      "~/My Projects/axon",
		"/cd /Users/me/My Projects/axon": "/Users/me/My Projects/axon",
	} {
		a, _ := coreUI()
		s := &directorySession{paths: make(chan string, 1)}
		a.client = s
		a.submit(text, modeSend)
		if r := nextRPCResult(t, a); r.err != nil {
			t.Fatal(r.err)
		}
		if got := <-s.paths; got != want || a.task != "" {
			t.Errorf("%q changed to %q (task %q), want %q", text, got, a.task, want)
		}
	}
}
