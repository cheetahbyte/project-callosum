package runtime_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func delegateTargetGateway(t *testing.T, step func(wire.StreamRequest) string) inference.Config {
	t.Helper()
	const token = "fixture-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("delegation gateway received different credentials")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set(wire.HeaderProtocol, "2")
		switch r.URL.Path {
		case "/v1/info":
			if r.Method != http.MethodGet || r.URL.Query().Get("upstream") != "checks" {
				t.Errorf("unexpected catalog query: %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprint(w, `{"models":[{"id":"checker","thinking":["high"]}]}`)
		case "/v1/stream":
			var req wire.StreamRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode stream request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reply := step(req)
			if reply == "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(wire.Error{Kind: "other", Status: http.StatusNotFound, Message: "selected target is unavailable"})
				return
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"stream":"work"}`)
			_, _ = fmt.Fprintln(w, `{"done":true,"message":`+reply+`}`)
		default:
			t.Errorf("unexpected gateway path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return inference.Config{Endpoint: srv.URL, Token: token, Upstream: "primary", Model: "coordinator"}
}

func checkDelegateWireTarget(t *testing.T, req wire.StreamRequest, upstream, model, effort string) {
	t.Helper()
	if req.Upstream != upstream || req.Request.Model != model || req.Request.Thinking != effort {
		t.Errorf("request target = %s/%s effort=%q, want %s/%s effort=%q", req.Upstream, req.Request.Model, req.Request.Thinking, upstream, model, effort)
	}
}

func TestDelegatedModelTargetAndInheritance(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	cfg := delegateTargetGateway(t, func(req wire.StreamRequest) string {
		switch {
		case delegFrom(req.Request, "GRAND-INHERIT"):
			checkDelegateWireTarget(t, req, "checks", "checker", "high")
			return answer("grandchild inherits")
		case delegFrom(req.Request, "GRAND-DEFAULT"):
			checkDelegateWireTarget(t, req, "checks", "other-checker", "")
			return answer("grandchild clears effort")
		case delegFrom(req.Request, "CHILD-SELECTED"):
			checkDelegateWireTarget(t, req, "checks", "checker", "high")
			if delegReplies(req.Request) == 0 {
				return calls(
					delegBlock("inherit", map[string]any{"brief": "GRAND-INHERIT"}),
					delegBlock("default", map[string]any{"brief": "GRAND-DEFAULT", "model": "other-checker", "effort": "default"}),
				)
			}
			return answer("selected child done")
		case delegFrom(req.Request, "CHILD-INHERIT"):
			checkDelegateWireTarget(t, req, "primary", "coordinator", "")
			return answer("child inherits")
		default:
			checkDelegateWireTarget(t, req, "primary", "coordinator", "")
			if delegReplies(req.Request) == 0 {
				return calls(
					delegBlock("selected", map[string]any{"brief": "CHILD-SELECTED", "upstream": "checks", "model": "checker", "effort": "high", "allow_delegation": true}),
					delegBlock("inherit", map[string]any{"brief": "CHILD-INHERIT"}),
				)
			}
			return answer("root done")
		}
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: cfg}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	root := delegRecord(t, rt, seen.accepted(t).RunID)
	if len(root.Children) != 2 {
		t.Fatalf("root children = %d, want 2", len(root.Children))
	}
	chosen := delegRecord(t, rt, root.Children[0].RunID)
	sibling := delegRecord(t, rt, root.Children[1].RunID)
	if len(chosen.Children) != 2 {
		t.Fatalf("selected child's children = %d, want 2", len(chosen.Children))
	}
	for _, tc := range []struct {
		rec                     runtime.RunRecord
		upstream, model, effort string
	}{
		{root, "primary", "coordinator", ""},
		{chosen, "checks", "checker", "high"},
		{sibling, "primary", "coordinator", ""},
		{delegRecord(t, rt, chosen.Children[0].RunID), "checks", "checker", "high"},
		{delegRecord(t, rt, chosen.Children[1].RunID), "checks", "other-checker", ""},
	} {
		if tc.rec.Endpoint != cfg.Endpoint || tc.rec.Upstream != tc.upstream || tc.rec.Model != tc.model || tc.rec.Effort != tc.effort || tc.rec.Outcome != "completed" {
			t.Errorf("record %s: endpoint=%s target=%s/%s effort=%q outcome=%s; want endpoint=%s target=%s/%s effort=%q outcome=completed",
				tc.rec.RunID, tc.rec.Endpoint, tc.rec.Upstream, tc.rec.Model, tc.rec.Effort, tc.rec.Outcome, cfg.Endpoint, tc.upstream, tc.model, tc.effort)
		}
	}
}

func TestDelegationRefusesUnsupportedEffort(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	cfg := delegateTargetGateway(t, func(req wire.StreamRequest) string {
		if delegFrom(req.Request, "UNSUPPORTED") {
			t.Error("delegation with unsupported effort dispatched")
			return answer("should not run")
		}
		if delegReplies(req.Request) == 0 {
			return calls(delegBlock("unsupported", map[string]any{"brief": "UNSUPPORTED", "upstream": "checks", "model": "checker", "effort": "low"}))
		}
		for _, msg := range req.Request.Messages {
			if msg.CallID == "unsupported" && msg.IsError && strings.Contains(msg.Text(), "does not support reasoning effort low") {
				return answer("root received refusal")
			}
		}
		t.Error("parent did not receive an unsupported effort refusal")
		return answer("root done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: cfg}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if root := delegRecord(t, rt, seen.accepted(t).RunID); len(root.Children) != 0 {
		t.Fatalf("admitted %d children after an effort refusal", len(root.Children))
	}
}

func TestDelegationDoesNotFallBackFromUnavailableTarget(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	var requests atomic.Int32
	cfg := delegateTargetGateway(t, func(req wire.StreamRequest) string {
		if delegFrom(req.Request, "UNAVAILABLE") {
			requests.Add(1)
			checkDelegateWireTarget(t, req, "missing-upstream", "coordinator", "")
			return ""
		}
		if delegReplies(req.Request) == 0 {
			return calls(delegBlock("missing", map[string]any{"brief": "UNAVAILABLE", "upstream": "missing-upstream"}))
		}
		return answer("root done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: cfg}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if sent := requests.Load(); sent != 1 {
		t.Errorf("unavailable child sent %d requests, want 1", sent)
	}
	child := delegOnly(t, &seen, runtime.EventChildSettled)
	if rec := delegRecord(t, rt, child.RunID); rec.Upstream != "missing-upstream" || rec.Model != "coordinator" || rec.Outcome != "failed" {
		t.Errorf("unavailable child's record target=%s/%s outcome=%s", rec.Upstream, rec.Model, rec.Outcome)
	}
}
