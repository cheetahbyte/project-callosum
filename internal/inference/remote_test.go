package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// remoteFixture answers computer calls with fn and records them.
type remoteFixture struct {
	fixed bool
	fn    func(ctx context.Context, c RemoteCall) RemoteResult

	mu    sync.Mutex
	calls []RemoteCall
}

func (r *remoteFixture) Preselected() bool { return r.fixed }

func (r *remoteFixture) Handle(ctx context.Context, c RemoteCall) (RemoteResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
	return r.fn(ctx, c), nil
}

func (r *remoteFixture) seen() []RemoteCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func remoteReport(c RemoteCall, status, result string) RemoteResult {
	if result == "" {
		return RemoteResult{Report: fmt.Sprintf(`{"operation_id":%q,"status":%q,"error":"fixture"}`, c.OperationID, status)}
	}
	return RemoteResult{Report: fmt.Sprintf(`{"operation_id":%q,"status":%q,"result":%s}`, c.OperationID, status, result)}
}

// runRemote runs replies against remote and returns the fixture, the
// finished tool operations and the result.
func runRemote(t *testing.T, remote *remoteFixture, replies ...soma.Message) (*fixture, []ToolInfo, Result) {
	t.Helper()
	f := newFixture(t, scripted(replies...))
	var rec recorder
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := RunEphemeral(ctx, f.config(), "use a computer", rec.observe, Tools{Call: (&handler{}).call, Remote: remote})
	if err != nil {
		t.Fatal(err)
	}
	var ops []ToolInfo
	for _, e := range rec.all() {
		if e.Kind == EventTool && e.Tool.Phase == ToolFinished {
			ops = append(ops, e.Tool)
		}
	}
	return f, ops, res
}

func offered(f *fixture, n int) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for _, s := range f.bodies[n].Request.Tools {
		if strings.HasPrefix(s.Name, "computer_") {
			out[s.Name] = string(s.Schema)
		}
	}
	return out
}

func TestComputerToolsNameTheirTargetUnlessItWasPreselected(t *testing.T) {
	done := reply("done", soma.StopEnd, nil)
	ok := func(_ context.Context, c RemoteCall) RemoteResult { return remoteReport(c, "ok", `{}`) }

	f, _, _ := runRemote(t, &remoteFixture{fn: ok}, done)
	got := offered(f, 0)
	for _, name := range []string{"computer_discover", "computer_list", "computer_read", "computer_edit", "computer_shell", "computer_transfer", "computer_desktop"} {
		schema, found := got[name]
		if !found {
			t.Errorf("%s is not offered", name)
			continue
		}
		var s struct{ Required []string }
		if err := json.Unmarshal([]byte(schema), &s); err != nil {
			t.Fatal(err)
		}
		if name != "computer_discover" && !slices.Contains(s.Required, "computer") {
			t.Errorf("%s does not require a computer: %s", name, schema)
		}
	}

	f, _, _ = runRemote(t, &remoteFixture{fixed: true, fn: ok}, done)
	got = offered(f, 0)
	if len(got) != 3 {
		t.Errorf("a preselected run is offered %v", got)
	}
	for name, schema := range got {
		if strings.Contains(schema, `"computer"`) || strings.Contains(schema, `"workspace"`) {
			t.Errorf("%s of a preselected run can name a target: %s", name, schema)
		}
	}
}

func TestInvalidComputerCallsAreNotDispatched(t *testing.T) {
	for name, c := range map[string]struct{ tool, args string }{
		"no computer":        {"computer_shell", `{"workspace":"docs","command":"pwd"}`},
		"no workspace":       {"computer_read", `{"computer":"cmp_a","path":"a"}`},
		"path outside":       {"computer_read", `{"computer":"cmp_a","workspace":"docs","path":"../a"}`},
		"model sets the run": {"computer_desktop", `{"computer":"cmp_a","action":"apps","run":"other"}`},
		"model releases":     {"computer_desktop", `{"computer":"cmp_a","action":"release"}`},
		"unknown action":     {"computer_desktop", `{"computer":"cmp_a","action":"reboot"}`},
	} {
		t.Run(name, func(t *testing.T) {
			remote := &remoteFixture{fn: func(_ context.Context, c RemoteCall) RemoteResult { return remoteReport(c, "ok", `{}`) }}
			f, ops, _ := runRemote(t, remote, toolReply("", callBlock("c", c.tool, c.args)), reply("done", soma.StopEnd, nil))
			if n := len(remote.seen()); n != 0 || len(ops) != 1 || ops[0].Outcome != ToolRejected {
				t.Errorf("dispatched %d calls, operations %+v", n, ops)
			}
			if m := sentResult(t, f, 1, "c"); !m.IsError {
				t.Error("the model was not told")
			}
		})
	}
}

func TestScreenshotReachesTheModelAsAnImage(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfixture-pixels")
	remote := &remoteFixture{fn: func(_ context.Context, c RemoteCall) RemoteResult {
		r := remoteReport(c, "ok", `{"text":"window 7"}`)
		r.PNG = png
		return r
	}}
	f, ops, res := runRemote(t, remote,
		toolReply("", callBlock("s", "computer_desktop", `{"computer":"cmp_a","action":"screenshot","window":7}`)),
		reply("I see it", soma.StopEnd, nil))
	if res.Outcome != OutcomeCompleted || len(ops) != 1 || ops[0].Name != "computer_desktop" || ops[0].Outcome != ToolOK {
		t.Fatalf("result %+v, operations %+v", res, ops)
	}
	call := remote.seen()[0]
	if call.RunID != res.RunID || call.OperationID != ops[0].OperationID {
		t.Errorf("call %+v does not name run %s and its operation", call, res.RunID)
	}
	m := sentResult(t, f, 1, "s")
	if len(m.Blocks) != 2 || m.Blocks[1].Type != soma.BlockImage || m.Blocks[1].MIME != "image/png" || m.Blocks[1].Blob == "" {
		t.Fatalf("result blocks = %+v", m.Blocks)
	}
	if !strings.Contains(m.Blocks[0].Text, "window 7") {
		t.Errorf("text = %q", m.Blocks[0].Text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bodies[1].Blobs[m.Blocks[1].Blob] == "" {
		t.Error("the image content was not available to send")
	}
	body, _ := json.Marshal(f.bodies[1])
	if bytes.Contains(body, []byte("fixture-pixels")) || bytes.Contains(body, []byte("iVBOR")) {
		t.Error("image bytes were sent as text")
	}
}

func TestOnlyRecentScreenshotsStayInTheContext(t *testing.T) {
	remote := &remoteFixture{fn: func(_ context.Context, c RemoteCall) RemoteResult {
		r := remoteReport(c, "ok", `{}`)
		r.PNG = []byte("\x89PNG\r\n\x1a\n" + c.OperationID)
		return r
	}}
	var replies []soma.Message
	for i := range maxScreenshots + 1 {
		replies = append(replies, toolReply("", callBlock(fmt.Sprintf("s%d", i), "computer_desktop", `{"computer":"cmp_a","action":"screenshot"}`)))
	}
	f, _, _ := runRemote(t, remote, append(replies, reply("done", soma.StopEnd, nil))...)
	last := maxScreenshots + 1
	images := 0
	for i := range last {
		for _, b := range sentResult(t, f, last, fmt.Sprintf("s%d", i)).Blocks {
			if b.Type == soma.BlockImage {
				images++
			}
		}
	}
	if images == 0 || images > maxScreenshots {
		t.Errorf("%d images were sent, want 1 to %d", images, maxScreenshots)
	}
	if m := sentResult(t, f, last, "s0"); m.Blocks[len(m.Blocks)-1].Type != soma.BlockText || !strings.Contains(m.Blocks[len(m.Blocks)-1].Text, "omitted") {
		t.Errorf("the oldest screenshot was dropped silently: %+v", m.Blocks)
	}
	if m := sentResult(t, f, last, fmt.Sprintf("s%d", last-1)); m.Blocks[len(m.Blocks)-1].Type != soma.BlockImage {
		t.Errorf("the newest screenshot is missing: %+v", m.Blocks)
	}
}

func TestComputerShellReportsTheRemoteExit(t *testing.T) {
	for name, c := range map[string]struct {
		result  string
		outcome ToolOutcome
		status  string
	}{
		"exit code": {`{"status":"exited","exit_code":3,"stdout":"out","stderr":"","truncated":false}`, ToolOK, "ok"},
		"timeout":   {`{"status":"timeout","stdout":"","stderr":"","truncated":false}`, ToolError, "ok"},
		"malformed": {`{"status":"exited"}`, ToolError, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			remote := &remoteFixture{fn: func(_ context.Context, rc RemoteCall) RemoteResult { return remoteReport(rc, "ok", c.result) }}
			_, ops, _ := runRemote(t, remote,
				toolReply("", callBlock("c", "computer_shell", `{"computer":"cmp_a","workspace":"docs","command":"make"}`)), reply("done", soma.StopEnd, nil))
			if len(ops) != 1 || ops[0].Outcome != c.outcome || ops[0].RemoteStatus != c.status {
				t.Fatalf("operations = %+v", ops)
			}
			if name == "exit code" && (ops[0].ShellStatus != "exited" || ops[0].ExitCode == nil || *ops[0].ExitCode != 3) {
				t.Errorf("operation = %+v", ops[0])
			}
		})
	}
}

func TestComputerEffects(t *testing.T) {
	desktop := func(action string) string { return `{"action":"` + action + `"}` }
	for _, c := range []struct{ name, args, status, want string }{
		{"computer_discover", `{}`, "ok", EffectNone},
		{"computer_read", `{}`, "ok", EffectNone},
		{"computer_edit", `{}`, "ok", EffectConfirmed},
		{"computer_shell", `{}`, "ok", EffectUntracked},
		{"computer_transfer", `{}`, "ok", EffectUntracked},
		{"computer_desktop", desktop("click"), "ok", EffectUntracked},
		{"computer_desktop", desktop("launch"), "ok", EffectUntracked},
		{"computer_desktop", desktop("screenshot"), "ok", EffectNone},
		{"computer_desktop", desktop("click"), "failed", EffectNone},
		{"computer_shell", `{}`, "disconnected", EffectNone},
		{"computer_shell", `{}`, "interrupted", EffectUnknown},
		{"computer_transfer", `{}`, "cancelled", EffectUnknown},
	} {
		if got := remoteEffect(toolCall{name: c.name, args: json.RawMessage(c.args)}, c.status); got != c.want {
			t.Errorf("%s %s %s = %s, want %s", c.name, c.args, c.status, got, c.want)
		}
	}
}

func TestCancelledComputerCallIsSentOnce(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", callBlock("c", "computer_shell", `{"computer":"cmp_a","workspace":"docs","command":"make"}`))))
	ctx, cancel := deadlineCtx(t, 10*time.Second)
	remote := &remoteFixture{fn: func(ctx context.Context, c RemoteCall) RemoteResult {
		cancel()
		<-ctx.Done()
		return remoteReport(c, "interrupted", "")
	}}
	var rec recorder
	res, err := RunEphemeral(ctx, f.config(), "go", rec.observe, Tools{Call: (&handler{}).call, Remote: remote})
	if err != nil || res.Outcome != OutcomeCancelled {
		t.Fatalf("result %+v, %v", res, err)
	}
	if n := len(remote.seen()); n != 1 {
		t.Errorf("the call was sent %d times", n)
	}
	for _, e := range rec.all() {
		if e.Kind == EventTool && e.Tool.Phase == ToolFinished && e.Tool.Outcome != ToolCancelled {
			t.Errorf("operation = %+v", e.Tool)
		}
	}
}

func TestDesktopActivityNamesTheActionButNotTypedText(t *testing.T) {
	remote := &remoteFixture{fn: func(_ context.Context, c RemoteCall) RemoteResult { return remoteReport(c, "ok", `{}`) }}
	f := newFixture(t, scripted(
		toolReply("", callBlock("c", "computer_desktop", `{"computer":"cmp_a","action":"type","window":7,"text":"typed-private"}`)),
		reply("done", soma.StopEnd, nil)))
	cfg := f.config()
	cfg.Activity = true
	var rec recorder
	ctx, _ := deadlineCtx(t, 10*time.Second)
	if _, err := RunEphemeral(ctx, cfg, "type it", rec.observe, Tools{Call: (&handler{}).call, Remote: remote}); err != nil {
		t.Fatal(err)
	}
	named := false
	for _, e := range rec.all() {
		if e.Kind == EventActivity && e.Activity.Operation != nil {
			named = true
			if op := e.Activity.Operation; op.Name != "computer_desktop" || op.Action != "type" {
				t.Errorf("activity names %s %q", op.Name, op.Action)
			}
			if strings.Contains(fmt.Sprintf("%+v", *e.Activity.Operation), "typed-private") {
				t.Error("typed text appears in activity")
			}
		}
	}
	if !named {
		t.Error("no activity was reported")
	}
}
