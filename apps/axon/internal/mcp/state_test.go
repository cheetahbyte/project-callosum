package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/axon/internal/testmcp"
)

type listingRetryTransport struct{ calls int }

func (tr *listingRetryTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.calls++
	status, body := http.StatusUnauthorized, ""
	if tr.calls > 1 {
		status, body = http.StatusOK, `{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestListingRetryClearsError(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	transport := &listingRetryTransport{}
	connection := newHTTP(ServerConfig{URL: "http://unused.invalid/mcp"}, nil)
	connection.client.Transport = transport
	client := &Client{c: connection}
	s := &server{root: root, cfg: ServerConfig{Name: "retry"}, client: client, connection: connectionReady}
	if _, err := s.list(context.Background(), root); err == nil || !s.snapshot().NeedsAuth {
		t.Fatalf("first listing did not report authentication failure: %v", err)
	}
	if _, err := s.list(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	state := s.snapshot()
	if !state.Connected || !state.Listed || state.Err != nil || state.NeedsAuth || len(state.Tools) != 0 {
		t.Fatalf("successful retry retained stale state: %+v", state)
	}
	if _, err := s.list(context.Background(), root); err != nil || transport.calls != 2 {
		t.Fatalf("empty tool list was not cached: calls=%d, err=%v", transport.calls, err)
	}
}

// isolatedConfigRoot keeps local fixtures from reading the developer's shared MCP config.
func isolatedConfigRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("AXON_HOME", root)
	return root
}

func writeConfig(t *testing.T, root string, servers map[string]any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mcp.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return "http://" + addr + "/mcp"
}

func byName(states []ServerState) map[string]ServerState {
	m := map[string]ServerState{}
	for _, s := range states {
		m[s.Name] = s
	}
	return m
}

func TestSnapshotFollowsConnections(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	root := isolatedConfigRoot(t)
	ok := testmcp.Start(testmcp.Options{})
	defer ok.Close()
	locked := testmcp.Start(testmcp.Options{Authorize: func(string) bool { return false }})
	defer locked.Close()
	writeConfig(t, root, map[string]any{
		"a-ok":     map[string]any{"url": ok.URL},
		"b-locked": map[string]any{"url": locked.URL},
		"c-dead":   map[string]any{"url": closedPort(t)},
		"d-off":    map[string]any{"url": ok.URL, "enabled": false},
		"e-hdr":    map[string]any{"url": locked.URL, "headers": map[string]string{"Authorization": "Bearer x"}},
	})
	var changes atomic.Int32
	tool, warnings := New(root, func() { changes.Add(1) })
	if tool == nil || len(warnings) > 0 {
		t.Fatalf("New = %v, %v", tool, warnings)
	}
	defer tool.Close()

	before := byName(tool.Snapshot())
	if len(before) != 5 {
		t.Fatalf("snapshot has %d servers", len(before))
	}
	for name, s := range before {
		if s.Connected || s.Err != nil || s.Listed {
			t.Errorf("%s before use: %+v", name, s)
		}
	}
	if s := before["d-off"]; s.Enabled || s.Transport != "http" {
		t.Errorf("d-off: %+v", s)
	}
	if s := before["a-ok"]; s.Auth != AuthMissing || !s.Enabled || s.Target != ok.URL {
		t.Errorf("a-ok: %+v", s)
	}
	if s := before["e-hdr"]; s.Auth != AuthHeader {
		t.Errorf("e-hdr: %+v", s)
	}
	if c, e := tool.Counts(); c != 0 || e != 4 {
		t.Errorf("Counts = %d/%d, want 0/4", c, e)
	}
	if changes.Load() != 0 {
		t.Error("changed was called before any connection")
	}

	if !tool.Connect(context.Background(), t.TempDir(), "") {
		t.Fatal("Connect reported an unknown server")
	}
	after := byName(tool.Snapshot())
	if s := after["a-ok"]; !s.Connected || !s.Listed || len(s.Tools) != 6 || s.Tools[0] != "echo" || s.Err != nil {
		t.Errorf("a-ok after: %+v", s)
	}
	if s := after["b-locked"]; s.Connected || !s.NeedsAuth || s.Err == nil {
		t.Errorf("b-locked after: %+v", s)
	}
	if s := after["e-hdr"]; !s.NeedsAuth || s.Auth != AuthHeader {
		t.Errorf("e-hdr after: %+v", s)
	}
	if s := after["c-dead"]; s.Connected || s.NeedsAuth || s.Err == nil {
		t.Errorf("c-dead after: %+v", s)
	}
	if s := after["d-off"]; s.Connected || s.Err != nil {
		t.Errorf("d-off after: %+v", s)
	}
	if c, e := tool.Counts(); c != 1 || e != 4 {
		t.Errorf("Counts = %d/%d, want 1/4", c, e)
	}
	if changes.Load() == 0 {
		t.Error("changed was never called")
	}

	tool.Close()
	if s := byName(tool.Snapshot())["a-ok"]; s.Connected {
		t.Error("a-ok still connected after Close")
	}
}

func TestConnectNamesOneServer(t *testing.T) {
	root := isolatedConfigRoot(t)
	a := testmcp.Start(testmcp.Options{})
	defer a.Close()
	b := testmcp.Start(testmcp.Options{})
	defer b.Close()
	writeConfig(t, root, map[string]any{"a": map[string]any{"url": a.URL}, "b": map[string]any{"url": b.URL}})
	tool, _ := New(root, nil)
	defer tool.Close()
	if tool.Connect(context.Background(), root, "nope") {
		t.Error("an unknown name was accepted")
	}
	if !tool.Connect(context.Background(), root, "b") {
		t.Fatal("b was refused")
	}
	got := byName(tool.Snapshot())
	if got["a"].Connected || !got["b"].Connected {
		t.Errorf("a connected %v, b connected %v", got["a"].Connected, got["b"].Connected)
	}
}

func TestConnectCancelledKeepsNoError(t *testing.T) {
	root := isolatedConfigRoot(t)
	srv := testmcp.Start(testmcp.Options{})
	defer srv.Close()
	writeConfig(t, root, map[string]any{"a": map[string]any{"url": srv.URL}})
	tool, _ := New(root, nil)
	defer tool.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tool.Connect(ctx, root, "")
	if s := tool.Snapshot()[0]; s.Err != nil || s.Connected {
		t.Errorf("after a cancelled connect: %+v", s)
	}
}

func TestSnapshotSeesStoredCredentials(t *testing.T) {
	root := isolatedConfigRoot(t)
	srv := testmcp.Start(testmcp.Options{})
	defer srv.Close()
	writeConfig(t, root, map[string]any{"a": map[string]any{"url": srv.URL}})
	err := updateCredentials(root, func(all map[string]Credentials) error {
		all["a"] = Credentials{URL: srv.URL, Access: "tok"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tool, _ := New(root, nil)
	defer tool.Close()
	if s := tool.Snapshot()[0]; s.Auth != AuthStored {
		t.Errorf("Auth = %q", s.Auth)
	}
	if err := os.WriteFile(filepath.Join(root, "mcp-auth.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := tool.Snapshot()[0]; s.Auth != AuthUnreadable || s.AuthErr == nil {
		t.Errorf("unreadable: %+v", s)
	}
}

func TestSnapshotIsSafeDuringCalls(t *testing.T) {
	root := isolatedConfigRoot(t)
	srv := testmcp.Start(testmcp.Options{})
	defer srv.Close()
	servers := map[string]any{}
	for i := range 4 {
		servers[fmt.Sprintf("s%d", i)] = map[string]any{"url": srv.URL}
	}
	servers["dead"] = map[string]any{"url": closedPort(t)}
	writeConfig(t, root, servers)
	tool, _ := New(root, func() {})

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, s := range tool.Snapshot() {
					if s.Connected && s.Listed && len(s.Tools) != 6 {
						t.Errorf("torn snapshot: %+v", s)
					}
				}
				tool.Counts()
			}
		}()
	}
	var workers sync.WaitGroup
	for i := range 4 {
		workers.Add(2)
		go func() {
			defer workers.Done()
			tool.Search(context.Background(), "echo", "", 0)
		}()
		go func() {
			defer workers.Done()
			tool.Connect(context.Background(), root, fmt.Sprintf("s%d", i))
		}()
	}
	workers.Wait()
	close(stop)
	readers.Wait()
	tool.Close()
}

func TestLoadAllKeepsDisabledEntries(t *testing.T) {
	root := isolatedConfigRoot(t)
	writeConfig(t, root, map[string]any{
		"on":      map[string]any{"command": "x"},
		"off":     map[string]any{"url": "http://h/p", "enabled": false},
		"off-bad": map[string]any{"enabled": false},
		"bad":     map[string]any{},
	})
	all, warnings := LoadAll(root)
	if len(all) != 2 || all[0].Name != "off" || !all[0].Disabled || all[1].Name != "on" || all[1].Disabled {
		t.Errorf("LoadAll = %+v", all)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %v", warnings)
	}
	on, _ := LoadConfig(root)
	if len(on) != 1 || on[0].Name != "on" {
		t.Errorf("LoadConfig = %+v", on)
	}
}

func TestNewWithOnlyDisabledServers(t *testing.T) {
	root := isolatedConfigRoot(t)
	writeConfig(t, root, map[string]any{"off": map[string]any{"command": "x", "enabled": false}})
	tool, _ := New(root, nil)
	if tool == nil || tool.Enabled() {
		t.Fatalf("tool = %+v", tool)
	}
	if s := tool.Snapshot(); len(s) != 1 || s[0].Enabled || s[0].Transport != "stdio" {
		t.Errorf("snapshot = %+v", s)
	}
	if c, e := tool.Counts(); c != 0 || e != 0 {
		t.Errorf("Counts = %d/%d", c, e)
	}
}

func TestSetOffHidesTheServerForTheSession(t *testing.T) {
	root := isolatedConfigRoot(t)
	a := testmcp.Start(testmcp.Options{})
	defer a.Close()
	b := testmcp.Start(testmcp.Options{})
	defer b.Close()
	writeConfig(t, root, map[string]any{"a": map[string]any{"url": a.URL}, "b": map[string]any{"url": b.URL}})
	tool, _ := New(root, nil)
	defer tool.Close()
	tool.Connect(context.Background(), root, "")
	if tool.SetOff("nope", true) {
		t.Error("an unknown name was accepted")
	}
	tool.SetOff("a", true)
	got := byName(tool.Snapshot())
	if a := got["a"]; a.Connected || a.Enabled || !a.Off {
		t.Errorf("a after SetOff: %+v", a)
	}
	if c, e := tool.Counts(); c != 1 || e != 1 {
		t.Errorf("counts %d/%d, want 1/1", c, e)
	}
	if names := tool.ServersWith(Codemode); len(names) != 1 || names[0] != "b" {
		t.Errorf("scripts still reach %v", names)
	}
	tool.Connect(context.Background(), root, "a")
	if got := byName(tool.Snapshot())["a"]; got.Connected || got.Err != nil {
		t.Errorf("a server that is off connected or failed: %+v", got)
	}
	tool.SetOff("a", false)
	tool.Connect(context.Background(), root, "a")
	if got := byName(tool.Snapshot())["a"]; !got.Connected || got.Off {
		t.Errorf("a back on: %+v", got)
	}
}

func TestReconnectMakesANewConnection(t *testing.T) {
	root := isolatedConfigRoot(t)
	srv := testmcp.Start(testmcp.Options{})
	defer srv.Close()
	writeConfig(t, root, map[string]any{"a": map[string]any{"url": srv.URL}})
	tool, _ := New(root, nil)
	defer tool.Close()
	tool.Connect(context.Background(), root, "a")
	before := tool.allServers()[0].client
	if !tool.Reconnect(context.Background(), root, "a") {
		t.Fatal("a was refused")
	}
	s := tool.allServers()[0]
	if !tool.Snapshot()[0].Connected || s.client == before || s.client == nil {
		t.Errorf("not a new connection: before %p after %p", before, s.client)
	}
	if tool.Reconnect(context.Background(), root, "nope") {
		t.Error("an unknown name was accepted")
	}
}
