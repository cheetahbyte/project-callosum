package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/testmcp"
)

const echoScript = "r = tools.mcp__crm__echo({\"text\": \"hi\"})\nprint(r.error if hasattr(r, \"error\") else r)"

func echoCall(id string) string {
	return call(id, "codemode", fmt.Sprintf(`{"code":%q}`, echoScript))
}

func servers(url, token string) string {
	return fmt.Sprintf(`{"servers":[{"name":"crm","url":%q,"token":%q}]}`, url, token)
}

// finish runs a prompt to its end and returns its frames.
func (p *driverTest) finish(text string) []map[string]any {
	p.t.Helper()
	p.success(p.request("prompt", fmt.Sprintf(`{"text":%q}`, text)))
	frames := p.until("operation_finished")
	if frames[len(frames)-1]["outcome"] != "completed" {
		p.t.Fatal(frames)
	}
	return frames
}

// TestSessionMCP: from codemode, a rejected token is reported by server name,
// a rotated token works without restart, removal withdraws the tool, close
// releases the transport, and two sessions on one server never share a token.
func TestSessionMCP(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Setenv("HOME", t.TempDir())
	srv := testmcp.Start(testmcp.Options{Session: true, Authorize: func(h string) bool { return h == "Bearer good-a" || h == "Bearer good-b" }})
	defer srv.Close()

	p, rec := startToolHost(t, strings.Join([]string{
		echoCall("c1"), text("one"), echoCall("c2"), text("two"), echoCall("c3"), text("three"),
	}, ","))
	home := os.Getenv("AXON_HOME")
	p.success(p.request("set_tools", `{"builtins":["codemode"],"tools":[]}`))
	p.success(p.request("set_mcp_servers", servers(srv.URL, "stale-secret")))
	frames := p.finish("expired")
	unauthorized := 0
	for _, f := range frames {
		if f["type"] == "mcp_unauthorized" {
			unauthorized++
			if f["server"] != "crm" || len(f) != 2 {
				t.Fatalf("unauthorized frame %v", f)
			}
		}
		if b, _ := json.Marshal(f); strings.Contains(string(b), "stale-secret") {
			t.Fatalf("frame leaks the token: %s", b)
		}
	}
	if unauthorized == 0 {
		t.Fatal("no mcp_unauthorized frame", frames)
	}

	p.success(p.request("set_mcp_servers", servers(srv.URL, "good-a")))
	p.finish("rotated")
	p.success(p.request("set_mcp_servers", `{"servers":[]}`))
	p.finish("removed")
	p.shutdown()
	if got := srv.Deletes(); got != 1 {
		t.Fatalf("removal sent %d DELETEs", got)
	}
	if r := rec.last[1]; !strings.Contains(r.Text(), `"crm" rejected its access token`) || strings.Contains(r.Text(), "stale-secret") {
		t.Fatalf("expired result %+v", r)
	}
	if r := rec.last[3]; !strings.Contains(r.Text(), "echo: hi") {
		t.Fatalf("rotated result %+v", r)
	}
	if r := rec.last[5]; !strings.Contains(r.Text(), "not found") {
		t.Fatalf("removed result %+v", r)
	}
	sessionA := len(srv.Requests())

	// A second session on the same server with its own token.
	p, rec = startToolHost(t, strings.Join([]string{echoCall("c1"), text("one")}, ","))
	p.success(p.request("set_tools", `{"builtins":["codemode"],"tools":[]}`))
	p.success(p.request("set_mcp_servers", servers(srv.URL, "good-b")))
	p.finish("b")
	if r := rec.last[1]; !strings.Contains(r.Text(), "echo: hi") {
		t.Fatalf("session b result %+v", r)
	}
	if got := srv.Deletes(); got != 1 {
		t.Fatalf("DELETEs before close: %d", got)
	}
	p.shutdown()
	if got := srv.Deletes(); got != 2 {
		t.Fatalf("close sent %d DELETEs in all", got)
	}

	for i, q := range srv.Requests() {
		want := map[bool][]string{true: {"Bearer stale-secret", "Bearer good-a"}, false: {"Bearer good-b"}}[i < sessionA]
		if q.Auth != want[0] && (len(want) == 1 || q.Auth != want[1]) {
			t.Fatalf("request %d (%s) carried %q", i, q.Method, q.Auth)
		}
	}
	for _, dir := range []string{home, os.Getenv("HOME")} {
		_ = filepath.WalkDir(dir, func(path string, _ fs.DirEntry, _ error) error {
			if strings.Contains(path, "mcp") {
				t.Errorf("session MCP touched disk: %s", path)
			}
			return nil
		})
	}
}

func TestSetMCPServersRejected(t *testing.T) {
	p, _ := startToolHost(t, text("x"))
	for _, params := range []string{
		`{}`,
		`{"servers":[{"name":"crm"}]}`,
		`{"servers":[{"name":"crm","url":"http://u:pw@127.0.0.1/mcp","token":"secret"}]}`,
		`{"servers":[{"name":"crm","url":"http://127.0.0.1/mcp"},{"name":"crm","url":"http://127.0.0.1/mcp"}]}`,
	} {
		id := p.request("set_mcp_servers", params)
		f := p.reply(id)
		e, _ := f["error"].(map[string]any)
		if e == nil || e["code"] != "invalid_params" || strings.Contains(fmt.Sprint(e), "secret") || strings.Contains(fmt.Sprint(e), "pw") {
			t.Fatalf("%s: %v", params, f)
		}
	}
	p.shutdown()

	p = runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = t.TempDir()
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]}}}`, t.TempDir(), text("x"))))
	p.code(p.request("set_mcp_servers", `{"servers":[]}`), "invalid_params")
	p.shutdown()
}
