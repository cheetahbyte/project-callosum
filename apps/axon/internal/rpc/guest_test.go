package rpc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/guest"
)

// The test binary is its own guest when AXON_GUEST_TEST names a directory.
func TestMain(m *testing.M) {
	if dir := os.Getenv("AXON_GUEST_TEST"); dir != "" {
		f, _ := os.OpenFile(filepath.Join(dir, "guest.pids"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		_, _ = fmt.Fprintln(f, os.Getpid())
		_ = f.Close()
		if guest.Serve(context.Background(), os.Stdin, os.Stdout, dir) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// startGuestHost opens a host session in its own directory, holding f.txt
// "host", whose guest command is command.
func startGuestHost(t *testing.T, command []string, replies ...string) (*driverTest, *toolRequests, string) {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	cwd, store := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "f.txt"), []byte("host\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &toolRequests{}
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		rec.next = o.Provider
		o.Provider = rec
		return startSession(ctx, o)
	}, nil)
	argv := "["
	for i, a := range command {
		if i > 0 {
			argv += ","
		}
		argv += strconv.Quote(a)
	}
	argv += "]"
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]},"host":{"system":"BOT"},"guest":{"command":%s}}}`, store, strings.Join(replies, ","), argv)))
	return p, rec, cwd
}

func script(code string) string { return fmt.Sprintf(`{"code":%q}`, code) }

const printResult = "\nprint(r.error if hasattr(r, \"error\") else r)"

// TestGuestTools: with host and guest holding f.txt, direct and nested calls
// read, edit, and run commands in the guest's only. A disconnect in the middle
// of a direct or a nested call fails that call with an unknown outcome and
// is not retried there or on the host; shutdown leaves no guest running.
func TestGuestTools(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("guest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXON_GUEST_TEST", dir)
	p, rec, cwd := startGuestHost(t, []string{os.Args[0]},
		call("c1", "edit", `{"path":"f.txt","edits":[{"oldText":"guest","newText":"edited"}]}`),
		call("c2", "codemode", script(`r = tools.read({"path": "f.txt"})`+printResult)),
		call("c3", "bash", `{"command":"echo ran >> effects; ls"}`),
		text("done"),
		call("c4", "bash", `{"command":"echo direct >> effects; kill -9 $PPID; sleep 1"}`),
		call("c5", "codemode", script(`r = tools.bash({"command": "echo nested >> effects; kill -9 $PPID; sleep 1"})`+printResult)),
		text("done"),
	)
	p.success(p.request("set_tools", `{"builtins":["bash","codemode","edit","read"],"tools":[]}`))
	p.success(p.request("prompt", `{"text":"go"}`))
	if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "completed" {
		t.Fatal(f)
	}
	p.success(p.request("prompt", `{"text":"again"}`))
	if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "completed" {
		t.Fatal(f)
	}
	p.shutdown()

	if r := rec.last[1]; r.CallID != "c1" || r.IsError {
		t.Fatalf("edit %+v", r)
	}
	if r := rec.last[2]; !strings.Contains(r.Text(), "edited") {
		t.Fatalf("nested read %+v", r)
	}
	if r := rec.last[3]; r.IsError || !strings.Contains(r.Text(), "effects") || !strings.Contains(r.Text(), "guest.pids") {
		t.Fatalf("bash %+v", r)
	}
	if r := rec.last[5]; !r.IsError || !strings.Contains(r.Text(), "outcome is unknown") {
		t.Fatalf("direct disconnect %+v", r)
	}
	if r := rec.last[6]; !strings.Contains(r.Text(), "outcome is unknown") {
		t.Fatalf("nested disconnect %+v", r)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "effects")); string(data) != "ran\ndirect\nnested\n" {
		t.Fatalf("guest effects %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(cwd, "f.txt")); string(data) != "host\n" {
		t.Fatalf("host file %q", data)
	}
	if _, err := os.Stat(filepath.Join(cwd, "effects")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a command ran on the host")
	}
	pids, _ := os.ReadFile(filepath.Join(dir, "guest.pids"))
	if n := strings.Count(string(pids), "\n"); n != 2 {
		t.Fatalf("%d guests started, want 2: the nested call's after the direct call's disconnect", n)
	}
	for _, line := range strings.Fields(string(pids)) {
		pid, _ := strconv.Atoi(line)
		waitGone(t, pid)
	}
}

// TestGuestImage: a direct and a nested read of a guest PNG reach the model
// as image blocks whose bytes sit in the host session's blob store; the host
// has no such file.
func TestGuestImage(t *testing.T) {
	dir := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\nguest")
	if err := os.WriteFile(filepath.Join(dir, "g.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXON_GUEST_TEST", dir)
	p, rec, cwd := startGuestHost(t, []string{os.Args[0]},
		call("c1", "read", `{"path":"g.png"}`),
		call("c2", "codemode", script(`image(tools.read({"path": "g.png"})["images"][0])`)),
		text("done"),
	)
	p.success(p.request("set_tools", `{"builtins":["codemode","read"],"tools":[]}`))
	p.success(p.request("prompt", `{"text":"go"}`))
	if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "completed" {
		t.Fatal(f)
	}
	p.shutdown()
	if _, err := os.Stat(filepath.Join(cwd, "g.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the host holds g.png")
	}
	for i, r := range rec.last[1:3] {
		if r.IsError || len(r.Blocks) != 2 || r.Blocks[1].Type != core.BlockImage || r.Blocks[1].MIME != "image/png" {
			t.Fatalf("call %d: %+v", i+1, r)
		}
		// startGuestHost's storage directory is a sibling of cwd.
		blobs, _ := filepath.Glob(filepath.Join(filepath.Dir(cwd), "*", "sessions", "*", "*.blobs", r.Blocks[1].Blob))
		if len(blobs) != 1 {
			t.Fatalf("call %d: blob %q found %d times", i+1, r.Blocks[1].Blob, len(blobs))
		}
		if data, _ := os.ReadFile(blobs[0]); string(data) != string(png) {
			t.Fatalf("call %d: blob %q", i+1, data)
		}
	}
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for range 500 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("guest %d still runs", pid)
}

// TestGuestAbsent: without config.guest the workspace tools can't be
// offered; with a guest command that can't start, direct and nested calls
// fail without running anything on the host; a guest needs a host session.
func TestGuestAbsent(t *testing.T) {
	p, _ := startToolHost(t, text("x"))
	for _, name := range guest.Names {
		p.code(p.request("set_tools", fmt.Sprintf(`{"builtins":[%q],"tools":[]}`, name)), "invalid_params")
	}
	p.code(p.request("set_tools", `{"builtins":["grep"],"tools":[]}`), "invalid_params")
	p.shutdown()

	p, rec, cwd := startGuestHost(t, []string{filepath.Join(t.TempDir(), "missing")},
		call("c1", "bash", `{"command":"touch ran"}`),
		call("c2", "codemode", script(`r = tools.write({"path": "ran", "content": "x"})`+printResult)),
		text("done"),
	)
	p.success(p.request("set_tools", `{"builtins":["bash","codemode","write"],"tools":[]}`))
	p.success(p.request("prompt", `{"text":"go"}`))
	p.until("operation_finished")
	p.shutdown()
	for i, r := range rec.last[1:3] {
		if !strings.Contains(r.Text(), "Workspace unavailable") || !strings.Contains(r.Text(), "Nothing ran") {
			t.Fatalf("call %d: %+v", i+1, r)
		}
	}
	if _, err := os.Stat(filepath.Join(cwd, "ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("ran on the host")
	}

	p = runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
		t.Error("opened a guest session without host")
		return nil, errors.New("unexpected open")
	}, nil)
	p.code(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]},"guest":{"command":["x"]}}}`, t.TempDir(), text("x"))), "startup_failed")
	if awaitDriver(t, p.done) == nil {
		t.Fatal("expected startup error")
	}
}

// TestGuestReadOnly: read-only mode refuses every changing guest tool, bash
// included, direct or nested, without reaching the guest.
func TestGuestReadOnly(t *testing.T) {
	p, rec, _ := startGuestHost(t, []string{filepath.Join(t.TempDir(), "missing")},
		call("c1", "bash", `{"command":"true"}`),
		call("c2", "edit", `{"path":"f.txt","edits":[{"oldText":"a","newText":"b"}]}`),
		call("c3", "codemode", script(`r = tools.bash({"command": "true"})`+printResult)),
		text("done"),
	)
	p.success(p.request("set_tools", `{"builtins":["bash","codemode","edit"],"tools":[]}`))
	p.success(p.request("set_read_only", `{"read_only":true}`))
	p.success(p.request("prompt", `{"text":"go"}`))
	p.until("operation_finished")
	p.shutdown()
	for i, r := range rec.last[1:4] {
		if !strings.Contains(r.Text(), "Read-only mode is on") {
			t.Fatalf("call %d: %+v", i+1, r)
		}
	}
}

// TestGuestAbort: aborting a direct and a nested guest command ends the
// operation and the command; aborting a call whose guest never answers hello
// ends the operation, and shutdown while one connects returns.
func TestGuestAbort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AXON_GUEST_TEST", dir)
	sleep := func(name string) string { return "echo $$ > " + name + "; exec sleep 30" }
	p, _, _ := startGuestHost(t, []string{os.Args[0]},
		call("c1", "bash", fmt.Sprintf(`{"command":%q}`, sleep("direct.pid"))),
		call("c2", "codemode", script(fmt.Sprintf(`r = tools.bash({"command": %q})`, sleep("nested.pid"))+printResult)),
	)
	p.success(p.request("set_tools", `{"builtins":["bash","codemode"],"tools":[]}`))
	for _, name := range []string{"direct.pid", "nested.pid"} {
		op := p.success(p.request("prompt", `{"text":"go"}`))["operation_id"].(string)
		pid := waitPID(t, filepath.Join(dir, name))
		p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op))
		if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "aborted" {
			t.Fatalf("%s: %v", name, f[len(f)-1])
		}
		waitGone(t, pid)
	}
	p.shutdown()
	pids, _ := os.ReadFile(filepath.Join(dir, "guest.pids"))
	for _, line := range strings.Fields(string(pids)) {
		pid, _ := strconv.Atoi(line)
		waitGone(t, pid)
	}

	// The silent bridge records its start, so each abort and the shutdown
	// arrive while a call waits for hello.
	bridges := filepath.Join(t.TempDir(), "bridges")
	p, _, _ = startGuestHost(t, []string{"/bin/sh", "-c", `echo $$ >> "$0"; exec sleep 30`, bridges},
		call("c1", "bash", `{"command":"true"}`),
		call("c2", "codemode", script(`r = tools.bash({"command": "true"})`+printResult)),
	)
	p.success(p.request("set_tools", `{"builtins":["bash","codemode"],"tools":[]}`))
	op := p.success(p.request("prompt", `{"text":"go"}`))["operation_id"].(string)
	first := waitPIDs(t, bridges, 1)[0]
	p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op))
	if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "aborted" {
		t.Fatal(f[len(f)-1])
	}
	waitGone(t, first)
	p.success(p.request("prompt", `{"text":"again"}`))
	second := waitPIDs(t, bridges, 2)[1]
	p.request("shutdown", `{}`)
	if err := awaitDriver(t, p.done); err != nil {
		t.Fatal(err)
	}
	waitGone(t, second)
}

// waitPIDs waits until path holds n whole lines of process IDs.
func waitPIDs(t *testing.T, path string, n int) []int {
	t.Helper()
	for range 500 {
		data, _ := os.ReadFile(path)
		if lines := strings.Fields(string(data)); len(lines) >= n && strings.HasSuffix(string(data), "\n") {
			pids := make([]int, len(lines))
			for i, l := range lines {
				pids[i], _ = strconv.Atoi(l)
			}
			return pids
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fewer than %d pids in %s", n, path)
	return nil
}

func waitPID(t *testing.T, path string) int {
	t.Helper()
	for range 500 {
		if data, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(data), "\n") {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no pid in", path)
	return 0
}
