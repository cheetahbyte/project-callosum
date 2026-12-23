package computercli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--computer-test-child" {
		os.Args = os.Args[1:]
		os.Exit(Legacy(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func child(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 20*time.Second) // allow graceful shutdown in cleanup
	t.Cleanup(cancel)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"--computer-test-child"}, args...)...) //nolint:gosec // re-exec the current test binary with synthetic arguments
	cmd.WaitDelay = time.Second
	return cmd
}

func combined(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := child(t, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		t.Fatalf("%v: %v: %s", args, err, ee.Stderr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func startChild(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	var diag bytes.Buffer
	cmd.Stderr = &diag
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			t.Errorf("background command %v: %v: %s", cmd.Args[2:], err, diag.String())
		}
	})
}

func TestPairedComputerWorkflowAcrossProcesses(t *testing.T) {
	dir := shortTempDir(t)
	host, state := filepath.Join(dir, "host"), filepath.Join(dir, "computer")
	cwd, exposed, data := filepath.Join(dir, "local"), filepath.Join(dir, "exposed"), filepath.Join(dir, "data")
	for _, path := range []string{cwd, exposed} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const remoteText = "synthetic remote content"
	for path, text := range map[string]string{cwd: "not the remote content", exposed: remoteText} {
		if err := os.WriteFile(filepath.Join(path, "notes.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	owner := child(t, "runtime", "serve", "--state", host, "--listen", "127.0.0.1:0")
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	startChild(t, owner)
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "listening 127.0.0.1:") {
		t.Fatalf("no ready listener: %q, %v", line, err)
	}
	pair := combined(t, "", "runtime", "pair", "--state", host, "--name", "fixture")
	id, ok := strings.CutPrefix(strings.TrimSpace(combined(t, pair, "computer", "pair", "--state", state)), "paired ")
	if !ok || id == "" {
		t.Fatal("no paired computer ID")
	}
	startChild(t, child(t, "computer", "serve", "--state", state, "--workspace", "docs="+exposed))
	awaitComputer(t, host, id)

	results := make(chan map[string]string, 1)
	gateway := scriptedModel(t, results)
	cmd := child(t, "runtime", "run", "--state", host, "--computer", id, "--computer-workspace", "docs", "--cwd", cwd, "--data", data, "--timeout", "5s", "Inspect notes.txt on the selected Computer")
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "SOMA_URL=" + gateway, "SOMA_TOKEN=synthetic-model-credential", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=fixture"}
	var diag bytes.Buffer
	cmd.Stderr = &diag
	answer, err := cmd.Output()
	if err != nil || string(answer) != "read it" {
		t.Fatalf("run: %q, %v; %s", answer, err, &diag)
	}
	after := diag.String()
	if strings.Contains(after, "synthetic-model-credential") || strings.Contains(after, remoteText) {
		t.Fatal("run diagnostics contain credentials or a tool payload")
	}
	runID := resultField(after, "run=")
	if runID == "" {
		t.Fatalf("no run ID in %s", after)
	}
	rec, err := runtime.New(runtime.Options{DataDir: data, Workspace: cwd}).RunRecord(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.LegacyGrant != nil {
		t.Fatal("new execution recorded a legacy grant")
	}
	var replies map[string]string
	select {
	case replies = <-results:
	default:
		t.Fatal("fixture received no tool results")
	}
	assertTrace(t, rec, replies, after, id, remoteText)
}

func awaitComputer(t *testing.T, host, id string) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
		out, diag, code := call(t, "", "runtime", "computers", "--state", host)
		var inventory []computer.ComputerInfo
		if code != 0 || json.Unmarshal([]byte(out), &inventory) != nil {
			t.Fatalf("inventory: %q %s", out, diag)
		}
		if len(inventory) == 1 && inventory[0].ID == id && inventory[0].Connected {
			want := []computer.Capability{
				{Name: computer.CapList, Workspace: "docs", ReadOnly: true},
				{Name: computer.CapRead, Workspace: "docs", ReadOnly: true},
			}
			if localtools.SupportsEdit() {
				want = append(want, computer.Capability{Name: computer.CapEdit, Workspace: "docs"})
			}
			if got := inventory[0].Capabilities; !slices.Equal(got, want) {
				t.Fatalf("advertised capabilities = %+v, want %+v", got, want)
			}
			return
		}
	}
	t.Fatal("computer did not connect")
}

func scriptedModel(t *testing.T, results chan<- map[string]string) string {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body wire.StreamRequest
		if r.URL.Path != "/v1/stream" || r.Header.Get("Authorization") != "Bearer synthetic-model-credential" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		const toolCalls = `{"role":"assistant","blocks":[{"type":"tool_call","callId":"list1","name":"computer_list","args":{"path":"."}},{"type":"tool_call","callId":"read1","name":"computer_read","args":{"path":"notes.txt"}}],"stopReason":"tool_calls"}`
		const answer = `{"role":"assistant","blocks":[{"type":"text","text":"read it"}],"stopReason":"stop"}`
		switch calls.Add(1) {
		case 1:
			offered := map[string]bool{}
			for _, tool := range body.Request.Tools {
				offered[tool.Name] = true
			}
			if !offered["computer_list"] || !offered["computer_read"] || !offered["shell"] {
				t.Errorf("not an ordinary agent with Computer tools: %v", offered)
			}
			writeReply(w, toolCalls)
		case 2:
			replies := map[string]string{}
			for _, msg := range body.Request.Messages {
				if msg.Role == "tool" {
					for _, block := range msg.Blocks {
						var out computer.Outcome
						if json.Unmarshal([]byte(block.Text), &out) == nil {
							replies[out.OperationID] = block.Text
						}
					}
				}
			}
			results <- replies
			writeReply(w, answer)
		default:
			t.Error("extra model request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func writeReply(w io.Writer, reply string) {
	_, _ = fmt.Fprintf(w, "{\"stream\":\"fixture\"}\n{\"done\":true,\"message\":%s}\n", reply)
}

func resultField(out, prefix string) string {
	for _, token := range strings.Fields(out) {
		if val, ok := strings.CutPrefix(token, prefix); ok {
			return val
		}
	}
	return ""
}

func assertTrace(t *testing.T, rec runtime.RunRecord, replies map[string]string, diag, id, remoteText string) {
	t.Helper()
	seen := map[string]bool{}
	for _, entry := range rec.Entries {
		op := entry.Operation
		if op == nil {
			continue
		}
		seen[op.Tool] = true
		text := replies[op.ID]
		if op.Outcome != "ok" || op.Effect != "none" || !strings.Contains(diag, "operation="+op.ID) || !strings.Contains(text, `"computer":"`+id+`"`) || !strings.Contains(text, `"workspace":"docs"`) {
			t.Errorf("operation %s did not correlate and settle successfully: %s / %s", op.ID, text, diag)
		}
		if op.Tool == "computer_read" && (!strings.Contains(text, remoteText) || strings.Contains(text, "not the remote content")) {
			t.Errorf("read: %s", text)
		}
		if op.Tool == "computer_list" && !strings.Contains(text, "notes.txt") {
			t.Errorf("list: %s", text)
		}
	}
	if len(replies) != 2 || len(seen) != 2 || !seen["computer_list"] || !seen["computer_read"] {
		t.Errorf("wrong operations: %v / %v", seen, replies)
	}
}
