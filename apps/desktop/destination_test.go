package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// computers serves the paired Computers of the runtime with that data.
type computers struct {
	t    *testing.T
	hub  *computer.Hub
	addr string
}

type guest struct {
	id, dir string
	stop    func()
}

func serveComputers(t *testing.T, dataDir string) *computers {
	t.Helper()
	state := filepath.Join(dataDir, "computers")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	hub, err := computer.OpenHub(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served, controlled := make(chan struct{}), make(chan struct{})
	go func() { defer close(served); _ = hub.Serve(ctx, ln) }()
	go func() { defer close(controlled); _ = control.Serve(ctx, admin, hub, ln.Addr().String()) }()
	t.Cleanup(func() { cancel(); <-served; <-controlled })
	return &computers{t: t, hub: hub, addr: ln.Addr().String()}
}

func (c *computers) connect(name string) guest {
	c.t.Helper()
	token, err := c.hub.NewPairing(name, c.addr, time.Minute)
	if err != nil {
		c.t.Fatal(err)
	}
	g := guest{dir: c.t.TempDir()}
	state := c.t.TempDir()
	if g.id, err = computer.Pair(c.t.Context(), state, token); err != nil {
		c.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = computer.RunAgent(ctx, computer.AgentConfig{StateDir: state, MinBackoff: 10 * time.Millisecond, Native: true, Workspaces: map[string]string{"garden": g.dir}})
	}()
	g.stop = func() { cancel(); <-done; c.await(g.id, false) }
	c.t.Cleanup(func() { cancel(); <-done })
	c.await(g.id, true)
	return g
}

func (c *computers) await(id string, connected bool) {
	c.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !slices.ContainsFunc(c.hub.Computers(), func(x computer.ComputerInfo) bool { return x.ID == id && x.Connected == connected }) {
		if time.Now().After(deadline) {
			c.t.Fatalf("Computer %s connected != %t", id, connected)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const doneReply = `{"role":"assistant","blocks":[{"type":"text","text":"All done."}],"stopReason":"stop"}`

// shellOnce makes each turn run one command with a tool, then answer.
func (f *fixture) shellOnce(tool, command string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = func(request wire.StreamRequest) string {
		messages := request.Request.Messages
		if messages[len(messages)-1].Role == "tool" {
			return doneReply
		}
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"tool_call","callId":"c%d","name":%q,"args":{"command":%q}}],"stopReason":"tool_calls"}`, len(messages), tool, command)
	}
}

func content(dir, name string) string {
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // A file below a temporary directory of the test.
	if err != nil {
		return ""
	}
	return string(data)
}

func (w *window) idle(turns int) {
	w.t.Helper()
	w.until(fmt.Sprintf("%d finished turns", turns), func() bool {
		c := w.app.current.Peek()
		return c.live.Peek() == nil && len(c.turns.Peek()) == turns && c.turns.Peek()[turns-1].done.Peek()
	})
}

func (w *window) knowsComputers(host string, n int) {
	w.t.Helper()
	w.until("the paired Computers", func() bool {
		info := ui.Untrack(func() siteInfo { return w.app.siteInfo(host) })
		return info.known && len(info.machines) == n
	})
}

func (w *window) onlySavedChat() projectThread {
	w.t.Helper()
	w.until("one saved chat", func() bool { return len(w.app.threads.Peek()) == 1 })
	return w.app.threads.Peek()[0]
}

func TestChatWorksOnTheComputerChosenWithTheKeyboard(t *testing.T) {
	f := newFixture(t)
	hub := serveComputers(t, f.home)
	mini := hub.connect("Mac mini")
	f.shellOnce("computer_shell", "printf x >> made.txt")
	w := f.open()
	w.knowsComputers("", 1)

	w.click("Chat destination: This Mac")
	w.shows("Tools run on")
	if !w.Focused("This Mac") {
		t.Fatal("the open picker does not have the focus")
	}
	for range 3 {
		w.Key(0, ui.KeyDown)
	}
	if !w.Focused("Mac mini") {
		t.Fatal("the arrow keys do not reach the Computer")
	}
	w.snapshot("destination-computer")
	w.Key(0, ui.KeyEnter)
	w.until("the closed picker", func() bool { return !w.HasText("Tools run on") })
	w.shows("Mac mini · garden")

	w.send("Make a file")
	w.shows("All done.")
	w.idle(1)
	if content(mini.dir, "made.txt") != "x" || content(f.project, "made.txt") != "" {
		t.Fatalf("made on the Mac mini %q, on this Mac %q", content(mini.dir, "made.txt"), content(f.project, "made.txt"))
	}

	again := f.open()
	again.onlySavedChat()
	again.app.setDefaultDestination("", &destination{Machine: machineLocal})
	again.click("Make a file")
	again.shows("This Mac → Mac mini · garden")
	again.click("Code Review")
	again.shows("Its files are not on this Mac.")
	again.send("Once more")
	again.idle(2)
	if content(mini.dir, "made.txt") != "xx" || content(f.project, "made.txt") != "" {
		t.Fatalf("the reopened chat moved: Mac mini %q, this Mac %q", content(mini.dir, "made.txt"), content(f.project, "made.txt"))
	}
}

func TestDisconnectedComputerRefusesAndKeepsTheDraft(t *testing.T) {
	f := newFixture(t)
	hub := serveComputers(t, f.home)
	mini := hub.connect("Mac mini")
	f.shellOnce("shell", "touch fallback.txt")
	w := f.open()
	w.knowsComputers("", 1)
	w.click("Chat destination: This Mac")
	w.click("Mac mini")
	mini.stop()
	w.send("Do not move")
	w.until("a refusal", func() bool { return strings.Contains(w.app.blank.problem.Peek(), "unavailable") })
	if got := w.app.blank.draft.Peek(); got != "Do not move" {
		t.Errorf("draft %q", got)
	}
	w.app.refreshSites()
	w.shows("Mac mini · garden is not connected.")
	if content(f.project, "fallback.txt") != "" || len(w.app.threads.Peek()) != 0 {
		t.Error("the refused message started work")
	}
	w.click("Chat destination: This Mac → Mac mini · garden")
	w.shows("Unavailable")
}

func TestOrdinaryChatLivesOnAPairedRuntime(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	f.shellOnce("shell", "pwd > where.txt")
	w := f.paired(b)
	w.until("the folder of the host", func() bool { return w.app.hosts.Peek()[0].site.info.Peek().workspace != "" })
	w.click("Chat destination: This Mac")
	w.click("MiniPC")
	w.Key(0, ui.KeyEscape)
	w.shows(filepath.Base(b.back.home) + " on MiniPC")
	w.shows("What should we build on MiniPC?")
	w.send("Where are you?")
	w.shows("All done.")
	w.idle(1)
	if got := strings.TrimSpace(content(b.back.home, "where.txt")); got != b.back.home || content(f.project, "where.txt") != "" {
		t.Fatalf("worked in %q", got)
	}
	if local, err := f.back.threads(t.Context(), []string{f.project}); err != nil || len(local) != 0 {
		t.Fatalf("this Mac saved %+v, %v", local, err)
	}

	again := f.open()
	again.shows("Where are you?")
	if saved := again.onlySavedChat(); saved.Host != b.addr {
		t.Fatalf("listed %+v", saved)
	}
	again.app.setDefaultDestination("", &destination{Machine: machineLocal})
	again.click("Where are you?")
	again.shows("All done.")
	release := f.hold()
	again.send("Take your time")
	again.until("accepted run", func() bool { l := again.app.current.Peek().live.Peek(); return l != nil && l.runID != "" })
	again.send("Be brief")
	again.until("confirmed steering", func() bool {
		return len(again.app.current.Peek().turns.Peek()[1].steering.Peek()) == 1
	})

	third := f.open()
	third.shows("Where are you?")
	third.click("Where are you?")
	third.until("the live run", func() bool { return third.app.current.Peek().live.Peek() != nil })
	third.click("Stop")
	third.shows("Stopped after")
	release()
	view, err := b.back.conversation(t.Context(), b.back.home, third.app.current.Peek().id.Peek())
	if err != nil || len(view.Turns) != 2 || view.Turns[1].Outcome != "cancelled" {
		t.Fatalf("the host has %+v, %v", view.Turns, err)
	}
}

func TestPairedRuntimeOffersOnlyItsOwnComputers(t *testing.T) {
	f := newFixture(t)
	serveComputers(t, f.home).connect("Studio")
	b := f.box()
	hub := serveComputers(t, b.back.dataDir)
	mini, twin := hub.connect("Mac mini"), hub.connect("Mac mini")
	hub.connect("Asleep").stop()
	f.shellOnce("computer_shell", "touch here.txt")
	w := f.paired(b)
	w.knowsComputers("", 1)
	w.app.refreshSites()
	w.knowsComputers(b.addr, 3)
	w.click("Chat destination: This Mac")
	w.shows("Studio")
	w.click("MiniPC")
	w.shows("MiniPC only")
	w.shows("Not connected")
	if w.HasText("Studio") {
		t.Error("a Computer of this Mac is offered on the paired host")
	}
	w.snapshot("destination-runtime-and-computer")
	w.click("Mac mini (" + mini.id[len(mini.id)-6:] + ")")
	w.snapshot("destination-chosen")
	w.send("Work there")
	w.idle(1)
	for dir, want := range map[string]bool{mini.dir: true, twin.dir: false, b.back.home: false, f.project: false} {
		if _, err := os.Stat(filepath.Join(dir, "here.txt")); (err == nil) != want {
			t.Errorf("file in %s: %v, want %v", dir, err == nil, want)
		}
	}
}

func TestUnreachableRuntimeRefusesAndKeepsTheDraft(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.paired(b)
	w.until("the folder of the host", func() bool { return w.app.hosts.Peek()[0].site.info.Peek().workspace != "" })
	w.click("Chat destination: This Mac")
	w.click("MiniPC")
	w.Key(0, ui.KeyEscape)
	b.stop()
	w.send("Anyone there?")
	w.until("a refusal", func() bool { return strings.HasPrefix(w.app.blank.problem.Peek(), "Nothing was sent.") })
	if got := w.app.blank.draft.Peek(); got != "Anyone there?" {
		t.Errorf("draft %q", got)
	}
	if n := len(f.soma.Turns()); n != 0 {
		t.Errorf("%d requests reached a model", n)
	}
}

func TestAttachmentsAreRefusedWhereToolsCannotReadThem(t *testing.T) {
	f := newFixture(t)
	serveComputers(t, f.home).connect("Mac mini")
	w := f.open()
	w.knowsComputers("", 1)
	w.click("Chat destination: This Mac")
	w.click("Mac mini")
	files := []string{filepath.Join(f.project, "greeting.txt")}
	addFiles(w.app.blank, files)
	w.shows("Attachments stay on this Mac")
	w.send("Read this")
	w.Frame()
	c := w.app.blank
	if c.live.Peek() != nil || c.draft.Peek() != "Read this" || !slices.Equal(c.files.Peek(), files) {
		t.Errorf("draft %q with %q was not kept", c.draft.Peek(), c.files.Peek())
	}
}

func TestDestinationDefaultsAreSavedForThisMacAndForAProject(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.paired(b)
	w.settings("New chats")
	project := "Destination of " + filepath.Base(f.project)
	w.click("Default destination: This Mac")
	w.click("MiniPC")
	w.Key(0, ui.KeyEscape)
	w.shows("Follows the default")
	w.click(project + ": MiniPC")
	w.click("This Mac")
	w.click("This Mac only")
	w.until("the project's own default", func() bool { return !w.HasText("Follows the default") })
	w.snapshot("destination-settings")

	again := f.open()
	again.click("Chat destination: This Mac only")
	again.click("Automatic")
	again.shows("What should we build in")
	if d := again.app.destinationNow(again.app.blank); !d.same(destination{}) {
		t.Fatalf("the override is %+v", d)
	}
	if d := again.app.cfg.Destinations[f.project]; d.Machine != machineLocal {
		t.Errorf("one chat changed the default of its project to %+v", d)
	}
	again.app.newLooseChat()
	again.shows("What should we build on MiniPC?")
	again.settings("New chats")
	again.click(project + ": This Mac only")
	again.click("Use default")
	again.shows("Follows the default")

	h := again.app.hosts.Peek()[0]
	again.app.removeHost(h)
	again.shows("No longer paired")
	again.click("Back to app")
	again.shows("MiniPC is no longer paired with this Mac.")
	again.send("Stay here")
	again.Frame()
	if c := again.app.blank; c.live.Peek() != nil || c.draft.Peek() != "Stay here" {
		t.Error("the message went somewhere else")
	}
}

func TestUnconfirmedMessageKeepsItsDestination(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	c := w.app.blank
	w.app.keepDestination(c, link{machine: machineLocal})
	w.app.setDefaultDestination("", &destination{Machine: "studio/garden"})
	if d := w.app.destinationNow(c); d.Machine != machineLocal {
		t.Errorf("a changed default moves the message to %+v", d)
	}
}

func TestPlacedDraftStaysInItsCheckoutOfThisMac(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.app.setDefaultDestination("", &destination{Host: "mini:1", HostName: "MiniPC"})
	c := newChat()
	c.workspace, c.place = f.project, newPlacement(f.project, runtime.ProjectCheckout{Path: f.project})
	if d := w.app.destinationNow(c); d.Host != "" {
		t.Errorf("the draft of a checkout goes to %+v", d)
	}
}
