package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/testmcp"
)

func startHostedMCPTest(t *testing.T, servers string) func() *Client {
	t.Helper()
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "mcp.json"), []byte(servers), 0o600); err != nil {
		t.Fatal(err)
	}
	var cfg startupConfig
	cfg.StorageDir = root
	message := "offline"
	cfg.ScriptedModel.Replies = []scriptReply{{Blocks: []scriptBlock{{Type: "text", Text: &message}}}}
	o := app.Options{Cwd: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if err := cfg.apply(ctx, &o); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hub, err := NewHub(ctx, HubOptions{App: o})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- hub.Serve(ln) }()
	t.Cleanup(func() {
		cancel()
		if err := awaitTransport(t, done); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("hub shutdown: %v", err)
		}
	})
	return func() *Client {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c := NewClient(conn, conn)
		t.Cleanup(func() { _ = c.Close() })
		if _, err := c.Hello(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}
}

func TestHostedMCPListsHostConfigurationWithoutSecrets(t *testing.T) {
	dial := startHostedMCPTest(t, `{"mcpServers":{
		"off-by-config":{"command":"/tmp/configured-mcp","enabled":false},
		"remote":{"url":"http://127.0.0.1/private-path?token=query-secret","headers":{"Authorization":"Bearer header-secret"}},
		"web":{"url":"http://127.0.0.1/oauth-path"}
	}}`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c := dial()
	_, raw, err := c.call(ctx, "mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-path", "oauth-path", "query-secret", "header-secret", "/tmp"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("hosted MCP reply disclosed %s", secret)
		}
	}
	var got MCPStatus
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Connected != 0 || got.Enabled != 2 || len(got.Servers) != 3 {
		t.Fatalf("list = %+v", got)
	}
	disabled, remote, oauth := got.Servers[0], got.Servers[1], got.Servers[2]
	if !slices.Equal(oauth.Actions, []MCPAction{MCPReconnect, MCPLogin, MCPDisable}) {
		t.Errorf("OAuth server actions = %v", oauth.Actions)
	}
	if !slices.Equal(remote.Actions, []MCPAction{MCPReconnect, MCPDisable}) {
		t.Errorf("a server with a configured Authorization header offers %v", remote.Actions)
	}
	if disabled.Name != "off-by-config" || disabled.Status != MCPConfiguredDisabled || len(disabled.Actions) != 0 {
		t.Errorf("configured-disabled server = %+v", disabled)
	}
	if remote.Name != "remote" || remote.Status != MCPDisconnected || remote.ToolCount != nil || remote.Target != "127.0.0.1" {
		t.Errorf("pending server = %+v", remote)
	}
	_, err = c.ActOnMCP(ctx, disabled.Name, MCPEnable)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "invalid_params" {
		t.Fatalf("enabling a configured-disabled server returned %v", err)
	}
	_, err = c.ActOnMCP(ctx, remote.Name, MCPLogin)
	if !errors.As(err, &rpcErr) || rpcErr.Code != "invalid_params" {
		t.Fatalf("logging in to a server with a configured header returned %v", err)
	}
}

func TestHostedMCPActionsUpdateTheSharedSession(t *testing.T) {
	srv := testmcp.Start(testmcp.Options{Session: true, Changing: true})
	t.Cleanup(srv.Close)
	dial := startHostedMCPTest(t, fmt.Sprintf(`{"mcpServers":{"echo":{"url":%q}}}`, srv.URL))
	c, peer := dial(), dial()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	assert := func(result MCPStatus, err error, status MCPConnectionStatus, connected, enabled, tools int) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if result.Connected != connected || result.Enabled != enabled || len(result.Servers) != 1 {
			t.Fatalf("MCP snapshot = %+v; want %d/%d connected", result, connected, enabled)
		}
		s := result.Servers[0]
		if s.Status != status || (tools < 0 && s.ToolCount != nil) || (tools >= 0 && (s.ToolCount == nil || *s.ToolCount != tools)) {
			t.Fatalf("server = %+v; want %s and a tool count of %d (-1 means unknown)", s, status, tools)
		}
	}
	result, err := c.ActOnMCP(ctx, "echo", MCPReconnect)
	assert(result, err, MCPConnected, 1, 1, 6)
	result, err = c.ActOnMCP(ctx, "echo", MCPReconnect)
	assert(result, err, MCPConnected, 1, 1, 7)
	result, err = c.ActOnMCP(ctx, "echo", MCPDisable)
	assert(result, err, MCPOff, 0, 0, -1)
	result, err = peer.MCPStatus(ctx)
	assert(result, err, MCPOff, 0, 0, -1)
	result, err = peer.ActOnMCP(ctx, "echo", MCPEnable)
	assert(result, err, MCPConnected, 1, 1, 7)
	// The server asks for no authorization, so the login fails before any
	// browser opens, and the session's servers are unchanged.
	_, err = c.ActOnMCP(ctx, "echo", MCPLogin)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "mcp_login_failed" || !strings.Contains(rpcErr.Message, "nothing to log in to") {
		t.Fatalf("login to a server without authorization returned %v", err)
	}
	result, err = peer.MCPStatus(ctx)
	assert(result, err, MCPConnected, 1, 1, 7)
}
