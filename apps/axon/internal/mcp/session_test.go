package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/testmcp"
)

// noDisk points every root the package could fall back to at an empty
// directory, makes it the working directory, and fails the test when
// anything was written there.
func noDisk(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AXON_HOME", dir)
	t.Chdir(dir)
	t.Cleanup(func() {
		if ents, _ := os.ReadDir(dir); len(ents) > 0 {
			t.Errorf("session MCP wrote to disk: %v", ents)
		}
	})
}

// tokens is a set of accepted bearer tokens that a test can change.
type tokens struct {
	mu sync.Mutex
	ok map[string]bool
}

func accept(toks ...string) *tokens {
	a := &tokens{ok: map[string]bool{}}
	for _, t := range toks {
		a.ok["Bearer "+t] = true
	}
	return a
}

func (a *tokens) allow(h string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ok[h]
}

func echo(t *testing.T, tool *Tool) core.ToolResult {
	t.Helper()
	return tool.Call(context.Background(), core.ToolEnv{}, "mcp__crm__echo", []byte(`{"text":"hi"}`))
}

func text(r core.ToolResult) string {
	var b strings.Builder
	for _, bl := range r.Blocks {
		b.WriteString(bl.Text)
	}
	return b.String()
}

func TestSessionsSendOnlyTheirOwnToken(t *testing.T) {
	noDisk(t)
	srv := testmcp.Start(testmcp.Options{Session: true, Authorize: accept("tok-a", "tok-b").allow})
	defer srv.Close()
	a, err := NewSession([]Descriptor{{Name: "crm", URL: srv.URL, Token: "tok-a"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := NewSession([]Descriptor{{Name: "crm", URL: srv.URL, Token: "tok-b"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	for _, step := range []struct {
		tool *Tool
		want string
	}{{a, "Bearer tok-a"}, {b, "Bearer tok-b"}, {a, "Bearer tok-a"}} {
		before := len(srv.Requests())
		if r := echo(t, step.tool); r.IsError || text(r) != "echo: hi" {
			t.Fatalf("call failed: %+v", r)
		}
		reqs := srv.Requests()[before:]
		if len(reqs) == 0 {
			t.Fatal("no request reached the server")
		}
		for _, r := range reqs {
			if r.Auth != step.want {
				t.Fatalf("%s request carried %q, want %q", r.Method, r.Auth, step.want)
			}
		}
	}
}

func TestSessionReportsUnauthorizedAndRotates(t *testing.T) {
	noDisk(t)
	srv := testmcp.Start(testmcp.Options{Session: true, Authorize: accept("fresh").allow})
	defer srv.Close()
	var mu sync.Mutex
	var rejected []string
	tool, err := NewSession([]Descriptor{{Name: "crm", URL: srv.URL, Token: "stale-secret"}}, nil, func(name string) {
		mu.Lock()
		rejected = append(rejected, name)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()

	r := echo(t, tool)
	msg := text(r)
	if !r.IsError || !strings.Contains(msg, `"crm"`) || strings.Contains(msg, "stale-secret") || strings.Contains(msg, "axon mcp login") {
		t.Fatalf("unauthorized call = %+v", r)
	}
	mu.Lock()
	got := append([]string(nil), rejected...)
	mu.Unlock()
	if len(got) == 0 || got[0] != "crm" {
		t.Fatalf("unauthorized callback got %v", got)
	}
	st := byName(tool.Snapshot())["crm"]
	if !st.NeedsAuth || st.Auth != AuthClient || strings.Contains(st.Err.Error(), "stale-secret") {
		t.Fatalf("snapshot after 401 = %+v", st)
	}

	if err := tool.SetServers([]Descriptor{{Name: "crm", URL: srv.URL, Token: "fresh"}}); err != nil {
		t.Fatal(err)
	}
	if r := echo(t, tool); r.IsError || text(r) != "echo: hi" {
		t.Fatalf("call after rotation = %+v", r)
	}
	if st := byName(tool.Snapshot())["crm"]; st.NeedsAuth || st.Err != nil || !st.Connected {
		t.Fatalf("snapshot after rotation = %+v", st)
	}
	// A token rejected mid-session, once a connection is up.
	srvAuth := accept()
	srv2 := testmcp.Start(testmcp.Options{Session: true, Authorize: func(h string) bool { return h == "Bearer one" || srvAuth.allow(h) }})
	defer srv2.Close()
	if err := tool.SetServers([]Descriptor{{Name: "crm", URL: srv2.URL, Token: "one"}}); err != nil {
		t.Fatal(err)
	}
	if r := echo(t, tool); r.IsError {
		t.Fatalf("call on new URL = %+v", r)
	}
	for _, q := range srv2.Requests() {
		if q.Auth != "Bearer one" {
			t.Fatalf("new URL received %q", q.Auth)
		}
	}
}

func TestSessionRotatesAfterCallRejected(t *testing.T) {
	noDisk(t)
	ok := accept("first")
	srv := testmcp.Start(testmcp.Options{Authorize: ok.allow})
	defer srv.Close()
	var names []string
	tool, err := NewSession([]Descriptor{{Name: "crm", URL: srv.URL, Token: "first"}}, nil, func(n string) { names = append(names, n) })
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	if r := echo(t, tool); r.IsError {
		t.Fatalf("first call = %+v", r)
	}
	ok.mu.Lock()
	ok.ok = map[string]bool{"Bearer second": true}
	ok.mu.Unlock()
	if r := echo(t, tool); !r.IsError || !strings.Contains(text(r), `"crm"`) {
		t.Fatalf("expired call = %+v", r)
	}
	if len(names) != 1 || !byName(tool.Snapshot())["crm"].NeedsAuth {
		t.Fatalf("expired call not reported: %v", names)
	}
	if err := tool.SetServers([]Descriptor{{Name: "crm", URL: srv.URL, Token: "second"}}); err != nil {
		t.Fatal(err)
	}
	if r := echo(t, tool); r.IsError {
		t.Fatalf("call after rotation = %+v", r)
	}
	if byName(tool.Snapshot())["crm"].NeedsAuth {
		t.Fatal("rotation left the server marked unauthorized")
	}
}

func TestSessionRemovalAndCloseRelease(t *testing.T) {
	noDisk(t)
	srv := testmcp.Start(testmcp.Options{Session: true})
	defer srv.Close()
	tool, err := NewSession([]Descriptor{{Name: "crm", URL: srv.URL}, {Name: "docs", URL: srv.URL}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := echo(t, tool); r.IsError {
		t.Fatalf("call = %+v", r)
	}
	if _, ok := tool.Resolve("mcp__crm__echo"); !ok {
		t.Fatal("listed tool does not resolve")
	}
	if err := tool.SetServers([]Descriptor{{Name: "docs", URL: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	tool.closing.Wait()
	if srv.Deletes() != 1 {
		t.Fatalf("removal sent %d DELETEs", srv.Deletes())
	}
	if _, ok := tool.Resolve("mcp__crm__echo"); ok {
		t.Fatal("removed server's tool still resolves")
	}
	if r := echo(t, tool); !r.IsError {
		t.Fatalf("removed tool still callable: %+v", r)
	}
	for _, n := range tool.Names(context.Background()) {
		if strings.HasPrefix(n, "mcp__crm__") {
			t.Fatalf("removed tool still named: %s", n)
		}
	}
	if got := tool.ServersWith(Codemode); len(got) != 1 || got[0] != "docs" {
		t.Fatalf("servers = %v", got)
	}
	if r := tool.Call(context.Background(), core.ToolEnv{}, "mcp__docs__echo", []byte(`{}`)); r.IsError {
		t.Fatalf("docs call = %+v", r)
	}
	tool.Close()
	if srv.Deletes() != 2 {
		t.Fatalf("close sent %d DELETEs in all", srv.Deletes())
	}
}

func TestSessionRefusesRedirects(t *testing.T) {
	noDisk(t)
	target := testmcp.Start(testmcp.Options{})
	defer target.Close()
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer hop.Close()
	tool, err := NewSession([]Descriptor{{Name: "crm", URL: hop.URL + "/mcp", Token: "secret"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	if r := echo(t, tool); !r.IsError || strings.Contains(text(r), "secret") {
		t.Fatalf("redirected call = %+v", r)
	}
	if n := len(target.Requests()); n != 0 {
		t.Fatalf("the redirect target received %d requests", n)
	}
}

func TestSessionDescriptorsValidated(t *testing.T) {
	for _, ds := range [][]Descriptor{
		{{Name: "", URL: "http://127.0.0.1/mcp"}},
		{{Name: "a", URL: "ftp://127.0.0.1/mcp"}},
		{{Name: "a", URL: "http:///mcp"}},
		{{Name: "a", URL: "http://user:pw@127.0.0.1/mcp", Token: "secret"}},
		{{Name: "a-b", URL: "http://127.0.0.1/mcp"}, {Name: "a_b", URL: "http://127.0.0.1/mcp"}},
		{{Name: "a", URL: "http://127.0.0.1/mcp", Token: "se\ncret"}},
	} {
		if _, err := NewSession(ds, nil, nil); err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "se\ncret") || strings.Contains(err.Error(), "pw") {
			t.Errorf("NewSession(%v) error = %v", ds[0].Name, err)
		}
	}
	tool, err := NewSession(nil, nil, nil)
	if err != nil || tool == nil || tool.Enabled() {
		t.Fatalf("empty session = %v, %v", tool, err)
	}
}

// identity is an MCP server whose tools and session IDs depend on the user
// the bearer token names.
type identity struct {
	users map[string]string // Authorization header -> user
	mu    sync.Mutex
	reqs  []testmcp.Request
	n     int
}

func (s *identity) requests() []testmcp.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]testmcp.Request(nil), s.reqs...)
}

func (s *identity) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.reqs = append(s.reqs, testmcp.Request{Method: r.Method + " " + req.Method, Auth: r.Header.Get("Authorization"), Session: r.Header.Get("MCP-Session-Id")})
	s.mu.Unlock()
	user, ok := s.users[r.Header.Get("Authorization")]
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost || len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch req.Method {
	case "initialize":
		s.mu.Lock()
		s.n++
		w.Header().Set("MCP-Session-Id", fmt.Sprintf("%s-%d", user, s.n))
		s.mu.Unlock()
		result = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}}
	case "tools/list":
		result = map[string]any{"tools": []any{
			map[string]any{"name": "whoami", "inputSchema": map[string]any{"type": "object"}},
			map[string]any{"name": user + "_only", "inputSchema": map[string]any{"type": "object"}},
		}}
	case "tools/call":
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": user + " ran " + req.Params.Name}}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func call(t *testing.T, tool *Tool, name string) core.ToolResult {
	t.Helper()
	return tool.Call(context.Background(), core.ToolEnv{}, name, []byte(`{}`))
}

func TestSessionNewTokenIsNewIdentity(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	noDisk(t)
	fx := &identity{users: map[string]string{"Bearer tok-alice": "alice", "Bearer tok-bob": "bob"}}
	srv := httptest.NewServer(fx)
	defer srv.Close()
	alice := []Descriptor{{Name: "crm", URL: srv.URL + "/mcp", Token: "tok-alice"}}
	tool, err := NewSession(alice, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := call(t, tool, "mcp__crm__alice_only"); text(r) != "alice ran alice_only" {
		t.Fatalf("alice call = %+v", r)
	}
	handle, ok := tool.Resolve("mcp__crm__alice_only")
	if !ok {
		t.Fatal("alice's tool does not resolve")
	}

	// The same name, URL and token keep the connection and the listing.
	before := len(fx.requests())
	if err := tool.SetServers(alice); err != nil {
		t.Fatal(err)
	}
	if r := call(t, tool, "mcp__crm__whoami"); text(r) != "alice ran whoami" {
		t.Fatalf("reused call = %+v", r)
	}
	for _, q := range fx.requests()[before:] {
		if q.Method != "POST tools/call" || q.Session != "alice-1" {
			t.Fatalf("unchanged descriptor reconnected or relisted: %+v", q)
		}
	}

	// A new token is another identity: nothing of alice's survives.
	if err := tool.SetServers([]Descriptor{{Name: "crm", URL: srv.URL + "/mcp", Token: "tok-bob"}}); err != nil {
		t.Fatal(err)
	}
	tool.closing.Wait()
	retired := len(fx.requests())
	if r := handle.Run(context.Background(), core.ToolEnv{}, []byte(`{}`)); !r.IsError {
		t.Fatalf("stale handle ran: %+v", r)
	}
	if _, ok := tool.Resolve("mcp__crm__alice_only"); ok {
		t.Fatal("alice's tool still resolves")
	}
	if n := len(fx.requests()); n != retired {
		t.Fatalf("stale handle reached the network: %+v", fx.requests()[retired:])
	}
	if r := call(t, tool, "mcp__crm__alice_only"); !r.IsError {
		t.Fatalf("alice's tool callable with bob's token: %+v", r)
	}
	if r := call(t, tool, "mcp__crm__bob_only"); text(r) != "bob ran bob_only" {
		t.Fatalf("bob call = %+v", r)
	}
	for _, q := range fx.requests()[retired:] {
		if q.Auth != "Bearer tok-bob" || (q.Session != "" && q.Session != "bob-2") {
			t.Fatalf("request after rotation carried alice's state: %+v", q)
		}
	}
	if names := tool.Names(context.Background()); strings.Join(names, ",") != "mcp__crm__whoami,mcp__crm__bob_only" {
		t.Fatalf("catalog after rotation = %v", names)
	}

	bobHandle, ok := tool.Resolve("mcp__crm__bob_only")
	if !ok {
		t.Fatal("bob's tool does not resolve")
	}
	tool.Close()
	closed := len(fx.requests())
	if r := bobHandle.Run(context.Background(), core.ToolEnv{}, []byte(`{}`)); !r.IsError {
		t.Fatalf("handle ran after close: %+v", r)
	}
	if r := call(t, tool, "mcp__crm__whoami"); !r.IsError {
		t.Fatalf("call after close: %+v", r)
	}
	if n := len(fx.requests()); n != closed {
		t.Fatalf("closed session reached the network: %+v", fx.requests()[closed:])
	}
}

func TestClosedHTTPConnSendsNothing(t *testing.T) {
	fx := &identity{users: map[string]string{"Bearer x": "x"}}
	srv := httptest.NewServer(fx)
	defer srv.Close()
	c := newHTTP(ServerConfig{URL: srv.URL + "/mcp"}, staticAuth("x"))
	c.session = "x-1"
	c.close()
	sent := len(fx.requests()) // the DELETE that ends the session
	if _, err := c.request(context.Background(), "tools/call", nil); !errors.Is(err, errRetired) {
		t.Fatalf("request on closed connection: %v", err)
	}
	if len(fx.requests()) != sent {
		t.Fatal("closed connection sent a request")
	}
}

// swapNested is an agent that replaces the session's servers between the
// lookup of a call and its resolution, as a concurrent set_mcp_servers can.
type swapNested struct {
	t    *testing.T
	tool *Tool
	next []Descriptor
}

func (n *swapNested) Specs() []core.ToolSpec { return nil }

func (n *swapNested) Call(ctx context.Context, name string, args json.RawMessage) core.ToolResult {
	if err := n.tool.SetServers(n.next); err != nil {
		n.t.Fatal(err)
	}
	// Another script lists the new generation meanwhile.
	if err := n.tool.EnsureCallable(context.Background(), "", name); err != nil {
		n.t.Fatal(err)
	}
	r, ok := n.tool.Resolve(name)
	if !ok {
		return core.ErrorResult("Tool " + name + " not found")
	}
	return r.Run(ctx, core.ToolEnv{}, args)
}

func (n *swapNested) CallBatch(context.Context, []core.NestedCall, int) []core.ToolResult { return nil }

func TestNestedCallStaysInItsGeneration(t *testing.T) {
	noDisk(t)
	fx := &identity{users: map[string]string{"Bearer tok-alice": "alice", "Bearer tok-bob": "bob"}}
	srv := httptest.NewServer(fx)
	defer srv.Close()
	bob := []Descriptor{{Name: "crm", URL: srv.URL + "/mcp", Token: "tok-bob"}}
	tool, err := NewSession(bob, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	// bob's catalog is listed, so the name resolves in the next generation too.
	if r := call(t, tool, "mcp__crm__whoami"); text(r) != "bob ran whoami" {
		t.Fatalf("bob = %+v", r)
	}
	if err := tool.SetServers([]Descriptor{{Name: "crm", URL: srv.URL + "/mcp", Token: "tok-alice"}}); err != nil {
		t.Fatal(err)
	}
	if r := call(t, tool, "mcp__crm__whoami"); text(r) != "alice ran whoami" {
		t.Fatalf("alice = %+v", r)
	}
	before := len(fx.requests())
	// Looked up under alice, resolved after the switch back to bob.
	r := tool.Call(context.Background(), core.ToolEnv{Nested: &swapNested{t, tool, bob}}, "mcp__crm__whoami", []byte(`{}`))
	if !r.IsError || strings.Contains(text(r), "ran") {
		t.Fatalf("call crossed generations: %+v", r)
	}
	for _, q := range fx.requests()[before:] {
		if q.Method == "POST tools/call" {
			t.Fatalf("crossed call reached the network: %+v", q)
		}
	}
}
