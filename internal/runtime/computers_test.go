package runtime_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// fakeDriver is a desktop without a screen.
type fakeDriver struct {
	png     []byte
	clicked chan struct{} // when set, click reports here and blocks until cancelled

	mu       sync.Mutex
	acts     []desktop.Request
	released int
}

func (d *fakeDriver) Act(ctx context.Context, r desktop.Request) (desktop.Response, error) {
	d.mu.Lock()
	d.acts = append(d.acts, r)
	d.mu.Unlock()
	switch {
	case r.Action == "screenshot":
		return desktop.Response{Text: "window 7", PNG: d.png}, nil
	case r.Action == "click" && d.clicked != nil:
		close(d.clicked)
		<-ctx.Done()
		time.Sleep(300 * time.Millisecond) // a real driver takes a moment to stop
		return desktop.Response{}, ctx.Err()
	}
	return desktop.Response{Text: "did " + r.Action}, nil
}

func (d *fakeDriver) Release(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.released++
	return nil
}

func (d *fakeDriver) state() (acts []desktop.Request, released int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.acts), d.released
}

func fixturePNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// newPairedHost is a runtime that is given no hub: it finds the control
// socket in its data directory, as a local or hosted runtime does.
func newPairedHost(t *testing.T) (h *computerHost, dataDir string) {
	t.Helper()
	dataDir, err := os.MkdirTemp("/tmp", "callosum-") //nolint:usetesting // macOS Unix socket paths are limited to 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
	h = newComputerHost(t)
	state := filepath.Join(dataDir, "computers")
	if err = os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = control.Serve(ctx, ln, h.hub, h.addr) }()
	t.Cleanup(func() { cancel(); <-done })
	h.rt = runtime.New(runtime.Options{DataDir: dataDir, Workspace: h.workspace})
	return h, dataDir
}

// connectNative pairs a computer that serves dir and driver natively.
func (h *computerHost) connectNative(t *testing.T, name, dir string, driver desktop.Driver) string {
	t.Helper()
	id, state := h.pair(t, name)
	cfg := computer.AgentConfig{StateDir: state, MinBackoff: 10 * time.Millisecond, Native: true, Workspaces: map[string]string{remoteWorkspace: dir}}
	if driver != nil {
		cfg.Desktop = desktop.NewController(driver)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = computer.RunAgent(ctx, cfg) }()
	t.Cleanup(func() { cancel(); <-done })
	h.awaitConnected(t, id, true)
	return id
}

// oneCall is a gateway whose model makes one call, then answers.
func oneCall(t *testing.T, tool, args string) *scripted {
	t.Helper()
	return newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", tool, args))
		}
		return answer("done")
	})
}

func imageBlocks(req wire.Request) int {
	n := 0
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if m.Role == "tool" && b.Type == soma.BlockImage {
				n++
			}
		}
	}
	return n
}

func TestComputersAreDiscoveredFromTheDataDirectory(t *testing.T) {
	h, _ := newPairedHost(t)
	on := h.connectNative(t, "guest", t.TempDir(), &fakeDriver{})
	off, _ := h.pair(t, "asleep")
	gateway := oneCall(t, "computer_discover", `{}`)
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "what is there", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	got := toolResults(gateway.requests()[1])
	for _, want := range []string{on, off, "guest", "asleep", "computer_shell", "computer_desktop", `"connected":false`} {
		if !strings.Contains(got, want) {
			t.Errorf("discovery does not mention %q: %s", want, got)
		}
	}
	if strings.Contains(got, "sha256:") {
		t.Errorf("discovery exposes key fingerprints: %s", got)
	}
}

func TestComputerCallReachesOnlyTheNamedComputer(t *testing.T) {
	h, _ := newPairedHost(t)
	first, second := t.TempDir(), t.TempDir()
	h.connectNative(t, "first", first, nil)
	id := h.connectNative(t, "second", second, nil)
	gateway := oneCall(t, "computer_shell", fmt.Sprintf(`{"computer":%q,"workspace":"docs","command":"echo made > made.txt; exit 3"}`, id))
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "make it", Model: gateway.model(), Retain: true}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(second, "made.txt")); err != nil {
		t.Errorf("the command did not run on the named computer: %v", err)
	}
	for _, dir := range []string{first, h.workspace} {
		if _, err := os.Stat(filepath.Join(dir, "made.txt")); err == nil {
			t.Errorf("the command also ran in %s", dir)
		}
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, `"exit_code":3`) {
		t.Errorf("tool result = %s", got)
	}
	rec, err := h.rt.RunRecord(deadline(t), seen.accepted(t).RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_shell:allowed:ok:untracked"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
}

func TestDisconnectedComputerIsNotReplacedByAnother(t *testing.T) {
	h, _ := newPairedHost(t)
	dir := t.TempDir()
	h.connectNative(t, "awake", dir, nil)
	off, _ := h.pair(t, "asleep")
	gateway := oneCall(t, "computer_shell", fmt.Sprintf(`{"computer":%q,"workspace":"docs","command":"echo x > made.txt"}`, off))
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, `"status":"disconnected"`) {
		t.Errorf("tool result = %s", got)
	}
	for _, d := range []string{dir, h.workspace} {
		if _, err := os.Stat(filepath.Join(d, "made.txt")); err == nil {
			t.Errorf("the command ran in %s instead", d)
		}
	}
}

func TestScreenshotIsShownAndKeptOnlyForSavedRuns(t *testing.T) {
	for _, ephemeral := range []bool{false, true} {
		t.Run(fmt.Sprintf("ephemeral=%v", ephemeral), func(t *testing.T) {
			h, dataDir := newPairedHost(t)
			driver := &fakeDriver{png: fixturePNG(t)}
			id := h.connectNative(t, "guest", t.TempDir(), driver)
			gateway := oneCall(t, "computer_desktop", fmt.Sprintf(`{"computer":%q,"action":"screenshot","window":7}`, id))
			res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "look", Model: gateway.model(), Ephemeral: ephemeral}, nil)
			if err != nil || res.Outcome != inference.OutcomeCompleted {
				t.Fatalf("run: %+v, %v", res, err)
			}
			if n := imageBlocks(gateway.requests()[1]); n != 1 {
				t.Errorf("the model was sent %d images", n)
			}
			if got := toolResults(gateway.requests()[1]); strings.Contains(got, "iVBOR") || !strings.Contains(got, "window 7") {
				t.Errorf("tool result = %s", got)
			}
			acts, released := driver.state()
			if len(acts) != 1 || acts[0].Run != res.RunID || acts[0].Window != 7 {
				t.Errorf("driver saw %+v", acts)
			}
			if released != 1 {
				t.Errorf("the desktop was released %d times", released)
			}
			view, err := desktop.ListEvidence(dataDir, res.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if ephemeral {
				if _, statErr := os.Stat(filepath.Join(dataDir, "screenshots")); statErr == nil {
					t.Error("an ephemeral run kept a screenshot")
				}
				return
			}
			if len(view.Screenshots) != 1 {
				t.Fatalf("saved screenshots = %+v", view)
			}
			saved, err := desktop.ReadEvidence(dataDir, res.RunID, view.Screenshots[0].OperationID)
			if err != nil || !bytes.Equal(saved, driver.png) {
				t.Errorf("saved screenshot differs: %v", err)
			}
		})
	}
}

func TestCancelledRunFreesTheComputerDesktop(t *testing.T) {
	h, _ := newPairedHost(t)
	driver := &fakeDriver{png: fixturePNG(t), clicked: make(chan struct{})}
	id := h.connectNative(t, "guest", t.TempDir(), driver)
	args := fmt.Sprintf(`{"computer":%q,"action":"click","window":7,"element":"3"}`, id)
	gateway := oneCall(t, "computer_desktop", args)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	go func() { <-driver.clicked; cancel() }()
	var seen events
	res, err := h.rt.Run(ctx, runtime.Request{Prompt: "click", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("run: %+v, %v", res, err)
	}
	acts, released := driver.state()
	if len(acts) != 1 || released != 1 {
		t.Errorf("after cancellation: %d actions, %d releases", len(acts), released)
	}
	rec, err := h.rt.RunRecord(deadline(t), seen.accepted(t).RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_desktop:allowed:cancelled:unknown"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}

	next := oneCall(t, "computer_desktop", fmt.Sprintf(`{"computer":%q,"action":"apps"}`, id))
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "again", Model: next.model()}, nil); err != nil {
		t.Fatal(err)
	}
	if got := toolResults(next.requests()[1]); !strings.Contains(got, "did apps") {
		t.Errorf("the desktop stayed busy: %s", got)
	}
}

func TestComputerTransferSendsALocalDirectory(t *testing.T) {
	h, _ := newPairedHost(t)
	dir := t.TempDir()
	id := h.connectNative(t, "guest", dir, nil)
	if err := os.MkdirAll(filepath.Join(h.workspace, "Demo.app", "Contents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.workspace, "Demo.app", "Contents", "tool"), []byte("built"), 0o700); err != nil { //nolint:gosec // G306: the executable bit is under test
		t.Fatal(err)
	}
	gateway := oneCall(t, "computer_transfer", fmt.Sprintf(`{"computer":%q,"workspace":"docs","source":"Demo.app","destination":"Copy.app"}`, id))
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "Copy.app", "Contents", "tool"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("transferred file: %v, %v; tool result: %s", info, err, toolResults(gateway.requests()[1]))
	}
}

func TestDelegatedRunCanUsePairedComputers(t *testing.T) {
	h, _ := newPairedHost(t)
	driver := &fakeDriver{}
	id := h.connectNative(t, "guest", t.TempDir(), driver)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		child := strings.Contains(req.Messages[0].Blocks[0].Text, "child-brief")
		switch {
		case child && len(req.Messages) == 1:
			return calls(callBlock("d1", "computer_desktop", fmt.Sprintf(`{"computer":%q,"action":"apps"}`, id)))
		case !child && len(req.Messages) == 1:
			return calls(callBlock("p1", "delegate", `{"brief":"child-brief"}`))
		}
		return answer("done")
	})
	res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "delegate it", Model: gateway.model()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	acts, released := driver.state()
	if len(acts) != 1 || acts[0].Run == res.RunID || released != 1 {
		t.Errorf("driver saw %+v and %d releases; root run %s", acts, released, res.RunID)
	}
}

func TestPreselectedRunKeepsOnlyItsComputer(t *testing.T) {
	h, dataDir := newPairedHost(t)
	id := h.connectNative(t, "guest", t.TempDir(), &fakeDriver{})
	rt := runtime.New(runtime.Options{DataDir: dataDir, Workspace: h.workspace, Computers: h.hub})
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if len(req.Messages) == 1 && !strings.Contains(req.Messages[0].Blocks[0].Text, "child-brief") {
			return calls(callBlock("p1", "delegate", `{"brief":"child-brief"}`))
		}
		return answer("done")
	})
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: gateway.model(), Computer: id, ComputerWorkspace: remoteWorkspace}, nil); err != nil {
		t.Fatal(err)
	}
	for _, req := range gateway.requests() {
		var got []string
		for _, name := range toolNames(req) {
			if strings.HasPrefix(name, "computer_") {
				got = append(got, name)
			}
		}
		want := []string{"computer_list", "computer_read", "computer_edit"}
		if strings.Contains(req.Messages[0].Blocks[0].Text, "child-brief") {
			want = nil
		}
		if !slices.Equal(got, want) {
			t.Errorf("offered %v, want %v", got, want)
		}
	}
}

func TestSideQuestionStaysTextOnlyWithPairedComputers(t *testing.T) {
	h, _ := newPairedHost(t)
	var seen events
	side := make(chan error, 1)
	var gateway *scripted
	gateway = newScripted(t, func(_ int, req wire.Request) string {
		if strings.Contains(lastText(req), "how is it going") {
			if n := len(req.Tools); n != 0 {
				t.Errorf("a side question is offered %d tools", n)
			}
			return answer("fine")
		}
		_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "how is it going", Model: gateway.model(), AskDuring: seen.of(runtime.EventAccepted)[0].RunID}, nil)
		side <- err
		return answer("done")
	})
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "work", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if err := <-side; err != nil {
		t.Errorf("side question: %v", err)
	}
}

func TestTransferToADisconnectedComputerSendsNothing(t *testing.T) {
	h, _ := newPairedHost(t)
	off, _ := h.pair(t, "asleep")
	if err := os.WriteFile(filepath.Join(h.workspace, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway := oneCall(t, "computer_transfer", fmt.Sprintf(`{"computer":%q,"workspace":"docs","source":"notes.txt","destination":"notes.txt"}`, off))
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, `"status":"disconnected"`) {
		t.Errorf("tool result = %s", got)
	}
	rec, err := h.rt.RunRecord(deadline(t), seen.accepted(t).RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_transfer:allowed:error:none"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
}

// A reopened conversation says what the run did on a desktop, without what
// it typed, where, or the invalid arguments of a refused call.
func TestReopenedTurnSummarizesDesktopActionsWithoutArguments(t *testing.T) {
	h, dataDir := newPairedHost(t)
	id := h.connectNative(t, "guest", t.TempDir(), &fakeDriver{png: fixturePNG(t)})
	args := []string{
		`"action":"launch","app":"private-app"`, `"action":"type","window":7,"text":"private-text"`, `"action":"screenshot","window":7`,
		`"action":"type","window":7,"text":"private-more"`, `"action":"private-action"`,
	}
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n < len(args) {
			return calls(callBlock(fmt.Sprintf("c%d", n), "computer_desktop", fmt.Sprintf(`{"computer":%q,%s}`, id, args[n])))
		}
		return answer("done")
	})
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "calculate", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	fresh := runtime.New(runtime.Options{DataDir: dataDir, Workspace: h.workspace})
	view, err := fresh.ReadConversation(deadline(t), seen.accepted(t).ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	raw := encode(t, view)
	want := `"activity":["computer_desktop"],"activity_summary":[` +
		`{"tool":"computer_desktop","action":"launch","count":1,"failed":0,"unknown":0},` +
		`{"tool":"computer_desktop","action":"type","count":2,"failed":0,"unknown":0},` +
		`{"tool":"computer_desktop","action":"screenshot","count":1,"failed":0,"unknown":0},` +
		`{"tool":"computer_desktop","count":1,"failed":1,"unknown":0}]`
	if !strings.Contains(raw, want) {
		t.Errorf("turn = %s\nwant %s", raw, want)
	}
	files, err := filepath.Glob(filepath.Join(dataDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, name := range files {
		if info, statErr := os.Stat(name); statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		data, readErr := os.ReadFile(name) //nolint:gosec // G304: a file of this test's data directory
		if readErr != nil {
			t.Fatal(readErr)
		}
		read++
		if bytes.Contains(data, []byte("private-")) {
			t.Errorf("%s holds desktop arguments", filepath.Base(name))
		}
	}
	if read == 0 {
		t.Error("no saved file was checked")
	}
}
