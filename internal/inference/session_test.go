package inference

import (
	"net/http"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestToolRunsKeepSeparateSomaSessions(t *testing.T) {
	// Soma rejects tool requests without a session before dispatching to a
	// conversation-holding upstream (pkg/server/stream.go).
	f := newFixture(t, func(s *session) {
		s.f.mu.Lock()
		req := s.f.bodies[len(s.f.bodies)-1].Request
		s.f.mu.Unlock()
		if len(req.Tools) > 0 && req.SessionID == "" {
			writeSomaError(s.w, http.StatusBadRequest, wire.Error{Kind: "other", Message: "soma: sessionId is required for a conversation-holding upstream"})
			return
		}
		s.start()
		if len(req.Messages) == 1 {
			s.done(toolReply("", callBlock("inspect", "list", `{"path":"."}`)), nil)
			return
		}
		s.done(reply("Done.", soma.StopEnd, nil), nil)
	})
	ctx, _ := deadlineCtx(t, 5*time.Second)
	for range 2 {
		result, err := runAgent(ctx, f.config(), "inspect", nil, (&handler{}).call)
		if err != nil || result.Outcome != OutcomeCompleted || result.Text != "Done." || result.Requests != 2 {
			t.Fatalf("tool round trip: %+v, %v", result, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	a, b := f.bodies[0].Request.SessionID, f.bodies[2].Request.SessionID
	if a == "" || b == "" || a == b || f.bodies[1].Request.SessionID != a || f.bodies[3].Request.SessionID != b {
		t.Fatal("expected one distinct Soma session per run, stable across tool results")
	}
}
