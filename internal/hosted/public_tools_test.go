//go:build darwin || linux

package hosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// writeThenAnswer scripts writes tool rounds, each behind gate, and an answer.
func writeThenAnswer(writes int, gate <-chan struct{}) func(int, *somaSession) {
	return func(n int, s *somaSession) {
		s.start()
		if !s.wait(gate) {
			return
		}
		if n < writes {
			s.toolCall(fmt.Sprintf("w%d", n), "write", fmt.Sprintf(`{"path":"note%d","content":"x\n"}`, n))
			return
		}
		s.answer("Written.")
	}
}

// wantWrites checks that ops are exactly the finished writes, in order.
func wantWrites(t *testing.T, what string, ops []callosum.ToolOperation, writes int) {
	t.Helper()
	if len(ops) != writes {
		t.Fatalf("%s: %d operations, want %d: %s", what, len(ops), writes, dump(ops))
	}
	seen := map[string]bool{}
	for i, op := range ops {
		if op.Name != "write" || op.Phase != callosum.ToolFinished || op.Outcome != "ok" || op.ChangedPath != fmt.Sprintf("note%d", i) || seen[op.OperationID] {
			t.Errorf("%s: operation %d = %s", what, i, dump(op))
		}
		seen[op.OperationID] = true
	}
}

func TestTrackRestoresToolsMissedOutsideTheWindowAndAfterARestart(t *testing.T) {
	ctx := testCtx(t)
	const writes = 6
	gate := make(chan struct{})
	e := newPublicEnv(t, writeThenAnswer(writes, gate))
	host := serveHost(t, e.path, hosted.Options{Runtime: e.runtime(runtime.Seams{}), RetainEvents: 2})
	px := newProxy(t, e.path, nil)
	c := e.open(ctx, callosum.Options{Socket: px.path})
	watcher := e.open(ctx, callosum.Options{})
	runID := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-tools", Prompt: "write"}).Run.RunID

	finishedWrites := func(s *callosum.RunState) int {
		n := 0
		for _, op := range s.Tools {
			if op.Phase == callosum.ToolFinished {
				n++
			}
		}
		return n
	}
	var state callosum.RunState
	held, resume := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	reported := map[string]int{}
	snapshots := 0
	go func() {
		blocked := false
		done <- c.Track(ctx, runID, &state, func(f callosum.Frame) error {
			if f.Snapshot != nil {
				snapshots++
			}
			if f.Event != nil && f.Event.Kind == callosum.EventTool && f.Event.Tool.Phase == callosum.ToolFinished {
				reported[f.Event.Tool.OperationID]++
			}
			if !blocked && finishedWrites(&state) == 1 {
				blocked = true
				close(held)
				<-resume
			}
			return nil
		})
	}()
	release(ctx, t, gate)
	receive(ctx, t, held)

	var ahead callosum.RunState
	reached := make(chan error, 1)
	go func() {
		reached <- watcher.Track(ctx, runID, &ahead, func(callosum.Frame) error {
			if finishedWrites(&ahead) == writes-1 {
				return errStop
			}
			return nil
		})
	}()
	for range writes - 2 {
		release(ctx, t, gate)
	}
	if err := receive(ctx, t, reached); !errors.Is(err, errStop) {
		t.Fatal(err)
	}
	px.drop()
	close(resume)
	release(ctx, t, gate)
	release(ctx, t, gate)
	if err := receive(ctx, t, done); err != nil {
		t.Fatalf("Track: %v", err)
	}
	wantWrites(t, "after the gap", state.Tools, writes)
	if snapshots < 2 || state.Text != "Written." || state.Status != callosum.StatusEnded {
		t.Errorf("after %d snapshots the run is %s", snapshots, dump(state.View))
	}
	for id, n := range reported {
		if n != 1 {
			t.Errorf("the finish of %s was delivered %d times", id, n)
		}
	}

	var restored callosum.RunState // as a restarted program would load it
	if err := json.Unmarshal([]byte(dump(ahead)), &restored); err != nil {
		t.Fatal(err)
	}
	if err := watcher.Track(ctx, runID, &restored, nil); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, "resumed from saved state", restored.Tools, writes)

	if err := host.stop(); err != nil {
		t.Fatal(err)
	}
	e.serve(e.runtime(runtime.Seams{}))
	if err := c.Track(ctx, runID, &state, nil); err != nil || !state.Saved {
		t.Fatalf("Track after the restart = %s, %v", dump(state.View), err)
	}
	wantWrites(t, "same client after a restart", state.Tools, writes)
	var fresh callosum.RunState
	if err := c.Track(ctx, runID, &fresh, nil); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, "new client after a restart", fresh.Tools, writes)

	var paged []callosum.ToolOperation
	after, pages := int64(0), 0
	for {
		page, err := c.Tools(ctx, runID, after, 4)
		if err != nil || len(page.Operations) > 4 {
			t.Fatalf("page = %s, %v", dump(page), err)
		}
		paged, pages = append(paged, page.Operations...), pages+1
		if after = page.Next; after == 0 {
			break
		}
	}
	wantWrites(t, "paged", paged, writes)
	if pages != 2 {
		t.Errorf("%d pages of 4, want 2", pages)
	}
	if err := c.Track(ctx, "another-run", &state, nil); err == nil {
		t.Error("the state of one run was used for another")
	}
	if _, err := c.Tools(ctx, "unknown", 0, 0); !callosum.IsCode(err, callosum.CodeUnknownRun) {
		t.Errorf("tools of an unknown run = %v, want %s", err, callosum.CodeUnknownRun)
	}
	e.wantModelRequests(writes + 1)
}

func TestToolPagesIncludeAFinishThatIsNotSavedYet(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{}, 2)
	gate <- struct{}{}
	gate <- struct{}{}
	e := newPublicEnv(t, writeThenAnswer(1, gate))
	saving, save := make(chan struct{}), make(chan struct{})
	e.serve(e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "before-confirmation" {
			close(saving)
			<-save
		}
	}}))
	c := e.open(ctx, callosum.Options{})
	runID := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-gap", Prompt: "write"}).Run.RunID
	receive(ctx, t, saving)
	page, err := c.Tools(ctx, runID, 0, 0)
	close(save)
	if err != nil {
		t.Fatal(err)
	}
	wantWrites(t, "reported but unsaved", page.Operations, 1)
	if err = c.Track(ctx, runID, new(callosum.RunState), nil); err != nil {
		t.Fatal(err)
	}
}

func TestAToolWithoutAResultIsUnsettledOnceItsRunIsDead(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{}, 1)
	gate <- struct{}{}
	e := newPublicEnv(t, writeThenAnswer(1, gate))
	rt := e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(crashed{})
		}
	}})
	var runID string
	func() {
		defer func() {
			if r := recover(); r != (crashed{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, _ = rt.Run(ctx, runtime.Request{Prompt: "write"}, func(ev runtime.Event) {
			if ev.Kind == runtime.EventAccepted {
				runID = ev.RunID
			}
		})
	}()
	e.serve(e.runtime(runtime.Seams{}))

	c := e.open(ctx, callosum.Options{})
	page, err := c.Tools(ctx, runID, 0, 0)
	if err != nil || len(page.Operations) != 1 || page.Operations[0].Phase != callosum.ToolUnsettled || page.Operations[0].Effect != "unknown" {
		t.Errorf("page = %s, %v; want one unsettled operation", dump(page), err)
	}
	var state callosum.RunState
	if err = c.Track(ctx, runID, &state, nil); err != nil {
		t.Fatal(err)
	}
	if state.Result == nil || state.Result.Outcome != "interrupted" || len(state.Tools) != 1 ||
		state.Tools[0].Phase != callosum.ToolUnsettled || state.Tools[0].Effect != "unknown" {
		t.Errorf("state = %s, want one unsettled operation with an unknown effect", dump(state))
	}
}

func TestToolPagesRefuseBadPositions(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newPublicEnv(t, writeThenAnswer(0, gate))
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	runID := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-bad", Prompt: "write"}).Run.RunID
	for _, q := range []string{"after=-1", "after=x", "limit=0", "limit=501", "limit=x"} {
		if status := rawGetStatus(ctx, t, e.path, "/v1/runs/"+runID+"/operations?"+q); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, status)
		}
	}
	release(ctx, t, gate)
	if page, err := c.Tools(ctx, runID, 0, 0); err != nil || len(page.Operations) != 0 || page.Next != 0 || !slices.Equal(page.Operations, nil) {
		t.Errorf("tools of a run without any = %s, %v", dump(page), err)
	}
}

func rawGetStatus(ctx context.Context, t *testing.T, sock, path string) int {
	t.Helper()
	hc := unixHTTP(sock)
	defer hc.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://host"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func unixHTTP(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
}
