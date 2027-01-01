//go:build darwin || linux

package hosted_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicClientListsRegisteredMCPWithoutStartingItAndProbesOne(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	c := e.open(ctx, callosum.Options{})
	if empty, err := c.ConfiguredMCP(ctx, ""); err != nil || len(empty.Servers) != 0 || !c.Host().MCPHealth {
		t.Fatalf("empty = %s, %v", dump(empty), err)
	}
	logs := map[string]string{}
	for _, name := range []string{"changed", "first", "second"} {
		raw, log := definition(t, name, mcptest.ModeDefault)
		path := filepath.Join(t.TempDir(), "private-definition.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.Integrations(ctx, "add", path, ""); err != nil {
			t.Fatal(err)
		}
		if name == "changed" {
			if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		logs[name] = log
	}
	list, err := c.ConfiguredMCP(ctx, "")
	if err != nil || len(list.Servers) != 3 {
		t.Fatalf("list = %s, %v", dump(list), err)
	}
	if got := list.Servers[0]; got.Name != "changed" || got.State != callosum.MCPUnusable || !strings.Contains(got.Reason, "changed") {
		t.Errorf("changed = %s", dump(got))
	}
	if got := list.Servers[1]; got != (callosum.ConfiguredMCPServer{Name: "first", Transport: "stdio", State: callosum.MCPConfigured}) {
		t.Errorf("first = %s", dump(got))
	}
	for name, log := range logs {
		if started(t, log) {
			t.Errorf("listing started %s", name)
		}
	}
	ok, err := c.ProbeMCP(ctx, "first", "")
	if err != nil || ok.Status != callosum.MCPProbeOK || !slices.Equal(ok.Tools, mcptest.Tools) || ok.CheckedAt.IsZero() {
		t.Errorf("probe = %s, %v", dump(ok), err)
	}
	bad, err := c.ProbeMCP(ctx, "changed", "")
	if err != nil || bad.Status != callosum.MCPProbeUnusable || bad.Tools != nil {
		t.Errorf("unusable probe = %s, %v", dump(bad), err)
	}
	if !started(t, logs["first"]) || started(t, logs["second"]) || started(t, logs["changed"]) {
		t.Error("a probe must start exactly the server it names")
	}
	if text := dump(list) + dump(ok) + dump(bad); strings.Contains(text, "fixture-secret") || strings.Contains(text, "private-definition") {
		t.Errorf("health holds private configuration: %s", text)
	}
	_, err = c.ProbeMCP(ctx, "absent", "")
	wantCode(t, "probing an unknown server", err, callosum.CodeInvalidRequest)
}

func TestPublicClientReadsAxonMCPHealthAndStopsAProbe(t *testing.T) {
	ctx := testCtx(t)
	home, log := t.TempDir(), filepath.Join(t.TempDir(), "server.log")
	config, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"slow": map[string]any{"command": os.Args[0], "env": map[string]string{mcptest.ModeEnv: mcptest.ModeSlowStart, mcptest.LogEnv: log}},
		"web":  map[string]any{"url": "https://mcp.example.com/private-path", "headers": map[string]string{"Authorization": "fixture-secret"}},
		"old":  map[string]any{"type": "sse", "url": "https://mcp.example.com/private-path"},
		"off":  map[string]any{"command": "/off", "enabled": false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, "mcp.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	e := newPublicEnv(t, nil)
	t.Setenv("HOME", t.TempDir())
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	list, err := c.ConfiguredMCP(ctx, home)
	if err != nil || len(list.Servers) != 3 || len(list.Problems) != 0 {
		t.Fatalf("list = %s, %v", dump(list), err)
	}
	old, slow, web := list.Servers[0], list.Servers[1], list.Servers[2]
	if old.State != callosum.MCPUnusable || old.Reason == "" || slow.State != callosum.MCPConfigured || web.Transport != "http" || web.State != callosum.MCPConfigured {
		t.Errorf("list = %s", dump(list))
	}
	if text := dump(list); strings.Contains(text, "fixture-secret") || strings.Contains(text, "private-path") || started(t, log) {
		t.Errorf("list = %s, started = %t", text, started(t, log))
	}
	_, err = c.ConfiguredMCP(ctx, "relative")
	wantCode(t, "a relative Axon home", err, callosum.CodeInvalidRequest)

	probing, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, probeErr := c.ProbeMCP(probing, "slow", home)
		done <- probeErr
	}()
	for !started(t, log) {
		select {
		case probeErr := <-done:
			t.Fatalf("the probe ended early: %v", probeErr)
		case <-ctx.Done():
			t.Fatal("the server did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	stop()
	if probeErr := receive(ctx, t, done); probeErr == nil {
		t.Error("a cancelled probe reported a result")
	}
	data, err := os.ReadFile(log) //nolint:gosec // G304: a test-owned log.
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(strings.SplitN(string(data), "\n", 2)[0], "start pid="))
	if err != nil {
		t.Fatal(err)
	}
	for syscall.Kill(pid, 0) == nil {
		select {
		case <-ctx.Done():
			t.Fatal("the cancelled probe left its server running")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestPairedClientCannotReadOrProbeMCP(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, nil)
	h := e.servePersonal()
	phone := remoteClient(t, h.base, e.pairDevice(ctx, "phone"))
	for _, path := range []string{"servers", "probe"} {
		err := phone.Call(ctx, "POST", "/v1/mcp/"+path, []byte(`{"name":"x"}`), &struct{}{})
		wantCode(t, path, err, wire.CodeInvalidRequest)
		if !strings.Contains(err.Error(), "no such endpoint") {
			t.Errorf("a paired client reaches %s: %v", path, err)
		}
	}
}
