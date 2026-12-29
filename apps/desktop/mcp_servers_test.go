package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type relay struct {
	mu      sync.Mutex
	actions []wire.ManageAction
	held    map[wire.ManageAction]chan struct{}
	broken  bool
	old     bool

	sentDefinitions []string
}

func (w *window) relay(b *box) *relay {
	t := w.t
	t.Helper()
	target, err := client.SocketPath(b.back.dataDir, b.back.home)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "crel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{held: map[wire.ManageAction]chan struct{}{}}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", p.In.Host, p.In.Host
		},
		ModifyResponse: func(resp *http.Response) error {
			r.mu.Lock()
			old := r.old
			r.mu.Unlock()
			if !old || resp.Request.URL.Path != "/v1/host" {
				return nil
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				return err
			}
			body = bytes.ReplaceAll(body, []byte(`"mcp_definitions":true`), []byte(`"mcp_definitions":false`))
			resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
			return nil
		},
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", target)
		}},
	}
	server := &http.Server{ReadHeaderTimeout: callTimeout, Handler: http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/assistants/manage") {
			body, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(bytes.NewReader(body))
			var managed wire.ManageRequest
			_ = json.Unmarshal(body, &managed)
			r.mu.Lock()
			r.actions = append(r.actions, managed.Action)
			held, broken := r.held[managed.Action], r.broken
			r.sentDefinitions = append(r.sentDefinitions, string(managed.Definition))
			r.mu.Unlock()
			if held != nil {
				select {
				case <-held:
				case <-req.Context().Done():
					return
				}
			}
			if broken {
				out.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		proxy.ServeHTTP(out, req)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	w.app.host(b.addr).client = client.New(socket)
	return r
}

func (r *relay) hold(action wire.ManageAction) (release func()) {
	held := make(chan struct{})
	r.mu.Lock()
	r.held[action] = held
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.held, action)
		r.mu.Unlock()
		close(held)
	}
}

func (r *relay) sent(action wire.ManageAction) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range r.actions {
		if a == action {
			n++
		}
	}
	return n
}

func definition(t *testing.T, name, program, log string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"name": name, "command": []string{program}, "env": map[string]string{mcptest.ModeEnv: mcptest.ModeDefault, mcptest.LogEnv: log}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name+".json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func register(t *testing.T, back *backend, path string, assistants ...string) {
	t.Helper()
	rt := back.runtime(back.home)
	view, err := rt.Integrations(t.Context(), "add", path, "")
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimSuffix(filepath.Base(path), ".json")
	for _, id := range assistants {
		if _, err = rt.Integrations(t.Context(), "assign", name, id); err != nil {
			t.Fatal(err, view)
		}
	}
}

func registered(t *testing.T, back *backend) []string {
	t.Helper()
	view, err := back.runtime(back.home).Integrations(t.Context(), "list", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, server := range view.Servers {
		names = append(names, server.Name)
	}
	return names
}

func TestServersPageActsOnTheHostOfTheRow(t *testing.T) {
	f := newFixture(t)
	callo := f.assistant()
	b := f.box()
	localLog, remoteLog := filepath.Join(t.TempDir(), "local"), filepath.Join(t.TempDir(), "remote")
	register(t, f.back, definition(t, "notes", os.Args[0], localLog), callo)
	register(t, b.back, definition(t, "notes", os.Args[0], remoteLog), b.id)
	w := f.paired(b)
	w.settings("MCP servers")
	w.shows("More actions for notes on MiniPC")
	w.shows("More actions for notes on This Mac")
	for _, name := range []string{"callo", "mini"} {
		w.until(name, func() bool { return w.HasExactText(name) })
	}
	w.click("More actions for notes on MiniPC")
	w.click("Test")
	w.shows("11 tools")
	if _, err := os.Stat(remoteLog); err != nil {
		t.Fatal("the paired server did not start", err)
	}
	if _, err := os.Stat(localLog); !os.IsNotExist(err) {
		t.Fatal("the server on this Mac started")
	}
	w.click("More actions for notes on MiniPC")
	w.click("Remove…")
	w.shows("Remove notes from MiniPC?")
	w.shows("mini will lose access.")
	w.click("Cancel")
	w.click("More actions for notes on MiniPC")
	w.click("Remove…")
	w.click("Remove server")
	w.until("the row to go", func() bool { return !w.HasText("More actions for notes on MiniPC") })
	if got := registered(t, b.back); len(got) != 0 {
		t.Fatalf("paired host keeps %v", got)
	}
	if got := registered(t, f.back); !slices.Equal(got, []string{"notes"}) || !w.HasText("More actions for notes on This Mac") {
		t.Fatalf("this Mac has %v", got)
	}
}

func TestServersPageDoesNotWaitForASlowHost(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	register(t, f.back, definition(t, "local-notes", os.Args[0], ""))
	register(t, b.back, definition(t, "remote-notes", os.Args[0], ""))
	w := f.paired(b)
	r := w.relay(b)
	release := r.hold(wire.ManageIntegrations)
	w.settings("MCP servers")
	w.shows("local-notes")
	w.until("the held request", func() bool { return r.sent(wire.ManageIntegrations) == 1 })
	if w.HasText("remote-notes") || w.HasText("No servers yet") {
		t.Fatalf("shown: %q", w.Texts())
	}
	release()
	w.shows("remote-notes")

	w.app.host(b.addr).state.Set(hostOffline)
	w.shows("MiniPC is offline. Its servers show when it’s back.")
	if w.HasText("remote-notes") || !w.HasText("local-notes") {
		t.Fatalf("shown: %q", w.Texts())
	}
	w.app.host(b.addr).state.Set(hostReady)
	w.shows("remote-notes")
}

func TestServersPageShowsWhyAHostCouldNotBeRead(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	w := f.paired(b)
	w.relay(b).broken = true
	w.settings("MCP servers")
	w.shows("MiniPC: Could not load settings.")
	if w.HasText("is offline") || w.HasText("No servers yet") {
		t.Fatalf("shown: %q", w.Texts())
	}
}

func TestTestingAServerShowsProgressAndReasons(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	changed := definition(t, "changed", os.Args[0], "")
	register(t, f.back, changed)
	register(t, f.back, definition(t, "broken", "/nonexistent/program", ""))
	register(t, b.back, definition(t, "slow", os.Args[0], ""))
	other := definition(t, "other", os.Args[0], "")
	register(t, b.back, other)
	register(t, b.back, definition(t, "gone", "/nonexistent/program", ""))
	w := f.paired(b)
	r := w.relay(b)
	w.settings("MCP servers")
	w.shows("More actions for slow on MiniPC")
	release := r.hold(wire.ManageTestIntegration)
	w.click("More actions for slow on MiniPC")
	w.click("Test")
	w.shows("Testing…")
	w.click("More actions for broken on This Mac")
	w.click("Test")
	w.shows("Test failed")
	w.shows("Its program could not be launched.")
	if w.HasText("unavailable") || w.HasText("not started again") {
		t.Fatalf("shown: %q", w.Texts())
	}
	release()
	w.shows("11 tools")

	if err := os.WriteFile(changed, []byte(`{"name":"changed","command":["/bin/cat"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.click("More actions for changed on This Mac")
	w.click("Test")
	w.shows("The MCP definition changed; review it and remove and re-add the integration before use")

	if err := os.WriteFile(other, []byte(`{"name":"other","command":["/bin/cat"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.click("More actions for other on MiniPC")
	w.click("Test")
	w.until("the refusal of the host", func() bool {
		return strings.Count(strings.Join(w.Texts(), "\n"), "MCP definition changed; review it and remove and re-add the integration before use.") == 2
	})
	w.click("More actions for gone on MiniPC")
	w.click("Test")
	w.until("the launch failure of the host", func() bool {
		return strings.Count(strings.Join(w.Texts(), "\n"), "Its program could not be launched.") == 2
	})
	if shown := strings.Join(w.Texts(), "\n"); strings.Contains(shown, "hosted runtime") || strings.Contains(shown, "Hosted runtime") || strings.Contains(shown, "unavailable") {
		t.Fatalf("shown: %q", shown)
	}
}

func TestServerUsersAreNamedOnlyOnTheirHost(t *testing.T) {
	host := newHost(hostConfig{Address: "mini:1", Name: "MiniPC"})
	host.state.Set(hostReady)
	named := func(address, id, name string) assistant {
		return assistant{AssistantItem: runtime.AssistantItem{ID: id, Name: name}, Host: address}
	}
	a := &app{hosts: ui.NewSignalFunc([]*pairedHost{host}, slices.Equal), assistants: newAssistants()}
	a.assistants.Set([]assistant{named("", "1", "Taylor"), named("mini:1", "1", "mini")})
	l := &serverList{runtimes: map[string]*runtimeServers{}, changed: ui.NewSignal(0)}
	for _, address := range []string{"", "mini:1"} {
		l.apply(address, l.next(address), runtime.IntegrationsView{Servers: []runtime.IntegrationServerView{{Name: "notes", AssistantIDs: []string{"1"}}}})
	}
	l.apply("", 0, runtime.IntegrationsView{})
	var got []string
	for _, row := range l.rows(a) {
		got = append(got, row.owner+": "+row.usedBy)
	}
	if !slices.Equal(got, []string{"This Mac: Taylor", "MiniPC: mini"}) {
		t.Fatalf("rows %q", got)
	}
}

func TestServerUsers(t *testing.T) {
	for _, c := range []struct {
		known          []string
		total          int
		usedBy, access string
	}{
		{nil, 0, "", ""},
		{[]string{"callo"}, 1, "callo", "callo will lose access."},
		{[]string{"Taylor", "callo"}, 2, "callo, Taylor", "callo and Taylor will lose access."},
		{[]string{"c", "a", "b"}, 3, "a, b, c", "a, b and c will lose access."},
		{nil, 1, "1 assistant", "1 assistant will lose access."},
		{[]string{"callo"}, 2, "2 assistants", "2 assistants will lose access."},
	} {
		usedBy, access := serverUsers(c.known, c.total)
		if usedBy != c.usedBy || access != c.access {
			t.Errorf("%v of %d: %q, %q", c.known, c.total, usedBy, access)
		}
	}
}

func TestTestFailure(t *testing.T) {
	for reason, want := range map[string]string{ //nolint:gosec // G101: reasons shown to the user, not credentials
		"": "",
		"the MCP server is unavailable: its program could not be launched; it is not started again in this run":   "Its program could not be launched.",
		"the MCP definition changed; review it and remove and re-add the integration before use":                  "The MCP definition changed; review it and remove and re-add the integration before use.",
		"the MCP server is unavailable: it needs a sign-in or a valid token; it is not started again in this run": "It needs a sign-in or a valid token.",
		"the MCP server is unavailable: its program was not found; it is not started again in this run":           "Its program was not found.",
		"Already a sentence.": "Already a sentence.",
		"élan is missing!":    "Élan is missing!",
	} {
		if got := testFailure(reason); got != want {
			t.Errorf("%q: %q", reason, got)
		}
	}
}
