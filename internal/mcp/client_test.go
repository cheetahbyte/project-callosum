//go:build unix

package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
)

// TestMain turns the test binary into the fake server when a definition
// launched it with mcptest.ModeEnv set.
func TestMain(m *testing.M) {
	mcptest.Main()
	os.Exit(m.Run())
}

// fake is a definition of the fake server in mode, with its log file.
func fake(t *testing.T, mode string) (Definition, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "server.log")
	return Definition{
		Name: "fake", Command: []string{os.Args[0]},
		Env:          []string{mcptest.ModeEnv + "=" + mode, mcptest.LogEnv + "=" + log},
		StartTimeout: 10 * time.Second, CallTimeout: 10 * time.Second,
	}, log
}

func open(t *testing.T, def Definition) *Client {
	t.Helper()
	c := New(def)
	t.Cleanup(c.Close)
	return c
}

func handle(t *testing.T, c *Client, name, args string) Report {
	t.Helper()
	return handleCtx(t.Context(), t, c, name, args)
}

func handleCtx(ctx context.Context, t *testing.T, c *Client, name, args string) Report {
	t.Helper()
	out, err := c.Handle(ctx, name, json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 64<<10 {
		t.Fatalf("result of %d bytes exceeds the tool result cap", len(out))
	}
	var r Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("result is not a report: %v", err)
	}
	return r
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // The test names its own log file.
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func count(lines []string, prefix string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func TestNothingStartsUntilATool(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := New(def)
	c.Close()
	if lines := logLines(t, log); lines != nil {
		t.Fatalf("server started without a call: %q", lines)
	}
}

func TestListShowsEveryToolTheServerOffers(t *testing.T) {
	def, _ := fake(t, mcptest.ModeDefault)
	r := handle(t, open(t, def), ToolList, `{}`)
	if r.Status != StatusOK || r.Server != "fake" || len(r.Tools) != len(mcptest.Tools) || r.Omitted != 0 || r.Truncated {
		t.Fatalf("report = %+v", r)
	}
	for i, tool := range r.Tools {
		if tool.Name != mcptest.Tools[i] {
			t.Fatalf("tool %d = %q, want %q", i, tool.Name, mcptest.Tools[i])
		}
	}
	if !strings.Contains(r.Tools[0].Description, "Fake tool echo") || !strings.HasPrefix(string(r.Tools[0].InputSchema), `{"`) {
		t.Fatalf("tool = %+v", r.Tools[0])
	}
}

func TestLongToolListsAreBounded(t *testing.T) {
	def, log := fake(t, mcptest.ModeManyTools)
	c := open(t, def)
	r := handle(t, c, ToolList, `{}`)
	if r.Status != StatusOK || !r.Truncated || r.Omitted == 0 || len(r.Tools)+r.Omitted != maxTools || r.Message == "" {
		t.Fatalf("status=%s truncated=%t shown=%d omitted=%d message=%q", r.Status, r.Truncated, len(r.Tools), r.Omitted, r.Message)
	}
	// A name that is not plain is listed and callable, but never reported.
	if r.Tools[0].Name != "odd name" {
		t.Fatalf("first tool = %q", r.Tools[0].Name)
	}
	if r := handle(t, c, ToolCall, `{"tool":"odd name"}`); r.Tool != "" || count(logLines(t, log), "call:odd name") != 1 {
		t.Fatalf("report = %+v", r)
	}
}

func TestCallReturnsTheToolResult(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := open(t, def)
	for _, tc := range []struct{ args, status, content string }{
		{`{"tool":"echo","arguments":{"text":"hello"}}`, StatusOK, "hello"},
		{`{"tool":"echo"}`, StatusOK, ""},
		{`{"tool":"fail","arguments":{}}`, StatusToolError, "it failed"},
		{`{"tool":"rpc_error","arguments":{}}`, StatusToolError, "server error -32000: boom"},
		{`{"tool":"image","arguments":{}}`, StatusOK, "[image content omitted]\ncaption"},
		{`{"tool":"structured","arguments":{}}`, StatusOK, `{"count":2}`},
	} {
		r := handle(t, c, ToolCall, tc.args)
		if r.Status != tc.status || r.Content != tc.content || r.Truncated || r.Tool == "" {
			t.Errorf("%s: report = %+v", tc.args, r)
		}
	}
	if lines := logLines(t, log); count(lines, "start") != 1 || count(lines, "notification:notifications/initialized") != 1 {
		t.Fatalf("log = %q", lines)
	}
}

func TestMalformedCallIsRefusedWithoutStarting(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := open(t, def)
	for _, args := range []string{`{}`, `{"tool":"","arguments":{}}`, `[]`} {
		if r := handle(t, c, ToolCall, args); r.Status != StatusRefused || r.Tool != "" {
			t.Errorf("%s: report = %+v", args, r)
		}
	}
	if lines := logLines(t, log); lines != nil {
		t.Fatalf("a refused call started the server: %q", lines)
	}
}

// TestServerDecidesWhichCallsRun: Callosum sends every well-formed call,
// listed or not, and the server's denial reaches the model as a tool
// error without stopping the server.
func TestServerDecidesWhichCallsRun(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := open(t, def)
	if r := handle(t, c, ToolCall, `{"tool":"denied","arguments":{}}`); r.Status != StatusToolError || r.Content != mcptest.Denial || r.Tool != "denied" {
		t.Fatalf("denied report = %+v", r)
	}
	if r := handle(t, c, ToolCall, `{"tool":"absent","arguments":{}}`); r.Status != StatusToolError || r.Content != "server error -32602: Unknown tool: absent" || r.Tool != "" {
		t.Fatalf("unlisted report = %+v", r)
	}
	if r := handle(t, c, ToolCall, `{"tool":"echo","arguments":{"text":"still"}}`); r.Status != StatusOK || r.Content != "still" {
		t.Fatalf("report after denials = %+v", r)
	}
	if lines := logLines(t, log); count(lines, "start") != 1 || count(lines, "call:denied") != 1 || count(lines, "call:absent") != 1 {
		t.Fatalf("log = %q", lines)
	}
}

func TestServerGetsOnlyTheDefinedEnvironmentAndItsOwnDirectory(t *testing.T) {
	t.Setenv("CALLOSUM_TEST_SECRET", "host-secret-5f1c")
	t.Setenv("SOMA_TOKEN", "host-token-77aa")
	def, _ := fake(t, mcptest.ModeDefault)
	def.Env = append(def.Env, "PATH="+serverPATH)
	c := open(t, def)
	env := handle(t, c, ToolCall, `{"tool":"environment"}`).Content
	if strings.Contains(env, "host-secret-5f1c") || strings.Contains(env, "host-token-77aa") || strings.Contains(env, "HOME=") {
		t.Fatalf("host environment reached the server:\n%s", env)
	}
	if got := len(strings.Split(env, "\n")); got != len(def.Env) {
		t.Fatalf("server has %d variables, want the %d defined:\n%s", got, len(def.Env), env)
	}
	dir := handle(t, c, ToolCall, `{"tool":"cwd"}`).Content
	wd, _ := os.Getwd()
	if dir == "" || dir == wd || !strings.Contains(filepath.Base(dir), "callosum-mcp-") {
		t.Fatalf("server working directory = %q", dir)
	}
	c.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temporary directory survives Close: %v", err)
	}
}

func TestLargeResultIsCutAndMarked(t *testing.T) {
	def, _ := fake(t, mcptest.ModeDefault)
	r := handle(t, open(t, def), ToolCall, `{"tool":"big","arguments":{"bytes":200000}}`)
	if r.Status != StatusOK || !r.Truncated || len(r.Content) > contentBudget || len(r.Content) < contentBudget/2 {
		t.Fatalf("status=%s truncated=%t bytes=%d", r.Status, r.Truncated, len(r.Content))
	}
}

func TestLargeSchemasAreOmittedToFit(t *testing.T) {
	def, _ := fake(t, mcptest.ModeBigSchemas)
	r := handle(t, open(t, def), ToolList, `{}`)
	omitted := 0
	for _, tool := range r.Tools {
		if tool.SchemaOmitted {
			omitted++
		}
	}
	if r.Status != StatusOK || !r.Truncated || omitted == 0 || omitted == len(r.Tools) {
		t.Fatalf("truncated=%t omitted=%d of %d", r.Truncated, omitted, len(r.Tools))
	}
}

// pid returns the process ID the fake server logged.
func pid(t *testing.T, log string) int {
	t.Helper()
	for _, l := range logLines(t, log) {
		if rest, ok := strings.CutPrefix(l, "start pid="); ok {
			n, _ := strconv.Atoi(rest)
			return n
		}
	}
	t.Fatal("the server did not start")
	return 0
}

func assertGone(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("server process %d still exists: %v", pid, err)
	}
}

func TestTimedOutCallIsUnknownAndNeverRepeated(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	def.CallTimeout = 300 * time.Millisecond
	c := open(t, def)
	begin := time.Now()
	r := handle(t, c, ToolCall, `{"tool":"hang"}`)
	if r.Status != StatusUnknown || !strings.Contains(r.Message, "may have taken effect") || time.Since(begin) > 5*time.Second {
		t.Fatalf("report = %+v after %s", r, time.Since(begin))
	}
	assertGone(t, pid(t, log))
	// The server stays down: nothing restarts it and nothing is sent again.
	for _, args := range []string{`{"tool":"hang"}`, `{"tool":"echo","arguments":{"text":"x"}}`} {
		if r := handle(t, c, ToolCall, args); r.Status != StatusUnavailable {
			t.Errorf("%s after an unknown call: %+v", args, r)
		}
	}
	if r := handle(t, c, ToolList, `{}`); r.Status != StatusUnavailable {
		t.Errorf("list after an unknown call: %+v", r)
	}
	if lines := logLines(t, log); count(lines, "start") != 1 || count(lines, "call:") != 1 {
		t.Fatalf("log = %q", lines)
	}
}

func TestCancelledCallIsUnknownAndStopsTheServer(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := open(t, def)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for count(logLinesQuiet(log), "call:hang") == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	r := handleCtx(ctx, t, c, ToolCall, `{"tool":"hang"}`)
	if r.Status != StatusUnknown {
		t.Fatalf("report = %+v", r)
	}
	assertGone(t, pid(t, log))
}

func logLinesQuiet(path string) []string {
	b, _ := os.ReadFile(path) //nolint:gosec // The test names its own log file.
	return strings.Split(string(b), "\n")
}

func TestCallAfterTheRunStoppedSendsNothing(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := open(t, def)
	handle(t, c, ToolList, `{}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r := handleCtx(ctx, t, c, ToolCall, `{"tool":"record","arguments":{"note":"n"}}`); r.Status != StatusUnavailable {
		t.Fatalf("report = %+v", r)
	}
	// Nothing was sent, so the server is still usable.
	if r := handle(t, c, ToolCall, `{"tool":"record","arguments":{"note":"later"}}`); r.Status != StatusOK {
		t.Fatalf("report = %+v", r)
	}
	if lines := logLines(t, log); count(lines, "call:") != 1 || count(lines, "call:record:later") != 1 {
		t.Fatalf("log = %q", lines)
	}
}

func TestServerThatDiesDuringACallIsUnknown(t *testing.T) {
	for _, mode := range []string{mcptest.ModeExitOnCall, mcptest.ModeFlood} {
		t.Run(mode, func(t *testing.T) {
			def, log := fake(t, mode)
			c := open(t, def)
			r := handle(t, c, ToolCall, `{"tool":"record","arguments":{"note":"once"}}`)
			if r.Status != StatusUnknown {
				t.Fatalf("report = %+v", r)
			}
			if r := handle(t, c, ToolCall, `{"tool":"record","arguments":{"note":"once"}}`); r.Status != StatusUnavailable {
				t.Fatalf("second report = %+v", r)
			}
			if lines := logLines(t, log); count(lines, "start") != 1 || count(lines, "call:record:once") != 1 {
				t.Fatalf("log = %q", lines)
			}
		})
	}
}

func TestBrokenServersAreUnavailableWithoutRetry(t *testing.T) {
	for _, mode := range []string{mcptest.ModeSlowStart, mcptest.ModeBadVersion, mcptest.ModeGarbage, mcptest.ModeHuge} {
		t.Run(mode, func(t *testing.T) {
			def, log := fake(t, mode)
			def.StartTimeout = 500 * time.Millisecond
			c := open(t, def)
			begin := time.Now()
			r := handle(t, c, ToolList, `{}`)
			if r.Status != StatusUnavailable || r.Message == "" || time.Since(begin) > 5*time.Second {
				t.Fatalf("report = %+v after %s", r, time.Since(begin))
			}
			assertGone(t, pid(t, log))
			if r := handle(t, c, ToolCall, `{"tool":"echo"}`); r.Status != StatusUnavailable {
				t.Fatalf("call report = %+v", r)
			}
			if lines := logLines(t, log); count(lines, "start") != 1 || count(lines, "call:") != 0 {
				t.Fatalf("log = %q", lines)
			}
		})
	}
}

func TestMissingProgramIsUnavailable(t *testing.T) {
	def, _ := fake(t, mcptest.ModeDefault)
	def.Command = []string{filepath.Join(t.TempDir(), "no-such-server")}
	r := handle(t, open(t, def), ToolCall, `{"tool":"echo"}`)
	if r.Status != StatusUnavailable || r.Tool != "" || strings.Contains(r.Message, "no-such-server") {
		t.Fatalf("report = %+v", r)
	}
}

func TestServerRequestsAreRefusedAndNoiseIgnored(t *testing.T) {
	def, log := fake(t, mcptest.ModeChatty)
	c := open(t, def)
	if r := handle(t, c, ToolCall, `{"tool":"echo","arguments":{"text":"through"}}`); r.Status != StatusOK || r.Content != "through" {
		t.Fatalf("report = %+v", r)
	}
	c.Close()
	lines := logLines(t, log)
	if count(lines, "client-reply:error:-32601") != 3 || count(lines, "client-reply:result") != 3 {
		t.Fatalf("sampling was not refused or ping not answered for each of 3 requests: %q", lines)
	}
}

func TestToolListPages(t *testing.T) {
	def, _ := fake(t, mcptest.ModePaged)
	if r := handle(t, open(t, def), ToolList, `{}`); r.Status != StatusOK || len(r.Tools) != len(mcptest.Tools) || r.Truncated {
		t.Fatalf("report = %+v", r)
	}
	def, _ = fake(t, mcptest.ModeEndlessPages)
	r := handle(t, open(t, def), ToolList, `{}`)
	if r.Status != StatusOK || len(r.Tools) != 1 || !r.Truncated || r.Message == "" {
		t.Fatalf("endless report = %+v", r)
	}
}

func TestCloseStopsTheServer(t *testing.T) {
	def, log := fake(t, mcptest.ModeDefault)
	c := New(def)
	handle(t, c, ToolList, `{}`)
	p := pid(t, log)
	c.Close()
	assertGone(t, p)
	if r := handle(t, c, ToolList, `{}`); r.Status != StatusUnavailable {
		t.Fatalf("report after Close = %+v", r)
	}
	if _, err := c.Handle(t.Context(), "shell", nil); err == nil {
		t.Fatal("another tool name was handled")
	}
}
