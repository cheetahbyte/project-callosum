//go:build darwin || linux

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// The host and every bridge below run as separate processes of the
// re-executed test binary (see TestMain), against one loopback Soma, as
// the desktop app runs them. Steps wait for lines and model requests,
// never for time to pass.

// bridgeLine is one line a bridge writes, decoded with every field of the
// contract.
type bridgeLine struct {
	Version    int             `json:"version"`
	Host       *wire.HostInfo  `json:"host"`
	Runs       []wire.Snapshot `json:"runs"`
	Run        *wire.Snapshot  `json:"run"`
	Duplicate  *bool           `json:"duplicate"`
	SteeringID string          `json:"steering_id"`
	Frame      *wire.Frame     `json:"frame"`
	Error      *wire.Error     `json:"error"`
	raw        string
}

// bridgeProc is a running `host bridge` process with its request sent.
type bridgeProc struct {
	cmd   *exec.Cmd
	lines chan bridgeLine
	diag  bytes.Buffer
	done  chan struct{}
}

func spawnBridge(t *testing.T, dir string, env []string, request string) *bridgeProc {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$", "--", "host", "bridge") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append([]string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}, env...)
	cmd.Stdin = strings.NewReader(request)
	b := &bridgeProc{cmd: cmd, lines: make(chan bridgeLine, 256), done: make(chan struct{})}
	cmd.Stderr = &b.diag
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(b.done)
		defer close(b.lines)
		scan := bufio.NewScanner(out)
		scan.Buffer(nil, 16<<20)
		for scan.Scan() {
			var l bridgeLine
			if err := json.Unmarshal(scan.Bytes(), &l); err != nil {
				t.Errorf("bridge wrote a line that is not JSON: %q", scan.Text())
				continue
			}
			l.raw = scan.Text()
			b.lines <- l
		}
		_, _ = io.Copy(io.Discard, out)
	}()
	return b
}

// next returns the next line, failing if the bridge exits first.
func (b *bridgeProc) next(t *testing.T) bridgeLine {
	t.Helper()
	l, ok := <-b.lines
	if !ok {
		t.Fatalf("bridge ended early:\n%s", b.diag.String())
	}
	return l
}

// rest waits for the bridge and returns its remaining lines and status.
func (b *bridgeProc) rest(t *testing.T) ([]bridgeLine, int) {
	t.Helper()
	var lines []bridgeLine
	for l := range b.lines {
		lines = append(lines, l)
	}
	<-b.done
	code := 0
	if err := b.cmd.Wait(); err != nil {
		exit, ok := err.(*exec.ExitError) //nolint:errorlint // Wait returns *exec.ExitError unwrapped.
		if !ok {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return lines, code
}

// bridge runs one bridge operation to its end.
func bridge(t *testing.T, dir string, env []string, request string) ([]bridgeLine, int) {
	t.Helper()
	return spawnBridge(t, dir, env, request).rest(t)
}

// bridgeOne runs an operation that answers with one line and exit 0.
func bridgeOne(t *testing.T, dir string, env []string, request string) bridgeLine {
	t.Helper()
	lines, code := bridge(t, dir, env, request)
	if code != 0 || len(lines) != 1 || lines[0].Version != 1 || lines[0].Error != nil {
		t.Fatalf("bridge %s exited %d with %s", request, code, rawLines(lines))
	}
	return lines[0]
}

// bridgeRefused runs an operation that must fail with code and exit 1.
func bridgeRefused(t *testing.T, dir string, env []string, request string, code wire.ErrorCode) {
	t.Helper()
	lines, status := bridge(t, dir, env, request)
	if status != 1 || len(lines) != 1 || lines[0].Version != 1 || lines[0].Error == nil || lines[0].Error.Code != code || lines[0].Error.Message == "" {
		t.Fatalf("bridge %s exited %d with %s, want error %s", request, status, rawLines(lines), code)
	}
}

func rawLines(lines []bridgeLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.raw + "\n")
	}
	return b.String()
}

func request(fields map[string]any) string {
	fields["version"] = 1
	b, _ := json.Marshal(fields)
	return string(b)
}

// observed folds frames into the text and outcome a client shows.
type observed struct {
	text, outcome string
	cursor        uint64
	steering      []string
}

func (o *observed) apply(t *testing.T, l bridgeLine) {
	t.Helper()
	if l.Version != 1 || l.Frame == nil {
		t.Fatalf("observe line = %s, want a frame", l.raw)
	}
	f := l.Frame
	o.cursor = f.Cursor
	if s := f.Snapshot; s != nil {
		o.text = s.Text // a snapshot replaces what was shown
		if s.Result != nil {
			o.outcome = s.Result.Outcome
		}
		return
	}
	switch f.Event.Kind {
	case wire.EventText:
		o.text += f.Event.Text
	case wire.EventSteering:
		o.steering = append(o.steering, f.Event.Steering.ID)
	case wire.EventOutcome:
		o.outcome = f.Event.Result.Outcome
	default:
	}
}

func TestBridgeDrivesDurableWorkAcrossClosedClients(t *testing.T) {
	const (
		prompt   = "bridge-prompt-sentinel: write the note"
		steering = "bridge-steering-sentinel: also say steered"
		reply    = "Steered and written."
		second   = "Second turn."
	)
	gate := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			select {
			case <-gate:
			case <-s.r.Context().Done():
				return
			}
			s.line(`{"done":true,"message":` + calls("", callBlock("w1", "write", `{"path":"note.txt","content":"bridged\n"}`)) + `}`)
		case 1:
			s.answer(reply)
		case 2:
			s.answer(second)
		case 3:
			s.block()
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	home, ws := shortHome(t), t.TempDir()
	canonical, err := filepath.EvalSymlinks(ws)
	if err != nil {
		t.Fatal(err)
	}
	env := hostEnv(p, home)
	start := request(map[string]any{"op": "start", "request_id": "desk-1", "prompt": prompt})

	// 1. Without a host nothing starts and nothing is started for it.
	bridgeRefused(t, ws, env, request(map[string]any{"op": "status"}), "unavailable")
	bridgeRefused(t, ws, env, start, "unavailable")

	host, serving := served(t, ws, env)
	status := bridgeOne(t, ws, env, request(map[string]any{"op": "status"}))
	if h := status.Host; h == nil || h.Workspace != canonical || !h.Durable || strconv.Itoa(h.PID) != field(t, serving, "pid=") {
		t.Fatalf("status = %s, want the durable host of %s", status.raw, canonical)
	}

	// 2. start answers once the run is accepted and leaves it to the host.
	started := bridgeOne(t, ws, env, start)
	if started.Run == nil || started.Run.RunID == "" || started.Run.ConversationID == "" || started.Duplicate == nil || *started.Duplicate {
		t.Fatalf("start = %s, want a new run", started.raw)
	}
	run := *started.Run
	p.next(0)
	listed := bridgeOne(t, ws, env, request(map[string]any{"op": "list"}))
	if len(listed.Runs) != 1 || listed.Runs[0].RunID != run.RunID || listed.Runs[0].Status != wire.StatusActive {
		t.Fatalf("list = %s, want the run active", listed.raw)
	}

	// 3. An observer that is killed, as when the app closes, cancels nothing.
	var seen observed
	watcher := spawnBridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": run.RunID}))
	first := watcher.next(t)
	if first.Frame == nil || first.Frame.Snapshot == nil || first.Frame.Snapshot.Status != wire.StatusActive {
		t.Fatalf("first observe line = %s, want an active snapshot", first.raw)
	}
	seen.apply(t, first)
	if err := watcher.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, _ = watcher.rest(t)

	// 4. Resending the start after reopening starts nothing new.
	again := bridgeOne(t, ws, env, start)
	if again.Run == nil || again.Run.RunID != run.RunID || again.Duplicate == nil || !*again.Duplicate {
		t.Fatalf("resent start = %s, want run %s, duplicate", again.raw, run.RunID)
	}
	if still := bridgeOne(t, ws, env, request(map[string]any{"op": "list"})); len(still.Runs) != 1 || still.Runs[0].RunID != run.RunID {
		t.Fatalf("list after the observer left = %s", still.raw)
	}
	next := request(map[string]any{"op": "start", "request_id": "desk-2", "prompt": "the second turn", "conversation_id": run.ConversationID})
	bridgeRefused(t, ws, env, next, wire.CodeConversationBusy)

	// 5. Steering is recorded once across a resend.
	steer := request(map[string]any{"op": "steer", "run_id": run.RunID, "request_id": "steer-1", "message": steering})
	steered := bridgeOne(t, ws, env, steer)
	if steered.SteeringID == "" {
		t.Fatalf("steer = %s, want a steering ID", steered.raw)
	}
	if again := bridgeOne(t, ws, env, steer); again.SteeringID != steered.SteeringID {
		t.Errorf("resent steer = %s, want %s", again.raw, steered.SteeringID)
	}

	// 6. Reattaching after the last cursor shown follows the run to its end.
	follower := spawnBridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": run.RunID, "after": seen.cursor}))
	close(gate)
	lines, code := follower.rest(t)
	if code != 0 || len(lines) == 0 {
		t.Fatalf("observe exited %d:\n%s%s", code, rawLines(lines), follower.diag.String())
	}
	for _, l := range lines {
		seen.apply(t, l)
	}
	if seen.text != reply || seen.outcome != "completed" || !slices.Contains(seen.steering, steered.SteeringID) {
		t.Errorf("observed text %q outcome %q steering %v, want %q completed %s", seen.text, seen.outcome, seen.steering, reply, steered.SteeringID)
	}
	if got := strings.Join(p.latest(), "\n"); !strings.Contains(got, steering) {
		t.Errorf("the steering did not reach the model request after the tool call:\n%s", got)
	}
	// The write was asked for under the old objective, so it never started.
	if _, err := os.Stat(filepath.Join(ws, "note.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a tool call requested before the steering ran: %v", err)
	}
	bridgeRefused(t, ws, env, request(map[string]any{"op": "steer", "run_id": run.RunID, "request_id": "steer-2", "message": "late"}), wire.CodeNotSteerable)

	// 7. The same conversation continues as its next run.
	cont := bridgeOne(t, ws, env, next)
	if cont.Run == nil || cont.Run.ConversationID != run.ConversationID || cont.Run.RunID == run.RunID {
		t.Fatalf("continuation = %s, want a new run of %s", cont.raw, run.ConversationID)
	}
	lines, code = bridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": cont.Run.RunID}))
	var two observed
	for _, l := range lines {
		two.apply(t, l)
	}
	if code != 0 || two.text != second || two.outcome != "completed" {
		t.Errorf("continuation observed %q %q, exit %d", two.text, two.outcome, code)
	}

	// 8. Only an explicit cancel stops a run.
	held := bridgeOne(t, ws, env, request(map[string]any{"op": "start", "request_id": "desk-3", "prompt": "wait"}))
	p.next(1)
	p.next(2)
	p.next(3)
	cancelled := bridgeOne(t, ws, env, request(map[string]any{"op": "cancel", "run_id": held.Run.RunID}))
	if cancelled.Run == nil || cancelled.Run.RunID != held.Run.RunID || cancelled.Run.Status == wire.StatusActive {
		t.Fatalf("cancel = %s, want stopping or ended", cancelled.raw)
	}
	lines, code = bridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": held.Run.RunID}))
	var stopped observed
	for _, l := range lines {
		stopped.apply(t, l)
	}
	if code != 0 || stopped.outcome != "cancelled" {
		t.Errorf("cancelled run observed outcome %q, exit %d", stopped.outcome, code)
	}
	bridgeRefused(t, ws, env, request(map[string]any{"op": "observe", "run_id": "no-such-run"}), wire.CodeUnknownRun)

	// 9. After a host restart the run is reported from the work history.
	stopHost(t, host)
	host2, _ := served(t, ws, env)
	lines, code = bridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": run.RunID, "after": seen.cursor}))
	if code != 0 || len(lines) != 1 || lines[0].Frame == nil || lines[0].Frame.Snapshot == nil || !lines[0].Frame.Snapshot.Saved ||
		lines[0].Frame.Snapshot.Text != reply || lines[0].Frame.Snapshot.Result.Outcome != "completed" {
		t.Errorf("observe after restart exited %d:\n%s", code, rawLines(lines))
	}
	if dup := bridgeOne(t, ws, env, start); dup.Run.RunID != run.RunID || !*dup.Duplicate {
		t.Errorf("start after restart = %s, want the saved run", dup.raw)
	}
	if n := p.count(); n != 4 {
		t.Errorf("Soma saw %d model requests, want 4", n)
	}
	stopHost(t, host2)
	wantNoSecrets(t, p, status.raw, started.raw, listed.raw, steered.raw, rawLines(lines))
	if strings.Contains(steered.raw+rawLines(lines), steering) {
		t.Errorf("a bridge echoed the steering text")
	}
}

func TestBridgeStartsWithExplicitModelSelection(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	ws, env := t.TempDir(), hostEnv(p, shortHome(t))
	host, _ := served(t, ws, env)
	// The bridge has only the home directory, not the host's Soma configuration.
	catalog := bridgeOne(t, ws, env[4:], `{"version":1,"op":"models"}`)
	if !strings.Contains(catalog.raw, `"upstream":"alternate","id":"low-model","efforts":["off","low"]`) {
		t.Fatalf("catalog = %s", catalog.raw)
	}
	l := bridgeOne(t, ws, env, `{"version":1,"op":"start","request_id":"custom","prompt":"hello","upstream":"alternate","model":"other-model","effort":"high"}`)
	if l.Run == nil || l.Run.Upstream != "alternate" || l.Run.Model != "other-model" {
		t.Fatalf("start = %s, want alternate/other-model", l.raw)
	}
	p.next(0)
	p.mu.Lock()
	got := p.reqs[0]
	p.mu.Unlock()
	if got.Model != "other-model" || got.Thinking != "high" {
		t.Errorf("inference used %s effort %q, want other-model effort high", got.Model, got.Thinking)
	}
	stopHost(t, host)
}

func TestBridgeRetryConflictsWhenModelSelectionChanges(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	ws, env := t.TempDir(), hostEnv(p, shortHome(t))
	host, _ := served(t, ws, env)
	start := request(map[string]any{"op": "start", "request_id": "custom", "prompt": "hello", "upstream": "alternate", "model": "other-model", "effort": "high"})
	first := bridgeOne(t, ws, env, start)
	if dup := bridgeOne(t, ws, env, start); dup.Run == nil || dup.Run.RunID != first.Run.RunID || dup.Duplicate == nil || !*dup.Duplicate {
		t.Fatalf("retry = %s, want the original run as a duplicate", dup.raw)
	}
	for _, changed := range []string{
		strings.Replace(start, `"alternate"`, `"fixture"`, 1),
		strings.Replace(start, `"other-model"`, `"test-model"`, 1),
		strings.Replace(start, `"high"`, `"low"`, 1),
	} {
		bridgeRefused(t, ws, env, changed, wire.CodeRequestConflict)
	}
	p.next(0)
	stopHost(t, host)
	if n := p.count(); n != 1 {
		t.Errorf("Soma saw %d model requests, want 1", n)
	}
}

func TestDesktopSkillBridgeActivatesOnlyTheSelectedTurn(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	ws, env := t.TempDir(), hostEnv(p, shortHome(t))
	putDesktopSkill(t, ws, "release", "---\nname: release\ndescription: Release\n---\nHOSTED_RELEASE_BODY\n")
	host, _ := served(t, ws, append(env, "HOME="+t.TempDir()))
	bridgeRefused(t, ws, env, `{"version":1,"op":"start","request_id":"pick","prompt":"hello","skill":"missing"}`, wire.CodeInvalidRequest)
	if n := p.count(); n != 0 {
		t.Fatalf("refusal sent %d model requests", n)
	}
	start := `{"version":1,"op":"start","request_id":"pick","prompt":"hello","skill":"release"}`
	first := bridgeOne(t, ws, env, start)
	if first.Run == nil || first.Run.ConversationID == "" {
		t.Fatalf("start response = %s", first.raw)
	}
	bridgeRefused(t, ws, env, strings.Replace(start, `"release"`, `"missing"`, 1), wire.CodeRequestConflict)
	bridgeRefused(t, ws, env, strings.Replace(start, `"release"`, `"release","attachments":["/tmp/a"]`, 1), wire.CodeRequestConflict)
	p.next(0)
	if _, code := bridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": first.Run.RunID})); code != 0 {
		t.Fatalf("observe exited %d", code)
	}
	bridgeOne(t, ws, env, request(map[string]any{"op": "start", "request_id": "next", "conversation_id": first.Run.ConversationID, "prompt": "continue"}))
	p.next(1)
	p.mu.Lock()
	initial, continuation := p.reqs[0], p.reqs[1]
	p.mu.Unlock()
	if !strings.Contains(initial.System, "<skill name=\"release\" source=\"project\">\nHOSTED_RELEASE_BODY\n</skill>") || strings.Contains(continuation.System, "HOSTED_RELEASE_BODY") {
		t.Fatalf("hosted system prompts did not isolate the selected skill: %q, %q", initial.System, continuation.System)
	}
	stopHost(t, host)
}

func TestBridgeRefusesInvalidRequests(t *testing.T) {
	ws := t.TempDir()
	env := []string{"CALLOSUM_HOME=" + shortHome(t)}
	for name, in := range map[string]string{
		"empty":                 "",
		"not json":              "start",
		"no version":            `{"op":"status"}`,
		"version 2":             `{"version":2,"op":"status"}`,
		"unknown op":            `{"version":1,"op":"serve"}`,
		"unknown field":         `{"version":1,"op":"status","socket":"/tmp/x"}`,
		"trailing data":         `{"version":1,"op":"status"} {"version":1,"op":"list"}`,
		"foreign field":         `{"version":1,"op":"list","run_id":"r"}`,
		"start no id":           `{"version":1,"op":"start","prompt":"p"}`,
		"start endpoint":        `{"version":1,"op":"start","request_id":"r","prompt":"p","endpoint":"http://localhost"}`,
		"gateway auth override": `{"version":1,"op":"start","request_id":"r","prompt":"p","token":null}`,
		"status upstream":       `{"version":1,"op":"status","upstream":"alternate"}`,
		"status model":          `{"version":1,"op":"status","model":"other-model"}`,
		"status effort":         `{"version":1,"op":"status","effort":"high"}`,
		"start blank":           `{"version":1,"op":"start","request_id":"r","prompt":"  "}`,
		"start bad id":          `{"version":1,"op":"start","request_id":"has space","prompt":"p"}`,
		"observe no run":        `{"version":1,"op":"observe"}`,
		"cancel no run":         `{"version":1,"op":"cancel"}`,
		"steer no text":         `{"version":1,"op":"steer","run_id":"r","request_id":"s"}`,
		"steer with skill":      `{"version":1,"op":"steer","run_id":"r","request_id":"s","message":"m","skill":"release"}`,
		"steer with file":       `{"version":1,"op":"steer","run_id":"r","request_id":"s","message":"m","attachments":["/tmp/a"]}`,
		"start null skill":      `{"version":1,"op":"start","request_id":"s","prompt":"p","skill":null}`,
		"start empty skill":     `{"version":1,"op":"start","request_id":"s","prompt":"p","skill":""}`,
		"steer no id":           `{"version":1,"op":"steer","run_id":"r","message":"m"}`,
		"negative cursor":       `{"version":1,"op":"observe","run_id":"r","after":-1}`,
	} {
		lines, code := bridge(t, ws, env, in)
		if code != 1 || len(lines) != 1 || lines[0].Error == nil || lines[0].Error.Code != wire.CodeInvalidRequest || lines[0].Version != 1 {
			t.Errorf("%s: exited %d with %s", name, code, rawLines(lines))
		}
	}
	if lines, code := bridge(t, ws, env, `{"version":1,"op":"status"}`); code != 1 || len(lines) != 1 || lines[0].Error == nil || lines[0].Error.Code != "unavailable" {
		t.Errorf("a valid request without a host exited %d with %s", code, rawLines(lines))
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$", "--", "host", "bridge", "extra") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir, cmd.Env = ws, append([]string{"CALLOSUM_TEST_CHILD=1"}, env...)
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || !strings.Contains(string(out), `"invalid_request"`) { //nolint:errorlint // Output returns *exec.ExitError unwrapped.
		t.Errorf("bridge with an argument: %v, %q", err, out)
	}
}
