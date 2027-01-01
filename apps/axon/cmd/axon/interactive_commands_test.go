package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// The host runs /model refresh through Session.RefreshModels.
func TestModelRefreshPublishesOnlySuccessfulDiscovery(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	name := "old"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		switch r.URL.Path {
		case "/v1/upstreams":
			if name == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{name}})
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(wire.Info{Models: []config.ModelInfo{{ID: "m"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if err := config.SaveConnection(root, srv.URL, "token", "old/m"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings.EnabledModels = []string{"old/m"}
	log := session.Create(root, t.TempDir(), "")
	s := &app.Session{Config: cfg, Model: "old/m", Agent: agent.New(agent.Options{Log: log})}
	name = "new"
	if err := s.RefreshModels(); err != nil {
		t.Fatal(err)
	}
	if got := s.Models(); !slices.Equal(got, []string{"new/m"}) || s.Model != "old/m" || cfg.Providers["old"].Name != "old" {
		t.Fatalf("models %v, current %q, original providers %v", got, s.Model, cfg.ModelRefs())
	}
	if err := s.SetModel("old/m"); err == nil {
		t.Fatal("could still select removed model")
	}
	if err := s.SetModel("new/m"); err != nil || s.Agent.Model().ProviderName != "new" {
		t.Fatalf("select refreshed provider: %v", err)
	}
	fresh := s.ModelConfig()
	if err := config.SaveConnection(root, srv.URL, "different-token", "other/m"); err != nil {
		t.Fatal(err)
	}
	name = "other"
	if err := s.RefreshModels(); err == nil || !strings.Contains(err.Error(), "connection changed") || s.ModelConfig() != fresh {
		t.Fatal("refresh after re-login must preserve the session's connection")
	}
	// Use a permanent discovery error. Closing the listener tests the entire
	// restart retry window instead of the host's publish-on-success rule.
	name = ""
	if err := s.RefreshModels(); err == nil || !strings.Contains(err.Error(), "HTTP 401") || s.ModelConfig() != fresh || !slices.Equal(s.Models(), []string{"new/m"}) {
		t.Fatalf("unsuccessful refresh did not retain the last model list: %v", err)
	}
}

func TestRemoteCommandsAreGone(t *testing.T) {
	for _, local := range []bool{true, false} {
		a := &attachUI{localHost: local, localSettings: config.Settings{ChangeDirectory: true}}
		for _, name := range []string{"remote", "local", "remote:feat/x", "local:feat/x", "preview"} {
			if a.runCommand(name, "") {
				t.Errorf("local %v: /%s is still a command", local, name)
			}
		}
		for _, it := range a.completionItems(true) {
			if strings.HasPrefix(it.Value, "/remote") || strings.HasPrefix(it.Value, "/local") || it.Value == "/preview" {
				t.Errorf("local %v: completion still offers %s", local, it.Value)
			}
		}
	}
}

func TestRemoteAttachmentOffersOnlyCommandsEveryHostServes(t *testing.T) {
	hosted := append(rpc.BuiltinCommands(), terminalapi.SlashCommand{Name: "review", Description: "t", Kind: "template", Args: "complete"})
	a := &attachUI{commands: hosted, localSettings: config.Settings{ChangeDirectory: true}}
	var got []string
	for _, it := range a.completionItems(true) {
		got = append(got, it.Value)
	}
	var want []string
	for _, c := range rpc.BuiltinCommands() {
		want = append(want, "/"+c.Name)
	}
	want = append(want, "/review")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("remote completion %v, want %v", got, want)
	}
	for _, name := range []string{"tasks", "cd", "new", "resume", "agents", "restart", "btw"} {
		if a.runCommand(name, "") {
			t.Errorf("/%s ran on a remote attachment", name)
		}
	}
}

func TestBuiltinsTableIsCompleteAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range builtins {
		if c.name == "" || c.desc == "" || c.run == nil || strings.ContainsAny(c.name, " /:") {
			t.Errorf("incomplete command %+v", c)
		}
		if seen[c.name] {
			t.Errorf("%s is listed twice", c.name)
		}
		seen[c.name] = true
		if got, ok := findCommand(c.name); !ok || got.name != c.name {
			t.Errorf("findCommand(%q) = %+v, %v", c.name, got, ok)
		}
	}
	for _, name := range []string{"model", "effort", "new", "resume", "compact", "context", "mcp", "quit"} {
		if !seen[name] {
			t.Errorf("/%s is missing", name)
		}
	}
	// A remote attachment keeps every command the host announces as built in.
	for _, c := range rpc.BuiltinCommands() {
		if b, ok := findCommand(c.Name); !ok || !b.remote {
			t.Errorf("/%s from the host is not a remote built-in", c.Name)
		}
	}
	if _, ok := findCommand("nope"); ok {
		t.Error("an unknown name was found")
	}
}

func TestMenuHintOffersRunOnlyWhereEnterRuns(t *testing.T) {
	if got := menuHint(true); got != "tab complete · enter run · esc close" {
		t.Errorf("menuHint(true) = %q", got)
	}
	if got := menuHint(false); got != "tab complete · esc close" {
		t.Errorf("menuHint(false) = %q", got)
	}
}

func hostedCommands() []terminalapi.SlashCommand {
	return append(rpc.BuiltinCommands(),
		terminalapi.SlashCommand{Name: "review", Description: "t", Kind: "template", Args: "complete"},
		terminalapi.SlashCommand{Name: "skill:issue", Description: "Draft an issue\nsecond line", Kind: "skill", Args: "complete"})
}

func TestEnterRunsCommandsWhoseArgumentsAreOptional(t *testing.T) {
	a := &attachUI{localHost: true, commands: hostedCommands()}
	items := map[string]tui.Item{}
	for _, it := range a.completionItems(true) {
		items[it.Label] = it
	}
	for label, want := range map[string]bool{
		"/model":       true,  // no arguments
		"/tasks":       true,  // optional: /tasks stop <id>
		"/compact":     true,  // optional instructions
		"/btw":         false, // needs a question
		"/review":      false, // a template takes its arguments
		"/skill:issue": false,
	} {
		it, ok := items[label]
		if !ok {
			t.Fatalf("%s missing from the menu", label)
		}
		if got := enterRuns(true, it); got != want {
			t.Errorf("enterRuns(%s) = %v, want %v", label, got, want)
		}
	}
	if enterRuns(false, items["/skill:issue"]) {
		t.Error("Enter runs a skill completed mid-message")
	}
	if c, _ := findCommand("cd"); c.args != wantsArgs {
		t.Error("/cd must complete on Enter so that a path can follow")
	}
}

func TestCompletionItemsMidMessageListSkillsOnly(t *testing.T) {
	a := &attachUI{localHost: true, commands: hostedCommands()}
	got := a.completionItems(false)
	if len(got) != 1 || got[0].Label != "/skill:issue" || got[0].Alias != "issue" || got[0].Value != "/skill:issue" || !got[0].Args || strings.Contains(got[0].Detail, "\n") {
		t.Errorf("mid-message: %+v", got)
	}
	var first []string
	for _, it := range a.completionItems(true) {
		first = append(first, it.Label)
	}
	for _, want := range []string{"/model", "/review", "/skill:issue"} {
		if !slices.Contains(first, want) {
			t.Errorf("first word lacks %s: %v", want, first)
		}
	}
	seen := map[string]int{}
	for _, label := range first {
		seen[label]++
		if seen[label] > 1 {
			t.Errorf("%s offered twice", label)
		}
	}
}

func TestReadOnlyCommandTogglesWithoutQueueing(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	if err := server.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	a := &attachUI{term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80,
		client: axonSession{Client: rpc.NewClient(client, client)}, rpcResults: make(chan attachRPCResult, 1)}
	for _, want := range []bool{true, false} {
		a.submit("/ro", modeSend)
		var req struct {
			ID     int
			Method string
			Params struct {
				ReadOnly bool `json:"read_only"`
			}
		}
		if err := json.NewDecoder(server).Decode(&req); err != nil || req.Method != "set_read_only" || req.Params.ReadOnly != want {
			t.Fatalf("/ro request = %+v (%v), want read_only %v", req, err, want)
		}
		if err := json.NewEncoder(server).Encode(map[string]any{"id": req.ID, "result": map[string]any{}}); err != nil {
			t.Fatal(err)
		}
		select {
		case r := <-a.rpcResults:
			if r.err != nil {
				t.Fatal(r.err)
			}
			r.fn()
		case <-time.After(3 * time.Second):
			t.Fatal("/ro did not finish")
		}
		if a.state.ReadOnly != want || len(a.queued) != 0 || a.task != "" {
			t.Fatalf("after /ro: read-only %v, queued %d, task %q", a.state.ReadOnly, len(a.queued), a.task)
		}
	}
}

func TestMenuHintMidMessageSkill(t *testing.T) {
	if got := menuHint(enterRuns(false, tui.Item{Args: true})); got != "tab complete · esc close" {
		t.Errorf("got %q", got)
	}
}

func TestIdleHintOffersTheKeyOverviewOnAnEmptyPrompt(t *testing.T) {
	a := &attachUI{editor: tui.NewEditor(nil)}
	const narrow = len(envHint) - 1
	if got := plain([]string{a.localHint(narrow)})[0]; got != "? for shortcuts" {
		t.Errorf("idle hint %q", got)
	}
	a.editor.SetText("hi")
	if got := a.localHint(narrow); got != "" {
		t.Errorf("the overview opens only on an empty prompt, so a prompt with text has no hint: %q", got)
	}
	a.editor.SetText("")
	a.running = true
	if got := plain([]string{a.localHint(80)})[0]; got != "enter steer · alt+enter queue" {
		t.Errorf("running hint %q", got)
	}
}

func TestModelTextShowsProviderOnlyForSharedIDs(t *testing.T) {
	refs := []string{"openai/gpt-6.1-sol", "chatgpt/gpt-6.1-sol", "openai/gpt-6-luna"}
	shared := sharedModelIDs(refs)
	for ref, want := range map[string]string{
		"openai/gpt-6-luna":   "Luna 6",
		"openai/gpt-6.1-sol":  "Sol 6.1 " + tui.StyleDim + "openai" + tui.StyleDimOff,
		"chatgpt/gpt-6.1-sol": "Sol 6.1 " + tui.StyleDim + "chatgpt" + tui.StyleDimOff,
	} {
		if got := modelText(ref, shared); got != want {
			t.Errorf("modelText(%q) = %q, want %q", ref, got, want)
		}
	}
	if len(sharedModelIDs([]string{"a/x", "a/y"})) != 0 {
		t.Error("one provider's models are never shared")
	}
}
