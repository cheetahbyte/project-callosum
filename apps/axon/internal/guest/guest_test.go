package guest

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
)

// The test binary is its own guest when AXON_GUEST_TEST names a directory.
func TestMain(m *testing.M) {
	if dir := os.Getenv("AXON_GUEST_TEST"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "guest.pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
		if err := Serve(context.Background(), os.Stdin, os.Stdout, dir); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type peer struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Reader
}

func (p *peer) send(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, s+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *peer) recv() map[string]any {
	p.t.Helper()
	line, err := p.out.ReadBytes('\n')
	if err != nil {
		p.t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(line, &f); err != nil {
		p.t.Fatal(err)
	}
	return f
}

func errCode(f map[string]any) string {
	e, _ := f["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func resultText(f map[string]any) (string, bool) {
	r, _ := f["result"].(map[string]any)
	var b strings.Builder
	content, _ := r["content"].([]any)
	for _, c := range content {
		b.WriteString(c.(map[string]any)["text"].(string))
	}
	isErr, _ := r["is_error"].(bool)
	return b.String(), isErr
}

// TestServe speaks the protocol as a direct client such as Crumble would:
// handshake rules, the four tools in the guest's directory, an unsupported
// tool, cancellation, and the end of input stopping the running calls.
func TestServe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- Serve(context.Background(), inR, outW, dir); _ = outW.Close() }()
	p := &peer{t, inW, bufio.NewReader(outR)}

	p.send(`{"id":1,"method":"call","params":{"tool":"read","arguments":{"path":"a.txt"}}}`)
	if f := p.recv(); errCode(f) != "handshake_required" {
		t.Fatal(f)
	}
	p.send(`{"id":2,"method":"hello","params":{"version":2}}`)
	if f := p.recv(); errCode(f) != "unsupported_version" {
		t.Fatal(f)
	}
	p.send(`{"id":3,"method":"hello","params":{"version":1}}`)
	if f := p.recv(); fmt.Sprint(f["result"]) != "map[tools:[bash edit read write] version:1]" {
		t.Fatal(f)
	}
	steps := []struct{ req, want string }{
		{`{"tool":"edit","arguments":{"path":"a.txt","edits":[{"oldText":"one","newText":"two"}]}}`, "Successfully replaced"},
		{`{"tool":"write","arguments":{"path":"b.txt","content":"new\n"}}`, "Successfully wrote"},
		{`{"tool":"read","arguments":{"path":"a.txt"}}`, "two"},
		{`{"tool":"bash","arguments":{"command":"pwd; cat b.txt"}}`, dir},
	}
	for i, s := range steps {
		p.send(fmt.Sprintf(`{"id":%d,"method":"call","params":%s}`, 10+i, s.req))
		f := p.recv()
		if text, isErr := resultText(f); isErr || !strings.Contains(text, s.want) {
			t.Fatalf("%s: %v", s.req, f)
		}
	}
	p.send(`{"id":20,"method":"call","params":{"tool":"grep","arguments":{"pattern":"x"}}}`)
	if f := p.recv(); errCode(f) != "unsupported_tool" {
		t.Fatal(f)
	}

	p.send(`{"id":21,"method":"call","params":{"tool":"bash","arguments":{"command":"echo $$ > sleep.pid; exec sleep 30"}}}`)
	pid := waitPID(t, filepath.Join(dir, "sleep.pid"))
	p.send(`{"method":"cancel","params":{"id":21}}`)
	if f := p.recv(); f["id"] != float64(21) {
		t.Fatal(f)
	} else if text, isErr := resultText(f); !isErr || !strings.Contains(text, "aborted") {
		t.Fatal(f)
	}
	gone(t, pid)

	// The end of input cancels a call in flight and waits for it.
	p.send(`{"id":22,"method":"call","params":{"tool":"bash","arguments":{"command":"echo $$ > sleep2.pid; exec sleep 30"}}}`)
	pid = waitPID(t, filepath.Join(dir, "sleep2.pid"))
	go func() { _, _ = io.Copy(io.Discard, p.out) }()
	_ = inW.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after its input ended")
	}
	gone(t, pid)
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

// gone waits until pid no longer runs; a zombie counts as gone only once its
// parent reaped it, which the guest's bash tool does.
func gone(t *testing.T, pid int) {
	t.Helper()
	for range 500 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d still runs", pid)
}

// guestClient starts this test binary as the guest of dir.
func guestClient(t *testing.T, dir string) *Client {
	t.Helper()
	t.Setenv("AXON_GUEST_TEST", dir)
	c := New([]string{os.Args[0]})
	t.Cleanup(c.Close)
	return c
}

func call(t *testing.T, c *Client, name, args string) (string, bool) {
	t.Helper()
	r := c.Call(t.Context(), nil, name, json.RawMessage(args))
	return text(r), r.IsError
}

// TestClientWorkspaces: two workspaces hold the same relative path; calls
// read and change only the guest's, a disconnect mid-call fails with an
// unknown outcome and no retry, the next call reaches a new guest, and Close
// leaves no guest process.
func TestClientWorkspaces(t *testing.T) {
	host, dir := t.TempDir(), t.TempDir()
	t.Chdir(host)
	for d, text := range map[string]string{host: "host\n", dir: "guest\n"} {
		if err := os.WriteFile(filepath.Join(d, "f.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := guestClient(t, dir)
	if text, isErr := call(t, c, "read", `{"path":"f.txt"}`); isErr || !strings.Contains(text, "guest") {
		t.Fatal(text)
	}
	if text, isErr := call(t, c, "edit", `{"path":"f.txt","edits":[{"oldText":"guest","newText":"edited"}]}`); isErr {
		t.Fatal(text)
	}
	if text, isErr := call(t, c, "grep", `{"pattern":"x"}`); !isErr || !strings.Contains(text, "refused") {
		t.Fatal(text)
	}

	// The guest dies mid-call after the command's side effect.
	text, isErr := call(t, c, "bash", `{"command":"echo ran >> effects; kill -9 $PPID; sleep 1"}`)
	if !isErr || !strings.Contains(text, "outcome is unknown") {
		t.Fatal(text)
	}
	first := waitPID(t, filepath.Join(dir, "guest.pid"))
	gone(t, first)
	_ = os.Remove(filepath.Join(dir, "guest.pid"))
	if text, isErr := call(t, c, "bash", `{"command":"cat f.txt effects"}`); isErr || text != "edited\nran\n" {
		t.Fatalf("after reconnect: %q", text)
	}
	second := waitPID(t, filepath.Join(dir, "guest.pid"))
	c.Close()
	gone(t, second)
	if text, isErr := call(t, c, "read", `{"path":"f.txt"}`); !isErr || !strings.Contains(text, "unavailable") {
		t.Fatal(text)
	}

	if data, _ := os.ReadFile(filepath.Join(host, "f.txt")); string(data) != "host\n" {
		t.Fatalf("host file changed: %q", data)
	}
	if _, err := os.Stat(filepath.Join(host, "effects")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a command ran in the host workspace")
	}
}

// TestClientAbsent: without a reachable guest nothing runs, and the error
// says so.
func TestClientAbsent(t *testing.T) {
	for _, argv := range [][]string{nil, {filepath.Join(t.TempDir(), "missing")}, {"/bin/sh", "-c", "exit 0"}, {"/bin/sh", "-c", "echo '{\"id\":1,\"error\":{\"code\":\"refused\",\"message\":\"no\"}}'; sleep 5"}} {
		c := New(argv)
		text, isErr := call(t, c, "bash", `{"command":"touch ran"}`)
		if !isErr || !strings.Contains(text, "unavailable") || !strings.Contains(text, "Nothing ran") {
			t.Fatalf("%v: %q", argv, text)
		}
		c.Close()
	}
}

// TestClientCancel: a cancelled call returns at once and the guest goes on
// serving.
func TestClientCancel(t *testing.T) {
	dir := t.TempDir()
	c := guestClient(t, dir)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan string, 1)
	go func() {
		r := c.Call(ctx, nil, "bash", json.RawMessage(`{"command":"echo $$ > sleep.pid; exec sleep 30"}`))
		done <- r.Blocks[0].Text
	}()
	pid := waitPID(t, filepath.Join(dir, "sleep.pid"))
	cancel()
	if text := <-done; !strings.Contains(text, "aborted") {
		t.Fatal(text)
	}
	gone(t, pid)
	if text, isErr := call(t, c, "bash", `{"command":"echo ok"}`); isErr || text != "ok\n" {
		t.Fatal(text)
	}
}

// TestServeContext: ctx ends Serve while its input stays open and no one
// reads its output; it stops the running command, closes both streams, and
// leaves no goroutine behind.
func TestServeContext(t *testing.T) {
	dir := t.TempDir()
	before := runtime.NumGoroutine()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, inR, outW, dir) }()
	p := &peer{t, inW, bufio.NewReader(outR)}
	p.send(`{"id":1,"method":"hello","params":{"version":1}}`)
	p.send(`{"id":2,"method":"call","params":{"tool":"bash","arguments":{"command":"echo $$ > sleep.pid; exec sleep 30"}}}`)
	pid := waitPID(t, filepath.Join(dir, "sleep.pid"))
	cancel()
	select {
	case err := <-served:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after ctx ended")
	}
	gone(t, pid)
	if _, err := io.WriteString(inW, "{}\n"); err == nil {
		t.Fatal("Serve left its input open")
	}
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i == 500 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type panicky struct{}

func (panicky) Spec() core.ToolSpec { return core.ToolSpec{Name: "read"} }
func (panicky) Run(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
	panic("boom")
}

// TestRunEncode: a tool panic is an error result, and a result's text is
// cut to maxText on a character boundary.
func TestRunEncode(t *testing.T) {
	if r := run(t.Context(), panicky{}, core.ToolEnv{}, nil); !r.IsError || !strings.Contains(r.Blocks[0].Text, "boom") {
		t.Fatal(r)
	}
	big := strings.Repeat("a", maxText-1) + "é" + "tail"
	out := encode(core.ToolResult{Blocks: []core.Block{{Type: core.BlockText, Text: "x"}, {Type: core.BlockText, Text: big}}}, nil)
	if len(out.Content) != 2 || !utf8.ValidString(out.Content[1].Text) || !strings.HasSuffix(out.Content[1].Text, "truncated to 1 MiB by the guest.]") {
		t.Fatal(len(out.Content))
	}
	if n := len(out.Content[0].Text) + strings.Index(out.Content[1].Text, "\n["); n > maxText {
		t.Fatalf("%d bytes kept", n)
	}
}

const helloOK = `{"id":1,"result":{"version":1,"tools":["bash","edit","read","write"]}}`

// shClient returns a client whose bridge is a shell script.
func shClient(t *testing.T, script string) *Client {
	c := New([]string{"/bin/sh", "-c", script})
	t.Cleanup(c.Close)
	return c
}

// within fails unless f returns in time.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal(what, "blocked")
	}
}

// TestClientSilentHello: a bridge that never answers hello holds neither an
// aborted call, a call waiting behind it, nor Close.
func TestClientSilentHello(t *testing.T) {
	c := shClient(t, "exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan string, 2)
	for range 2 {
		go func() { results <- c.Call(ctx, nil, "read", json.RawMessage(`{"path":"f"}`)).Blocks[0].Text }()
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	within(t, "abort", func() {
		for range 2 {
			if text := <-results; !strings.Contains(text, "aborted") {
				t.Error(text)
			}
		}
	})

	c = shClient(t, "exec sleep 30")
	go c.Call(t.Context(), nil, "read", json.RawMessage(`{"path":"f"}`))
	time.Sleep(100 * time.Millisecond)
	within(t, "Close", c.Close)
}

// TestClientStalledWrite: a bridge that stops reading its input holds
// neither the abort of a call whose request doesn't fit the pipe nor Close.
func TestClientStalledWrite(t *testing.T) {
	c := shClient(t, "read l; echo '"+helloOK+"'; exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan string, 1)
	args := fmt.Sprintf(`{"command":%q}`, strings.Repeat("x", 4<<20))
	go func() { done <- c.Call(ctx, nil, "bash", json.RawMessage(args)).Blocks[0].Text }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	within(t, "abort", func() {
		if text := <-done; !strings.Contains(text, "aborted") {
			t.Error(text)
		}
	})
	within(t, "Close", c.Close)

	// More than maxQueue bytes waiting behind the stalled write drop the
	// connection: both calls end at once with an unknown outcome.
	c = shClient(t, "read l; echo '"+helloOK+"'; exec sleep 30")
	go func() { done <- c.Call(t.Context(), nil, "bash", json.RawMessage(args)).Blocks[0].Text }()
	time.Sleep(200 * time.Millisecond)
	big := fmt.Sprintf(`{"command":%q}`, strings.Repeat("x", maxQueue))
	within(t, "overflow", func() {
		if text, _ := call(t, c, "bash", big); !strings.Contains(text, "outcome is unknown") {
			t.Error(text)
		}
		if text := <-done; !strings.Contains(text, "outcome is unknown") {
			t.Error(text)
		}
	})
}

// TestClientCancelledLaunch: a call whose ctx is done starts no bridge,
// even when it gets the connecting turn.
func TestClientCancelledLaunch(t *testing.T) {
	c := shClient(t, "exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 20 {
		if r := c.Call(ctx, nil, "read", json.RawMessage(`{"path":"f"}`)); !strings.Contains(r.Blocks[0].Text, "aborted") {
			t.Fatal(r)
		}
	}
	if c.conn != nil {
		t.Fatal("started a bridge for a cancelled call")
	}
}

// TestClientResponses: a refusal says so; a response line over maxResponse
// ends the connection with an unknown outcome, and the next call starts a
// new bridge; decoded text over the guest's bound is an unknown outcome.
func TestClientResponses(t *testing.T) {
	c := shClient(t, "read l; echo '"+helloOK+`'; read l; echo '{"id":2,"error":{"code":"busy","message":"no room"}}'; exec sleep 30`)
	if text, isErr := call(t, c, "read", `{"path":"f"}`); !isErr || text != "Workspace refused the call: no room." {
		t.Fatal(text)
	}

	dir := t.TempDir()
	c = shClient(t, "echo >> "+filepath.Join(dir, "starts")+"; read l; echo '"+helloOK+fmt.Sprintf(`'; read l; printf '{"id":2,"result":{"content":[{"type":"text","text":"'; head -c %d /dev/zero | tr '\0' a; printf '"}]}}\n'; exec sleep 30`, maxResponse))
	if text, isErr := call(t, c, "bash", `{"command":"true"}`); !isErr || !strings.Contains(text, "outcome is unknown") {
		t.Fatal(text)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "starts")); len(data) != 1 {
		t.Fatalf("%d starts, want 1: the call was retried", len(data))
	}
	call(t, c, "bash", `{"command":"true"}`)
	if data, _ := os.ReadFile(filepath.Join(dir, "starts")); len(data) != 2 {
		t.Fatalf("%d starts, want 2", len(data))
	}
	// Decoded text may reach maxText plus the truncation note, no more.
	answer := func(id, n int) string {
		return fmt.Sprintf(`read l; printf '{"id":%d,"result":{"content":[{"type":"text","text":"'; head -c %d /dev/zero | tr '\0' a; printf '"}]}}\n'; `, id, n)
	}
	c = shClient(t, "read l; echo '"+helloOK+"'; "+answer(2, maxText+len(truncated))+answer(3, maxText+len(truncated)+1)+"exec sleep 30")
	if text, isErr := call(t, c, "read", `{"path":"f"}`); isErr || len(text) != maxText+len(truncated) {
		t.Fatal(len(text), isErr)
	}
	if text, isErr := call(t, c, "read", `{"path":"f"}`); !isErr || !strings.Contains(text, "more than 1 MiB") || !strings.Contains(text, "outcome is unknown") {
		t.Fatal(text)
	}
}

// TestClientEscapedOutput: Close returns even when a process that left the
// bridge's group still holds the guest's output.
func TestClientEscapedOutput(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "escaped.pid")
	c := shClient(t, "read l; echo '"+helloOK+"'; perl -e 'setpgrp(0,0); open(F, \">\", $ARGV[0]); print F \"$$\\n\"; close F; exec \"sleep\", \"30\"' "+pidFile+" & exec sleep 30")
	go c.Call(t.Context(), nil, "bash", json.RawMessage(`{"command":"true"}`))
	pid := waitPID(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	within(t, "Close", c.Close)
}

// memBlobs is a host blob store in memory.
type memBlobs map[string][]byte

func (m memBlobs) Put(data []byte, ext string) (string, error) {
	name := strconv.Itoa(len(m)) + ext
	m[name] = data
	return name, nil
}
func (m memBlobs) Create(string) (string, io.WriteCloser, error) { return "", nil, errors.New("no") }
func (m memBlobs) Get(name string) ([]byte, error)               { return m[name], nil }
func (m memBlobs) Path(string) string                            { return "" }

var pngData = []byte("\x89PNG\r\n\x1a\nimage")

// TestServeImages: a guest reads an image only for a peer whose hello asks
// for images, sends it inline, and refuses one over maxImage.
func TestServeImages(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	dir := t.TempDir()
	big := append(append([]byte{}, pngData[:8]...), make([]byte, maxImage)...)
	for name, data := range map[string][]byte{"a.png": pngData, "big.png": big} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	serve := func(hello, want string) *peer {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		go func() { _ = Serve(context.Background(), inR, outW, dir); _ = outW.Close() }()
		t.Cleanup(func() { _ = inW.Close() })
		p := &peer{t, inW, bufio.NewReader(outR)}
		p.send(hello)
		if f := p.recv(); fmt.Sprint(f["result"]) != want {
			t.Fatal(f)
		}
		return p
	}
	readPNG := func(p *peer, path string) []any {
		p.send(fmt.Sprintf(`{"id":2,"method":"call","params":{"tool":"read","arguments":{"path":%q}}}`, path))
		f := p.recv()
		r := f["result"].(map[string]any)
		isErr, _ := r["is_error"].(bool)
		content := r["content"].([]any)
		if path == "big.png" && (!isErr || len(content) != 1 || !strings.Contains(fmt.Sprint(content), "at most 3 MiB")) {
			t.Fatal(f)
		}
		return content
	}

	// An older host's hello: text only, as before.
	old := serve(`{"id":1,"method":"hello","params":{"version":1}}`, "map[tools:[bash edit read write] version:1]")
	if c := readPNG(old, "a.png"); len(c) != 1 || !strings.Contains(fmt.Sprint(c), "no blob store") {
		t.Fatal(c)
	}

	p := serve(`{"id":1,"method":"hello","params":{"version":1,"images":true}}`, "map[images:true tools:[bash edit read write] version:1]")
	c := readPNG(p, "a.png")
	if len(c) != 2 {
		t.Fatal(c)
	}
	img := c[1].(map[string]any)
	if img["type"] != "image" || img["mime"] != "image/png" || img["data"] != base64.StdEncoding.EncodeToString(pngData) || img["text"] != nil {
		t.Fatal(img)
	}
	readPNG(p, "big.png")

	// The guest sniffs: a JPEG named .png goes out as image/jpeg, and a file
	// that is no image is a plain read error, not an image block.
	jpeg := []byte("\xff\xd8\xff\xe0jpeg")
	for name, data := range map[string][]byte{"jpeg.png": jpeg, "fake.png": []byte("not an image")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if c := readPNG(p, "jpeg.png"); len(c) != 2 || c[1].(map[string]any)["mime"] != "image/jpeg" || c[1].(map[string]any)["data"] != base64.StdEncoding.EncodeToString(jpeg) {
		t.Fatal(c)
	}
	p.send(`{"id":3,"method":"call","params":{"tool":"read","arguments":{"path":"fake.png"}}}`)
	if r := p.recv()["result"].(map[string]any); r["is_error"] != true || !strings.Contains(fmt.Sprint(r["content"]), "not a PNG, JPEG, GIF, or WebP image") {
		t.Fatal(r)
	}
}

// TestClientImages: the host reads a guest's image into its own blob store,
// with no host file at that path; without a store the outcome is unknown.
func TestClientImages(t *testing.T) {
	host, dir := t.TempDir(), t.TempDir()
	t.Chdir(host)
	if err := os.WriteFile(filepath.Join(dir, "a.png"), pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	c := guestClient(t, dir)
	blobs := memBlobs{}
	r := c.Call(t.Context(), blobs, "read", json.RawMessage(`{"path":"a.png"}`))
	if r.IsError || len(r.Blocks) != 2 || r.Blocks[1].Type != core.BlockImage || r.Blocks[1].MIME != "image/png" || string(blobs[r.Blocks[1].Blob]) != string(pngData) {
		t.Fatal(r)
	}
	if r := c.Call(t.Context(), nil, "read", json.RawMessage(`{"path":"a.png"}`)); !r.IsError || !strings.Contains(text(r), "no blob store") {
		t.Fatal(r)
	}
	// A guest file named .png that holds no image is an ordinary read error.
	if err := os.WriteFile(filepath.Join(dir, "fake.png"), []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = c.Call(t.Context(), blobs, "read", json.RawMessage(`{"path":"fake.png"}`))
	if !r.IsError || strings.Contains(text(r), "unknown") || !strings.Contains(text(r), "not a PNG") || len(blobs) != 1 {
		t.Fatal(r)
	}
}

// TestClientImageResponses: an image from a guest that did not offer
// images, or one that is malformed, mislabelled, or over maxImage, is an
// unknown outcome that stores nothing.
func TestClientImageResponses(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString
	png := `{"type":"image","mime":"image/png","data":"` + b64(pngData) + `"}`
	big := b64(append(append([]byte{}, pngData[:8]...), make([]byte, maxImage-7)...))
	bridge := func(hello string, contents ...string) *Client {
		script, dir := "read l; echo '"+hello+"'; ", t.TempDir()
		for i, c := range contents {
			file := filepath.Join(dir, fmt.Sprintf("r%d", i))
			line := fmt.Sprintf(`{"id":%d,"result":{"content":[%s]}}`+"\n", i+2, c)
			if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			script += "read l; cat " + file + "; "
		}
		return shClient(t, script+"exec sleep 30")
	}
	check := func(c *Client, want string) {
		t.Helper()
		blobs := memBlobs{}
		r := c.Call(t.Context(), blobs, "read", json.RawMessage(`{"path":"a.png"}`))
		if want == "" {
			if r.IsError || len(r.Blocks) != 2 || string(blobs[r.Blocks[1].Blob]) != string(pngData) {
				t.Fatal(r)
			}
			return
		}
		if !r.IsError || !strings.Contains(text(r), want) || !strings.Contains(text(r), "outcome is unknown") || len(blobs) != 0 {
			t.Fatalf("want %q: %+v, %d blobs", want, r, len(blobs))
		}
	}

	check(bridge(helloOK, png), "other than text")

	hello := `{"id":1,"result":{"version":1,"tools":["bash","edit","read","write"],"images":true}}`
	c := bridge(hello,
		`{"type":"text","text":"Read image file"},`+png,
		png+`,{"type":"image","mime":"image/png","data":"not base64"}`,
		`{"type":"image","mime":"image/png","data":"`+b64([]byte("plain text"))+`"}`,
		`{"type":"image","mime":"image/gif","data":"`+b64(pngData)+`"}`,
		`{"type":"image","mime":"image/png","data":"`+big+`"}`,
		`{"type":"audio","data":"`+b64(pngData)+`"}`,
	)
	for _, want := range []string{"", "invalid image", "invalid image", "invalid image", "more than 3 MiB of images", "other than text"} {
		check(c, want)
	}
}

func text(r core.ToolResult) string {
	var b strings.Builder
	for _, blk := range r.Blocks {
		b.WriteString(blk.Text)
	}
	return b.String()
}
