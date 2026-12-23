package main

import (
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
)

// fixture is a real host of a temporary checkout, with a loopback model
// provider whose replies can be held back.
type fixture struct {
	t       *testing.T
	project string
	home    string
	back    *backend
	soma    *somatest.Server
	config  string

	mu   sync.Mutex
	held chan struct{}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "cdesk-") //nolint:usetesting // t.TempDir paths on macOS exceed the socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, project: project, home: home, soma: somatest.New(t), config: filepath.Join(t.TempDir(), "desktop.json")}
	f.git("init", "-q")
	f.write("greeting.txt", "hello\n")
	f.git("add", ".")
	f.git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "start")

	target, err := url.Parse(f.soma.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/stream" {
			f.mu.Lock()
			held := f.held
			f.mu.Unlock()
			if held != nil {
				select {
				case <-held:
				case <-r.Context().Done():
					return
				}
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(gate.Close)
	env := map[string]string{"SOMA_URL": gate.URL, "SOMA_TOKEN": f.soma.Grant("ada"), "SOMA_UPSTREAM": "ada-upstream", "SOMA_MODEL": "ada-model"}
	f.back = &backend{dataDir: home, home: t.TempDir(), environment: func(key string) string { return env[key] }}
	f.serve()
	return f
}

func (f *fixture) serve() {
	f.t.Helper()
	path, err := client.SocketPath(f.home, f.project)
	if err != nil {
		f.t.Fatal(err)
	}
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: f.back.runtime(f.project), DataDir: f.home})
	if err != nil {
		f.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	f.t.Cleanup(func() {
		cancel()
		if serveErr := <-done; serveErr != nil {
			f.t.Errorf("host: %v", serveErr)
		}
	})
}

func (f *fixture) hold() (release func()) {
	held := make(chan struct{})
	f.mu.Lock()
	f.held = held
	f.mu.Unlock()
	release = sync.OnceFunc(func() {
		f.mu.Lock()
		f.held = nil
		f.mu.Unlock()
		close(held)
	})
	f.t.Cleanup(release)
	return release
}

func (f *fixture) git(args ...string) {
	f.t.Helper()
	cmd := exec.CommandContext(f.t.Context(), "git", args...) //nolint:gosec // Fixed Git commands of these tests.
	cmd.Dir = f.project
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func (f *fixture) write(name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.project, name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

type window struct {
	*ui.Tester
	t   *testing.T
	app *app
}

// open starts an app of its own on the saved settings, as a launch does.
func (f *fixture) open() *window {
	f.t.Helper()
	cfg := &config{path: f.config, Projects: []string{f.project}, Project: f.project}
	if _, err := os.Stat(f.config); err == nil {
		if cfg, err = loadConfig(f.config); err != nil {
			f.t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	a := newApp(ctx, f.back, cfg)
	tt := ui.NewTester(a.view, 1320, 860)
	tt.SetTitleBar(ui.TitleBar{Height: topBarHeight, Left: 70})
	return &window{Tester: tt, t: f.t, app: a}
}

func (w *window) until(what string, ok func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		w.Frame()
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no %s; shown: %q", what, w.Texts())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *window) shows(text string) {
	w.t.Helper()
	w.until(text, func() bool { return w.HasText(text) })
}

func (w *window) click(label string) {
	w.t.Helper()
	if err := w.Click(label); err != nil {
		w.t.Fatal(err)
	}
}

func (w *window) send(text string) {
	w.t.Helper()
	w.click("Message")
	w.Type(text)
	w.Key(0, ui.KeyEnter)
}

func (w *window) snapshot(name string) {
	w.t.Helper()
	dir := os.Getenv("CALLOSUM_DESKTOP_SNAPSHOTS")
	if dir == "" {
		return
	}
	w.Advance(time.Second)
	w.SetScale(2)
	w.Frame()
	file, err := os.Create(filepath.Join(dir, name+".png")) //nolint:gosec // The developer names the directory.
	if err != nil {
		w.t.Fatal(err)
	}
	if err = png.Encode(file, w.Image()); err != nil {
		w.t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		w.t.Fatal(err)
	}
	w.SetScale(1)
}

func TestNewChatShowsItsReplyAndSurvivesARelaunch(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.shows("What should we build?")
	w.snapshot("new-chat")
	w.send("Greet me")
	w.shows("Hello ada.")
	w.shows("Worked for")
	w.until("chat in the sidebar", func() bool { return len(w.app.threads.Peek()) == 1 })
	w.snapshot("first-reply")
	if u := w.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}

	again := f.open()
	again.shows("Greet me")
	again.click("Greet me")
	again.shows("Hello ada.")
	again.snapshot("chat")
}

func TestFollowUpContinuesTheSameChat(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("First")
	w.shows("Worked for")
	w.send("Second")
	w.until("second reply", func() bool {
		turns := w.app.current.Peek().turns.Peek()
		return len(turns) == 2 && turns[1].outcome.Peek() == outcomeCompleted
	})
	view, err := f.back.conversation(t.Context(), f.project, w.app.current.Peek().id.Peek())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Turns) != 2 || view.Turns[1].Prompt != "Second" {
		t.Fatalf("saved turns: %+v", view.Turns)
	}
}

func TestStopEndsTheRunAndKeepsTheChat(t *testing.T) {
	f := newFixture(t)
	f.hold()
	w := f.open()
	w.send("Take your time")
	w.shows("Working for")
	w.until("accepted run", func() bool { return w.app.current.Peek().live.Peek().runID != "" })
	w.snapshot("working")
	w.click("Stop")
	w.shows("Stopped after")
	if len(f.soma.Turns()) != 0 {
		t.Errorf("the held request reached the provider: %v", f.soma.Turns())
	}
}

func TestClosingTheWindowLeavesTheRunGoing(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("Keep going")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})

	again := f.open()
	again.shows("Keep going")
	again.click("Keep going")
	again.shows("Working for")
	release()
	again.shows("Hello ada.")
	if n := len(f.soma.Turns()); n != 1 {
		t.Errorf("the provider saw %d requests, want 1", n)
	}
}

func TestSteeringReachesTheLiveRun(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("Start here")
	w.until("accepted run", func() bool { return w.app.current.Peek().live.Peek().runID != "" })
	w.send("Also do this")
	w.shows("Also do this")
	w.until("confirmed steering", func() bool {
		turns := w.app.current.Peek().turns.Peek()
		return len(turns) == 1 && len(turns[0].steering.Peek()) == 1
	})
	release()
	w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
	view, err := f.back.conversation(t.Context(), f.project, w.app.current.Peek().id.Peek())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Turns) != 1 || len(view.Turns[0].Steering) != 1 || view.Turns[0].Steering[0].Content != "Also do this" {
		t.Fatalf("saved steering: %+v", view.Turns)
	}
}

func TestRefusedMessageReturnsToTheComposer(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.app.choice.Set(modelChoice{Upstream: "nowhere", Model: "nothing", Effort: "sideways"})
	w.send("Do not lose me")
	w.until("a problem", func() bool { return w.app.blank.problem.Peek() != "" })
	if got := w.app.blank.draft.Peek(); got != "Do not lose me" {
		t.Errorf("draft %q", got)
	}
	if !w.HasText("What should we build?") {
		t.Error("the refused message still shows as sent")
	}
}

func TestPinnedChatStaysPinnedAfterARelaunch(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Remember this")
	w.shows("Worked for")
	w.until("chat in the sidebar", func() bool { return len(w.app.threads.Peek()) == 1 })
	w.app.togglePin(w.app.threads.Peek()[0].ID)
	w.shows("Pinned")
	again := f.open()
	again.shows("Pinned")
	again.shows("Remember this")
}

func TestReviewShowsUncommittedChanges(t *testing.T) {
	f := newFixture(t)
	f.write("greeting.txt", "goodbye\n")
	w := f.open()
	w.click("Code Review")
	w.shows("greeting.txt")
	w.shows("+1")
	w.click("greeting.txt")
	w.Advance(time.Second)
	w.snapshot("review")
	if shown := fmt.Sprintf("%+v", w.AccessAll()); !strings.Contains(shown, "goodbye") {
		t.Errorf("the diff is not shown: %s", shown)
	}
}

func TestSearchFindsChatsByTitle(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Paint the shed")
	w.shows("Worked for")
	w.click("New chat")
	w.send("Water the garden")
	w.until("both chats", func() bool { return len(w.app.threads.Peek()) == 2 })
	w.click("Search chats")
	w.Type("shed")
	w.Frame()
	if got := w.app.matching(); len(got) != 1 || got[0].Title != "Paint the shed" {
		t.Errorf("found %+v", got)
	}
}

func TestModelPickerSelectsAModelForTheNextMessage(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.click("Model")
	w.shows("ada-other")
	w.click("ada-other")
	w.click("low")
	w.Key(0, ui.KeyEscape)
	w.Advance(time.Second)
	w.send("Use the other one")
	w.shows("Worked for")
	turns := f.soma.Turns()
	if len(turns) != 1 || turns[0].Model != "ada-other" || turns[0].Effort != "low" {
		t.Errorf("provider saw %+v", turns)
	}
}

func TestWorkingUpdatesAreSeparateFromTheAnswer(t *testing.T) {
	updates, answer := split("Looking around.Done: über.", []int{len("Looking around.")})
	if updates != "Looking around." || answer != "Done: über." {
		t.Errorf("updates %q, answer %q", updates, answer)
	}
	if updates, answer = split("über", []int{1}); updates != "" || answer != "über" {
		t.Errorf("a boundary inside a character split %q from %q", updates, answer)
	}
}
