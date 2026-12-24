package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// keyring stands in for the Keychain, which asks the user.
type keyring struct {
	entries *sync.Map
}

func (k keyring) Get(address string) ([]byte, error) {
	data, ok := k.entries.Load(address)
	if secret, isBytes := data.([]byte); ok && isBytes {
		return secret, nil
	}
	return nil, errors.New("access was denied")
}

func (k keyring) Set(address string, secret []byte) error {
	k.entries.Store(address, secret)
	return nil
}

func (k keyring) Delete(address string) error {
	k.entries.Delete(address)
	return nil
}

// box is another computer: a host with its own history, reached over TLS.
type box struct {
	back  *backend
	local *client.Client
	addr  string
	id    string
	stop  func()
}

func (f *fixture) box(name string) *box {
	f.t.Helper()
	data, err := os.MkdirTemp("/tmp", "cbox-") //nolint:usetesting // t.TempDir paths on macOS exceed the socket path limit.
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = os.RemoveAll(data) })
	home, err := filepath.EvalSymlinks(f.t.TempDir())
	if err != nil {
		f.t.Fatal(err)
	}
	b := &box{back: &backend{dataDir: data, home: home, environment: f.back.environment}}
	a, err := b.back.runtime(home).CreateAssistant(f.t.Context(), name)
	if err != nil {
		f.t.Fatal(err)
	}
	b.id = a.ID
	path, err := client.SocketPath(data, home)
	if err != nil {
		f.t.Fatal(err)
	}
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: b.back.runtime(home), DataDir: data, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	if err != nil {
		f.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	b.addr, b.local = h.RemoteAddr(), client.New(path)
	b.stop = sync.OnceFunc(func() {
		b.local.CloseIdleConnections()
		cancel()
		if serveErr := <-done; serveErr != nil {
			f.t.Errorf("box: %v", serveErr)
		}
	})
	f.t.Cleanup(b.stop)
	return b
}

func (b *box) invite(t *testing.T) string {
	t.Helper()
	invited, err := b.local.InviteClient(t.Context(), "mac")
	if err != nil {
		t.Fatal(err)
	}
	return invited.Invitation
}

// paired opens an app and pairs it with b.
func (f *fixture) paired(b *box) *window {
	f.t.Helper()
	w := f.open()
	var result error
	finished := false
	w.app.pair(b.invite(f.t), "MiniPC", func(err error) { result, finished = err, true })
	w.until("the pairing", func() bool { return finished })
	if result != nil {
		f.t.Fatal(result)
	}
	w.shows("mini on MiniPC")
	return w
}

func TestHostedAssistantAnswersOnItsHostAndSurvivesARelaunch(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box("mini")
	w := f.paired(b)
	w.shows("callo")
	w.click("mini on MiniPC")
	w.shows("Message mini")
	w.send("Good morning")
	w.shows("Hello ada.")
	w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
	view, err := b.back.runtime(b.back.home).ReadAssistantChat(t.Context(), b.id)
	if err != nil || len(view.Turns) != 1 || view.Turns[0].Prompt != "Good morning" {
		t.Fatalf("the host has %+v, %v", view.Turns, err)
	}

	again := f.open()
	again.shows("mini on MiniPC")
	again.click("mini on MiniPC")
	again.shows("Good morning")
	again.shows("Hello ada.")
}

func TestHostedReplyIsFollowedAfterARelaunchAndCanBeStopped(t *testing.T) {
	f := newFixture(t)
	f.hold()
	b := f.box("mini")
	w := f.paired(b)
	w.click("mini on MiniPC")
	w.send("Take your time")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})

	again := f.open()
	again.shows("mini on MiniPC")
	again.click("mini on MiniPC")
	again.shows("Thinking")
	again.until("the live run", func() bool { return again.app.current.Peek().live.Peek() != nil })
	again.click("Stop")
	again.shows("Stopped after")
}

func TestHostedAssistantTakesSteeringAndFiles(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	b := f.box("mini")
	w := f.paired(b)
	w.click("mini on MiniPC")
	f.write("notes.txt", "from this Mac\n")
	w.app.current.Peek().files.Set([]string{filepath.Join(f.project, "notes.txt")})
	w.send("Read this")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})
	w.send("And be brief")
	w.until("confirmed steering", func() bool {
		turns := w.app.current.Peek().turns.Peek()
		return len(turns) == 1 && len(turns[0].steering.Peek()) == 1
	})
	release()
	w.until("the end of the run", func() bool { return w.app.current.Peek().live.Peek() == nil })
	data, err := b.back.runtime(b.back.home).ReadAssistantChatAttachment(t.Context(), b.id, w.app.current.Peek().turns.Peek()[0].runID, 0)
	if err != nil || string(data) != "from this Mac\n" {
		t.Errorf("the host kept %q, %v", data, err)
	}
}

func TestModelOfAHostedAssistantComesFromItsHost(t *testing.T) {
	f := newFixture(t)
	b := f.box("mini")
	w := f.paired(b)
	w.click("mini on MiniPC")
	w.click("Settings of mini")
	w.shows("ada-other")
	w.click("ada-other")
	w.Key(0, ui.KeyEscape)
	w.Advance(assistantPoll)
	w.send("Which model?")
	w.shows("Hello ada.")
	if turns := f.soma.Turns(); len(turns) != 1 || turns[0].Model != "ada-other" {
		t.Errorf("provider saw %+v", turns)
	}
}

func TestUnreachableHostKeepsItsAssistantsAndSendsNothingElsewhere(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box("mini")
	w := f.paired(b)
	w.click("mini on MiniPC")
	b.stop()
	w.send("Anyone there?")
	w.until("the message back in the field", func() bool { return w.app.current.Peek().draft.Peek() == "Anyone there?" })
	w.until("the host marked offline", func() bool {
		w.Advance(hostPoll)
		return w.HasText("Offline")
	})
	if n := len(f.soma.Turns()); n != 0 {
		t.Errorf("%d requests reached a model", n)
	}
	if !w.HasText("mini") {
		t.Error("the assistant of the unreachable host is gone")
	}
}

func TestDeniedCredentialCanBeAllowedLater(t *testing.T) {
	f := newFixture(t)
	b := f.box("mini")
	f.paired(b)
	secret, err := f.keys.Get(b.addr)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.keys.Delete(b.addr); err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.shows("Allow access")
	if err = f.keys.Set(b.addr, secret); err != nil {
		t.Fatal(err)
	}
	w.click("Connect to MiniPC")
	w.shows("mini on MiniPC")
}

func TestSameAssistantIDOnTwoHostsKeepsTwoChats(t *testing.T) {
	here := assistant{AssistantItem: runtime.AssistantItem{ID: "same"}}
	there := assistant{AssistantItem: runtime.AssistantItem{ID: "same"}, Host: "box:1"}
	if here.key() == there.key() || !strings.Contains(there.key(), "box:1") {
		t.Errorf("keys %q and %q", here.key(), there.key())
	}
}
