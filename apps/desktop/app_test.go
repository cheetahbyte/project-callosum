package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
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
	keys    keyring

	discoveries atomic.Int32
	titleModel  atomic.Bool
	mu          sync.Mutex
	held        chan struct{}
	// script replies to model requests in place of the provider.
	script func(request wire.StreamRequest) (reply string)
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
	f := &fixture{t: t, project: project, home: home, soma: somatest.New(t), config: filepath.Join(t.TempDir(), "desktop.json"), keys: keyring{entries: &sync.Map{}}}
	f.git("init", "-q", "-b", "main")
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
		if r.URL.Path == "/v1/upstreams" {
			f.discoveries.Add(1)
		}
		if r.URL.Path == "/v1/info" && f.titleModel.Load() {
			w.Header().Set("Soma-Protocol", "2")
			_, _ = fmt.Fprint(w, `{"models":[{"id":"ada-model"},{"id":"deepseek-v4.1-flash","thinking":["off"]}]}`)
			return
		}
		if r.URL.Path == "/v1/stream" {
			f.mu.Lock()
			held, script := f.held, f.script
			f.mu.Unlock()
			if held != nil {
				select {
				case <-held:
				case <-r.Context().Done():
					return
				}
			}
			if script != nil {
				var body wire.StreamRequest
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Soma-Protocol", "2")
				w.Header().Set("Content-Type", "application/x-ndjson")
				_, _ = fmt.Fprintf(w, "{\"stream\":\"s\"}\n{\"done\":true,\"message\":%s}\n", script(body))
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(gate.Close)
	userHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"SOMA_URL": gate.URL, "SOMA_TOKEN": f.soma.Grant("ada"), "SOMA_UPSTREAM": "ada-upstream", "SOMA_MODEL": "ada-model"}
	f.back = &backend{dataDir: home, home: userHome, environment: func(key string) string { return env[key] }}
	f.serve(project)
	return f
}

func (f *fixture) serve(workspace string) {
	f.t.Helper()
	path, err := client.SocketPath(f.home, workspace)
	if err != nil {
		f.t.Fatal(err)
	}
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: f.back.runtime(workspace), DataDir: f.home})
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

// open starts an app of its own on the saved settings, as a launch does. before
// runs ahead of the first view.
func (f *fixture) open(before ...func(*app)) *window {
	f.t.Helper()
	cfg := &config{path: f.config, Projects: []string{f.project}, Project: f.project, Hosts: []hostConfig{}, AssistantModels: map[string]modelChoice{}, Seen: map[string]string{}, MenuBar: &menuBarConfig{}}
	if _, err := os.Stat(f.config); err == nil {
		if cfg, err = loadConfig(f.config); err != nil {
			f.t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	a := newApp(ctx, f.back, cfg)
	a.credentials = f.keys
	for _, prepare := range before {
		prepare(a)
	}
	tt := ui.NewTester(a.view, 1320, 860)
	tt.SetTitleBar(ui.TitleBar{Height: topBarHeight, Left: 70})
	f.t.Cleanup(func() {
		if at := tt.OwnedWrites(); len(at) > 0 {
			f.t.Errorf("signals written while drawing: %v", at)
		}
		if at := tt.Untracked(); len(at) > 0 {
			f.t.Errorf("signals read once and never followed: %v", at)
		}
	})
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
	w.shows("What should we build")
	w.snapshot("new-chat")
	w.send("Greet me")
	w.shows("Hello ada.")
	w.shows("Worked for")
	w.until("chat in the sidebar", func() bool { return len(w.app.threads.Peek()) == 1 })
	w.snapshot("first-reply")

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
	if !w.HasText("What should we build") {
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
	w.Advance(time.Second)
	w.snapshot("review")
	if shown := fmt.Sprintf("%+v", w.AccessAll()); !strings.Contains(shown, "goodbye") {
		t.Errorf("the diff is not shown: %s", shown)
	}
}

// assistant creates the assistant callo and serves the home directory, whose host
// runs assistants' main chats.
func (f *fixture) assistant() string {
	f.t.Helper()
	a, err := f.back.runtime(f.back.home).CreateAssistant(f.t.Context(), "callo")
	if err != nil {
		f.t.Fatal(err)
	}
	f.serve(f.back.home)
	return a.ID
}

func TestAssistantChatAnswersAndSurvivesARelaunch(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.shows("Message callo")
	w.send("Good morning")
	w.shows("Hello ada.")
	w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
	w.snapshot("assistant")
	if n := len(w.app.threads.Peek()); n != 0 {
		t.Errorf("the assistant's chat is among %d project chats", n)
	}
	again := f.open()
	again.shows("callo")
	again.click("callo")
	again.shows("Good morning")
	again.shows("Hello ada.")
}

func TestAssistantReplyIsUnreadUntilOpened(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Take a while")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})
	w.click("New chat")
	release()
	w.shows("1 unread")
	w.click("callo")
	w.shows("New messages")
	w.shows("Today ")
	w.snapshot("unread")
	w.until("no unread replies", func() bool { return !w.HasText("1 unread") })
	again := f.open()
	again.until("the chat", func() bool {
		items := again.app.assistants.Peek()
		return len(items) == 1 && len(again.app.assistantChat(items[0]).turns.Peek()) == 1
	})
	again.click("callo")
	if again.HasText("New messages") {
		t.Error("a reply that was read is marked as new")
	}
	if again.HasText("unread") {
		t.Error("a reply that was read is unread after a relaunch")
	}
}

func TestAssistantReplyFromAnotherClientAppearsAsUnread(t *testing.T) {
	f := newFixture(t)
	id := f.assistant()
	w := f.open()
	w.until("the known chat", func() bool { _, known := w.app.cfg.Seen[id]; return known })
	other := f.open()
	other.shows("callo")
	other.click("callo")
	other.send("From elsewhere")
	other.shows("Hello ada.")
	other.until("the end of the run", func() bool { return other.app.current.Peek().live.Peek() == nil })
	w.Advance(assistantPoll)
	w.shows("1 unread")
}

func TestAssistantKeepsAModelOfItsOwn(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.click("Settings of callo")
	w.shows("ada-other")
	w.click("ada-other")
	w.Key(0, ui.KeyEscape)
	w.Advance(time.Second)
	w.send("Which model?")
	w.shows("Hello ada.")
	if turns := f.soma.Turns(); len(turns) != 1 || turns[0].Model != "ada-other" {
		t.Errorf("provider saw %+v", turns)
	}
	if got := w.app.choice.Peek(); got != (modelChoice{}) {
		t.Errorf("project chats now use %+v", got)
	}
}

const questionReply = `{"role":"assistant","blocks":[{"type":"text","text":"One moment."},{"type":"tool_call","callId":"q1","name":"ask_user","args":{"question":"Which release window?","options":[{"id":"mon","label":"Monday","preview":"Early access"},{"id":"fri","label":"Friday","preview":"More testing"}],"recommended":"fri","reason":"More time for testing"}}],"stopReason":"tool_calls"}`

// asking makes the assistant ask one question, and repeat the answer it got.
func (f *fixture) asking() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = func(request wire.StreamRequest) string {
		messages := request.Request.Messages
		var got string
		for _, block := range messages[len(messages)-1].Blocks {
			got += block.Text
		}
		if !strings.Contains(got, "option_id") && !strings.Contains(got, "custom") {
			return questionReply
		}
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}`, "Got "+got)
	}
}

func TestQuestionIsAnsweredWithAnOption(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Plan the release")
	w.Advance(questionPollBusy)
	w.until("the question", func() bool {
		w.Advance(questionPollBusy)
		return w.HasText("Which release window?")
	})
	w.shows("Recommended: More time for testing")
	w.shows("Early access")
	if got := w.app.questions.Peek()[0].option.Peek(); got != "" {
		t.Errorf("%q is chosen before the user chose", got)
	}
	w.click("Send answer")
	w.Frame()
	if len(w.app.questions.Peek()) != 1 {
		t.Fatal("answered without a choice")
	}
	w.click("Option Monday")
	w.snapshot("question")
	w.click("Send answer")
	w.shows(`"option_id":"mon"`)
	if w.HasText("Which release window?") {
		t.Error("the answered question still shows")
	}
}

func TestQuestionWaitsAcrossARelaunchForAnAnswerInOwnWords(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Plan the release")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})

	again := f.open()
	again.until("the mark in the sidebar", func() bool {
		again.Advance(questionPollBusy)
		return again.HasText("Waiting for your answer")
	})
	again.click("callo")
	again.shows("Which release window?")
	again.click("Your own response")
	again.Type("ship on Tuesday")
	again.Key(0, ui.KeyEnter)
	again.shows(`"custom":"ship on Tuesday"`)
}

func TestLateAnswerSaysItWasNotUsed(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Plan the release")
	w.until("the question", func() bool {
		w.Advance(questionPollBusy)
		return w.HasText("Which release window?")
	})
	w.click("Option Friday")
	if err := f.back.answer(t.Context(), w.app.questions.Peek()[0].ID, runtime.UserAnswer{OptionID: "mon"}); err != nil {
		t.Fatal(err)
	}
	w.click("Send answer")
	w.shows("Your answer was not used")
	w.shows(`"option_id":"mon"`)
}

func TestQuestionIsAnsweredFromTheKeyboard(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.askedInCallo()
	w.click("Which release window?")
	w.Key(0, ui.Key2)
	w.Key(0, ui.KeyEnter)
	w.shows(`"option_id":"fri"`)
}

func TestNumbersTypedInAMessageChooseNothing(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.askedInCallo()
	w.click("Message")
	w.Key(0, ui.Key2)
	w.Type("2")
	if got := w.app.questions.Peek()[0].option.Peek(); got != "" {
		t.Errorf("typing chose %q", got)
	}
}

func TestSkippedQuestionLetsTheAssistantGoOn(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.askedInCallo()
	w.click("Skip question")
	w.shows("The user skipped this question")
	w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
}

func TestClosedQuestionKeepsWaitingAndOpensAgain(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	w := f.askedInCallo()
	w.click("Close question")
	w.until("the card to close", func() bool { return !w.HasText("Which release window?") })
	if !w.HasText("Waiting for your answer") {
		t.Error("nothing says that the question still waits")
	}
	w.click("callo")
	w.shows("Which release window?")
}

// askedInCallo opens callo's chat and waits for its question.
func (f *fixture) askedInCallo() *window {
	f.t.Helper()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Plan the release")
	w.until("the question", func() bool {
		w.Advance(questionPollBusy)
		return w.HasText("Which release window?")
	})
	return w
}

func TestEachUpdateAndTheAnswerAreMessagesOfTheirOwn(t *testing.T) {
	text := "On it.\n\nFound über.Done."
	ends := []int{len("On it.\n\n"), len("On it.\n\nFound über.")}
	var got []string
	for _, start := range messages(text, ends) {
		part, _ := message(text, ends, start)
		got = append(got, part)
	}
	if want := []string{"On it.", "Found über.", "Done."}; !slices.Equal(got, want) {
		t.Errorf("messages %q, want %q", got, want)
	}
	if got := messages("", []int{0}); len(got) != 0 {
		t.Errorf("an empty reply has messages at %v", got)
	}
}

func TestTurnsAreDatedAtTheStartAndAfterAPause(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 30, 0, 0, time.Local)
	var turns []*turn
	for i, sent := range []time.Time{now.Add(-24 * time.Hour), now.Add(-24*time.Hour + time.Minute), {}, now.Add(-time.Hour), now} {
		one := newTurn(i, "")
		one.sent = sent
		turns = append(turns, one)
	}
	dateTurns(turns, now)
	var got []string
	for _, one := range turns {
		got = append(got, one.dated.Peek())
	}
	if want := []string{"Yesterday 09:30", "", "", "Today 08:30", "Today 09:30"}; !slices.Equal(got, want) {
		t.Errorf("dates %q, want %q", got, want)
	}
}

func TestProjectExpandsToItsChats(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	for i := range projectChats + 1 {
		w.click("New chat")
		w.send(fmt.Sprintf("Chat number %d", i))
		w.until("the chat", func() bool { return len(w.app.threads.Peek()) == i+1 })
		w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
	}
	count := func(title string) int {
		n := 0
		for _, text := range w.Texts() {
			if text == title {
				n++
			}
		}
		return n
	}
	recent := count("Chat number 0")
	w.click("Chats of " + filepath.Base(f.project))
	w.shows("Show more")
	if n := count("Chat number 0"); n != recent {
		t.Errorf("the oldest chat shows before Show more: %d, was %d", n, recent)
	}
	w.snapshot("expanded")
	w.click("Show more")
	w.shows("Show less")
	if n := count("Chat number 0"); n != recent+1 {
		t.Errorf("Show more did not reveal the oldest chat: %d, was %d", n, recent)
	}
	f.open().shows("Show more")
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
	if err := w.Focus("Reasoning effort"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyRight)
	w.Key(0, ui.KeyRight)
	w.Key(0, ui.KeyRight)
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

func TestModelPickerResetsEffortWithoutChangingModel(t *testing.T) {
	w := newFixture(t).open()
	w.click("Model")
	w.shows("ada-other")
	w.click("ada-other")
	w.click("Lowest supported effort")
	w.shows("Off")
	w.click("Select model")
	w.click("ada-other")
	if err := w.Focus("Reasoning effort"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyHome)
	w.shows("Default")
	w.Key(0, ui.KeyEscape)
	w.Advance(time.Second)
	w.shows("ada-other")
}

func TestModelPickerCachesUntilReload(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.click("Model")
	w.shows("ada-other")
	n := f.discoveries.Load()
	w.Key(0, ui.KeyEscape)
	w.Advance(time.Second)
	w.click("Model")
	w.shows("ada-other")
	if got := f.discoveries.Load(); got != n {
		t.Fatalf("reopen made %d extra requests", got-n)
	}
	w.click("ada-other")
	w.click("Lowest supported effort")
	w.click("Reload models")
	w.shows("Reload models")
	w.shows("Off")
	if got := f.discoveries.Load(); got != n+1 {
		t.Fatalf("reload made %d requests", got-n)
	}
}

func TestModelPickerThumbMovesBetweenEffortStops(t *testing.T) {
	w := newFixture(t).open()
	w.click("Model")
	w.shows("ada-other")
	w.click("ada-other")
	w.Advance(time.Second)
	r, ok := w.Find("Reasoning effort")
	if !ok {
		t.Fatal("missing slider")
	}
	point := func(f float32) ui.Point { return ui.Point{X: r.X + r.W*f, Y: r.Y + r.H/2} }
	w.Press(point(.5), 0)
	defer w.Release(point(.66))
	for _, f := range []float32{.6, .66} {
		at := point(f)
		w.MoveTo(at)
		w.Frame()
		pixel := w.Image().RGBAAt(int(at.X), int(at.Y))
		if pixel.R < 230 || pixel.G < 230 || pixel.B < 230 {
			t.Fatalf("thumb not under pointer at %v: %v", f, pixel)
		}
	}
}

// writing has the model write one file a turn with its tool, then answer.
func (f *fixture) writing(paths ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := 0
	f.script = func(wire.StreamRequest) string {
		if next == len(paths) {
			return `{"role":"assistant","blocks":[{"type":"text","text":"Both are written."}],"stopReason":"stop"}`
		}
		path := paths[next]
		next++
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"tool_call","callId":"write-%d","name":"write","args":{"path":%q,"content":"text\n"}}],"stopReason":"tool_calls"}`, next, path)
	}
}
