package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"
)

func TestContextCommandBeforeTheFirstTurn(t *testing.T) {
	h, s := startCallosumSession(t)
	c := openCallosumFooter(t, h, s, "")
	c.say("/context")
	c.await("an empty context", func(v shownView) bool { return strings.Contains(v.transcript, "Nothing to show yet.") })
	if len(h.starts) != 0 {
		t.Fatal("/context started a run")
	}
}

func TestContextCommandReadsTheConversationDuringARun(t *testing.T) {
	h, s := startCallosumSession(t)
	c := openCallosumFooter(t, h, s, "")
	c.say("one")
	c.expectStart(h, "one")
	c.say("/context")
	c.await("the failure", func(v shownView) bool { return strings.Contains(v.transcript, "read the conversation's context") })

	setHostContext(h, &client.ContextUsage{Bytes: 1500, Limit: 150000, User: 1500, LastRequest: &client.ContextRequest{Input: 42}})
	c.say("/context")
	v := c.await("the context", func(v shownView) bool { return strings.Contains(v.transcript, "1.5 kB of 150.0 kB") })
	if v.status != "working" || len(h.starts) != 0 || len(h.steers) != 0 || len(h.cancels) != 0 {
		t.Fatalf("/context disturbed the run: %+v", v)
	}
}

func TestCallosumContextStopsWhenCanceled(t *testing.T) {
	_, s := startCallosumSession(t)
	s.mu.Lock()
	s.state.SessionID = "conv"
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if usage, err := s.Context(ctx); usage != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("context = %+v, %v", usage, err)
	}
}
