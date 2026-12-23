package computer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

const agentTestWait = 5 * time.Second

// fakeRuntime is a hand-written Runtime peer: a real loopback TLS listener
// with its own identity. Tests drive the protocol frame by frame.
type fakeRuntime struct {
	id       Identity
	addr     string
	accepted atomic.Int32 // TCP connections accepted, before the handshake
	conns    chan *fakeRuntimeConn

	mu     sync.Mutex
	ln     net.Listener
	open   []net.Conn
	closed bool
	wg     sync.WaitGroup
}

// fakeRuntimeConn is one accepted connection after its TLS handshake.
type fakeRuntimeConn struct {
	*Conn
	handshakeErr error
	fingerprint  string // the client's proven fingerprint
}

func fakeRuntimeStart(t *testing.T) *fakeRuntime {
	t.Helper()
	id, err := LoadOrCreateIdentity(t.TempDir(), "fake-runtime")
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRuntime{id: id, conns: make(chan *fakeRuntimeConn, 32)}
	r.listen(t, "127.0.0.1:0")
	t.Cleanup(r.stop)
	return r
}

func (r *fakeRuntime) listen(t *testing.T, addr string) {
	t.Helper()
	ln, err := tls.Listen("tcp", addr, ServerTLS(r.id))
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.ln, r.addr, r.closed = ln, ln.Addr().String(), false
	r.mu.Unlock()
	r.wg.Go(func() { r.acceptLoop(ln) })
}

func (r *fakeRuntime) acceptLoop(ln net.Listener) {
	for {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		r.accepted.Add(1)
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			_ = nc.Close()
			return
		}
		r.open = append(r.open, nc)
		r.mu.Unlock()
		tc, ok := nc.(*tls.Conn)
		if !ok {
			_ = nc.Close()
			continue
		}
		hctx, cancel := context.WithTimeout(context.Background(), agentTestWait)
		fc := &fakeRuntimeConn{Conn: NewConn(tc), handshakeErr: tc.HandshakeContext(hctx)}
		cancel()
		if fc.handshakeErr == nil {
			fc.fingerprint, fc.handshakeErr = PeerFingerprint(tc.ConnectionState())
		}
		r.conns <- fc
	}
}

// stop closes the listener and every connection, like a Runtime exiting.
func (r *fakeRuntime) stop() {
	r.mu.Lock()
	r.closed = true
	_ = r.ln.Close()
	for _, c := range r.open {
		_ = c.Close()
	}
	r.open = nil
	r.mu.Unlock()
	r.wg.Wait()
}

// restart stops the Runtime and listens again on the same address.
func (r *fakeRuntime) restart(t *testing.T) {
	t.Helper()
	addr := r.addr
	r.stop()
	r.listen(t, addr)
}

func (r *fakeRuntime) token(fingerprint, secret string) string {
	return PairingToken{Addr: r.addr, Fingerprint: fingerprint, PairingID: "pair_1", Secret: secret}.Encode()
}

func (r *fakeRuntime) accept(t *testing.T) *fakeRuntimeConn {
	t.Helper()
	c := r.acceptAsync()
	if c == nil {
		t.Fatal("no connection from the computer")
	}
	return c
}

// acceptAsync is accept for helper goroutines, which must not call t.Fatal;
// it returns nil on timeout.
func (r *fakeRuntime) acceptAsync() *fakeRuntimeConn {
	select {
	case c := <-r.conns:
		return c
	case <-time.After(agentTestWait):
		return nil
	}
}

// read returns the next frame other than ping or pong.
func (c *fakeRuntimeConn) read(t *testing.T) Frame {
	t.Helper()
	for {
		f, err := c.readAny()
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if f.Type != TypePing && f.Type != TypePong {
			return f
		}
	}
}

func (c *fakeRuntimeConn) readAny() (Frame, error) {
	if err := c.SetReadDeadline(time.Now().Add(agentTestWait)); err != nil {
		return Frame{}, err
	}
	return c.Read(MaxFrameBytes)
}

func (c *fakeRuntimeConn) write(t *testing.T, f Frame) {
	t.Helper()
	if err := c.Write(f); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

// welcome accepts the next connection, checks its hello and welcomes it.
func (r *fakeRuntime) welcome(t *testing.T) (*fakeRuntimeConn, Frame) {
	t.Helper()
	c := r.accept(t)
	if c.handshakeErr != nil {
		t.Fatalf("handshake: %v", c.handshakeErr)
	}
	hello := c.read(t)
	if hello.Type != TypeHello {
		t.Fatalf("first frame = %q, want hello", hello.Type)
	}
	c.write(t, Frame{Type: TypeWelcome, ComputerID: "cmp_test"})
	return c, hello
}

// do sends one operation and returns its outcome.
func (c *fakeRuntimeConn) do(t *testing.T, id, capability, workspace, args string) Frame {
	t.Helper()
	c.write(t, Frame{Type: TypeOp, ID: id, Capability: capability, Workspace: workspace, Args: json.RawMessage(args)})
	return c.outcome(t, id)
}

func (c *fakeRuntimeConn) outcome(t *testing.T, id string) Frame {
	t.Helper()
	f := c.read(t)
	if f.Type != TypeOutcome || f.ID != id {
		t.Fatalf("got %q frame for %q, want the outcome of %q", f.Type, f.ID, id)
	}
	return f
}

// agentTestPair pairs a fresh state directory with r through Pair.
func agentTestPair(t *testing.T, r *fakeRuntime) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	go func() {
		if c := r.acceptAsync(); c != nil {
			if _, err := c.readAny(); err == nil {
				_ = c.Write(Frame{Type: TypePaired, ComputerID: "cmp_test"})
			}
			_ = c.Close()
		}
	}()
	if _, err := Pair(t.Context(), dir, r.token(r.id.Fingerprint, NewSecret())); err != nil {
		t.Fatalf("pair: %v", err)
	}
	return dir
}

// agentTestRun starts RunAgent and returns a channel with its result. The
// agent is stopped, and awaited, when the test ends.
func agentTestRun(t *testing.T, cfg AgentConfig) <-chan error {
	t.Helper()
	if cfg.PingInterval == 0 {
		cfg.PingInterval = time.Second
	}
	cfg.MinBackoff, cfg.MaxBackoff = time.Millisecond, 20*time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done, finished := make(chan error, 1), make(chan struct{})
	go func() {
		done <- RunAgent(ctx, cfg)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(agentTestWait):
			t.Error("RunAgent did not return after cancel")
		}
	})
	return done
}

func agentTestReadFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // G304: the path belongs to the test fixture.
}

// agentTestWorkspace creates a Workspace with a file and a subdirectory.
func agentTestWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello from the computer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// agentTestServe pairs, runs an agent exposing ws as "proj" and returns the
// welcomed connection.
func agentTestServe(t *testing.T, ws string, beforeCall func(context.Context)) (*fakeRuntime, *fakeRuntimeConn) {
	t.Helper()
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: dir, Workspaces: map[string]string{"proj": ws}, beforeCall: beforeCall})
	c, _ := r.welcome(t)
	return r, c
}

func TestCheckPairingDoesNotReplaceMissingKeys(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	if err := CheckPairing(dir); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, keyFile)
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := CheckPairing(dir); err == nil {
		t.Fatal("accepted missing pairing key")
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatal("replaced missing pairing key")
	}
}

func TestPairRecordsRuntimeAndReturnsComputerID(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := filepath.Join(t.TempDir(), "state")
	secret := NewSecret()
	got := make(chan Frame, 1)
	clientFP := make(chan string, 1)
	go func() {
		c := r.acceptAsync()
		if c == nil {
			return
		}
		clientFP <- c.fingerprint
		f, err := c.readAny()
		if err != nil {
			return
		}
		got <- f
		_ = c.Write(Frame{Type: TypePaired, ComputerID: "cmp_abc"})
	}()

	id, err := Pair(t.Context(), dir, r.token(r.id.Fingerprint, secret))
	if err != nil {
		t.Fatal(err)
	}
	if id != "cmp_abc" {
		t.Errorf("computer id = %q, want cmp_abc", id)
	}
	f := <-got
	if f.Type != TypePair || f.PairingID != "pair_1" || f.Secret != secret {
		t.Errorf("runtime received %+v, want a pair frame with the pairing id and secret", f)
	}
	own, err := LoadOrCreateIdentity(dir, "x")
	if err != nil {
		t.Fatal(err)
	}
	if fp := <-clientFP; fp != own.Fingerprint {
		t.Errorf("runtime saw client fingerprint %q, want the computer identity %q", fp, own.Fingerprint)
	}

	path := filepath.Join(dir, "runtime.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("runtime.json mode = %v, want 0600", fi.Mode().Perm())
	}
	b, err := agentTestReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Addr        string `json:"addr"`
		Fingerprint string `json:"fingerprint"`
		ComputerID  string `json:"computer_id"`
	}
	if err = json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if st.Addr != r.addr || st.Fingerprint != r.id.Fingerprint || st.ComputerID != "cmp_abc" {
		t.Errorf("runtime.json = %s", b)
	}
	if strings.Contains(string(b), secret) {
		t.Error("runtime.json contains the pairing secret")
	}
}

func TestPairWithWrongRuntimeFingerprintSendsNothing(t *testing.T) {
	r := fakeRuntimeStart(t)
	impostor, err := LoadOrCreateIdentity(t.TempDir(), "other")
	if err != nil {
		t.Fatal(err)
	}
	secret := NewSecret()
	token := r.token(impostor.Fingerprint, secret)

	_, err = Pair(t.Context(), filepath.Join(t.TempDir(), "state"), token)
	if err == nil {
		t.Fatal("pair succeeded against a runtime with the wrong fingerprint")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), token) {
		t.Errorf("error reveals the token: %v", err)
	}
	c := r.accept(t)
	if c.handshakeErr == nil {
		if f, rerr := c.readAny(); rerr == nil {
			t.Fatalf("runtime received a %q frame from a computer that should have refused it", f.Type)
		}
	}
}

func TestPairSurfacesRuntimeError(t *testing.T) {
	r := fakeRuntimeStart(t)
	go func() {
		if c := r.acceptAsync(); c != nil {
			if _, err := c.readAny(); err == nil {
				_ = c.Write(Frame{Type: TypeError, Error: "pairing expired or already used"})
			}
		}
	}()
	dir := filepath.Join(t.TempDir(), "state")
	secret := NewSecret()
	_, err := Pair(t.Context(), dir, r.token(r.id.Fingerprint, secret))
	if err == nil || !strings.Contains(err.Error(), "pairing expired or already used") {
		t.Fatalf("err = %v, want the runtime's message", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error reveals the secret: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(dir, "runtime.json")); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("runtime.json written after a refused pairing: %v", serr)
	}
}

func TestPairRejectsInvalidToken(t *testing.T) {
	for _, tok := range []string{"", "nonsense", "callosum-pair-1.!!!", PairingToken{Addr: "127.0.0.1:1"}.Encode()} {
		if _, err := Pair(t.Context(), t.TempDir(), tok); err == nil {
			t.Errorf("Pair(%q) succeeded", tok)
		}
	}
}

func TestPairTwiceIsRefusedWithoutDialing(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	before := r.accepted.Load()

	_, err := Pair(t.Context(), dir, r.token(r.id.Fingerprint, NewSecret()))
	if err == nil || !strings.Contains(err.Error(), "already paired") {
		t.Fatalf("err = %v, want already paired", err)
	}
	if r.accepted.Load() != before {
		t.Error("second pairing dialed the runtime and consumed the token")
	}
}

func TestRunAgentUnpaired(t *testing.T) {
	err := RunAgent(t.Context(), AgentConfig{StateDir: t.TempDir()})
	if !errors.Is(err, ErrUnpaired) {
		t.Fatalf("err = %v, want ErrUnpaired", err)
	}
}

func TestRunAgentRejectsInvalidWorkspaces(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, ws := range map[string]map[string]string{
		"empty name":   {"": t.TempDir()},
		"spaced name":  {"my proj": t.TempDir()},
		"missing dir":  {"proj": filepath.Join(t.TempDir(), "absent")},
		"file not dir": {"proj": file},
	} {
		if err := RunAgent(t.Context(), AgentConfig{StateDir: dir, Workspaces: ws}); err == nil {
			t.Errorf("%s: RunAgent accepted the configuration", name)
		}
	}
	if n := r.accepted.Load(); n != 1 {
		t.Errorf("runtime saw %d connections, want only the pairing", n)
	}
}

func TestHelloAdvertisesSupportedCapabilitiesPerWorkspace(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: dir, Workspaces: map[string]string{"web": t.TempDir(), "api": t.TempDir()}})

	_, hello := r.welcome(t)
	if hello.Protocol != ProtocolVersion {
		t.Errorf("protocol = %d, want %d", hello.Protocol, ProtocolVersion)
	}
	var want []Capability
	for _, name := range []string{"api", "web"} {
		want = append(want, Capability{Name: CapList, Workspace: name, ReadOnly: true}, Capability{Name: CapRead, Workspace: name, ReadOnly: true})
		if localtools.SupportsEdit() {
			want = append(want, Capability{Name: CapEdit, Workspace: name})
		}
	}
	if !slices.Equal(hello.Capabilities, want) {
		t.Errorf("capabilities = %+v, want %+v", hello.Capabilities, want)
	}
}

func TestListAndReadReturnWorkspaceContent(t *testing.T) {
	_, c := agentTestServe(t, agentTestWorkspace(t), nil)

	out := c.do(t, "op_1", CapList, "proj", `{"path":"."}`)
	if out.Status != StatusOK {
		t.Fatalf("list: %+v", out)
	}
	var list struct {
		Entries []struct{ Name, Type string }
	}
	if err := json.Unmarshal(out.Result, &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list.Entries {
		names = append(names, e.Name+":"+e.Type)
	}
	if !slices.Equal(names, []string{"notes.txt:file", "sub:dir"}) {
		t.Errorf("entries = %v", names)
	}

	out = c.do(t, "op_2", CapRead, "proj", `{"path":"notes.txt"}`)
	var read struct{ Content string }
	if out.Status != StatusOK || json.Unmarshal(out.Result, &read) != nil {
		t.Fatalf("read: %+v", out)
	}
	if read.Content != "hello from the computer\n" {
		t.Errorf("content = %q", read.Content)
	}
}

func TestPathEscapesFail(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := agentTestWorkspace(t)
	if err := os.Symlink(outside, filepath.Join(ws, "link")); err != nil {
		t.Fatal(err)
	}
	_, c := agentTestServe(t, ws, nil)

	abs, err := json.Marshal(map[string]string{"path": filepath.Join(outside, "secret.txt")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ capability, args string }{
		{CapRead, `{"path":"../secret.txt"}`},
		{CapRead, string(abs)},
		{CapRead, `{"path":"link/secret.txt"}`},
		{CapList, `{"path":"link"}`},
		{CapList, `{"path":".."}`},
	}
	for i, tc := range cases {
		out := c.do(t, "op_"+string(rune('a'+i)), tc.capability, "proj", tc.args)
		if out.Status != StatusFailed {
			t.Errorf("%s %s: status %q, want failed", tc.capability, tc.args, out.Status)
		}
		if strings.Contains(string(out.Result)+out.Error, "outside secret") || strings.Contains(out.Error, outside) {
			t.Errorf("%s %s: outcome leaks outside content: %+v", tc.capability, tc.args, out)
		}
	}
}

func TestUnexposedWorkspaceFails(t *testing.T) {
	_, c := agentTestServe(t, agentTestWorkspace(t), nil)
	for i, ws := range []string{"other", ""} {
		out := c.do(t, "op_"+string(rune('a'+i)), CapList, ws, `{"path":"."}`)
		if out.Status != StatusFailed || out.Error != agentErrWorkspace || out.Result != nil {
			t.Errorf("workspace %q: %+v, want failed as not exposed", ws, out)
		}
	}
}

func TestAgentEditChecksContainmentRevisionAndWriterSlot(t *testing.T) {
	if !localtools.SupportsEdit() {
		t.Skip("workspace edits are not supported on this platform")
	}
	r := fakeRuntimeStart(t)
	state := agentTestPair(t, r)
	ws, outside := agentTestWorkspace(t), agentTestWorkspace(t)
	if err := os.Symlink(outside, filepath.Join(ws, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("notes.txt", filepath.Join(ws, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	agentTestRun(t, AgentConfig{StateDir: state, Workspaces: map[string]string{"proj": ws}})
	c, hello := r.welcome(t)
	if !slices.Contains(hello.Capabilities, Capability{Name: CapEdit, Workspace: "proj"}) {
		t.Fatalf("edit capability not advertised: %+v", hello.Capabilities)
	}
	out := c.do(t, "read", CapRead, "proj", `{"path":"notes.txt"}`)
	var read struct{ Revision string }
	if out.Status != StatusOK || json.Unmarshal(out.Result, &read) != nil || read.Revision == "" {
		t.Fatalf("read did not return a revision: %+v", out)
	}
	args := func(path, newText string) string {
		b, _ := json.Marshal(map[string]string{"path": path, "old": "hello", "new": newText, "revision": read.Revision})
		return string(b)
	}
	for _, tc := range []struct{ name, path, workspace, failure string }{
		{"parent escape", "../notes.txt", "proj", "outside the workspace"},
		{"absolute escape", filepath.Join(outside, "notes.txt"), "proj", "outside the workspace"},
		{"symlink escape", "outside/notes.txt", "proj", "outside the workspace"},
		{"symlink target", "alias.txt", "proj", "path is a symlink"},
		{"missing target", "missing.txt", "proj", "path not found"},
		{"other workspace", "notes.txt", "other", agentErrCapability},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refusal := c.do(t, tc.name, CapEdit, tc.workspace, args(tc.path, "hello again"))
			if refusal.Status != StatusFailed || !strings.Contains(refusal.Error, tc.failure) || strings.Contains(refusal.Error, outside) || refusal.Result != nil {
				t.Errorf("unexpected rejection: %+v", refusal)
			}
		})
	}
	if got, err := agentTestReadFile(filepath.Join(outside, "notes.txt")); err != nil || string(got) != "hello from the computer\n" {
		t.Errorf("outside file was changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "missing.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("edit created a missing file: %v", err)
	}

	writer, err := localtools.OpenWritable(ws)
	if err != nil {
		t.Fatal(err)
	}
	out = c.do(t, "busy", CapEdit, "proj", args("notes.txt", "hello again"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusFailed || !strings.Contains(out.Error, localtools.ErrBusy.Error()) {
		t.Fatalf("edit was not refused while another writer held the workspace: %+v", out)
	}
	if out = c.do(t, "edit", CapEdit, "proj", args("notes.txt", "hello again")); out.Status != StatusOK {
		t.Fatalf("revision from read was not usable after the writer released the slot: %+v", out)
	}
	out = c.do(t, "stale", CapEdit, "proj", args("notes.txt", "hello twice"))
	if out.Status != StatusFailed || !strings.Contains(out.Error, "revision does not match") {
		t.Errorf("stale edit was not refused: %+v", out)
	}
	if got, err := agentTestReadFile(filepath.Join(ws, "notes.txt")); err != nil || string(got) != "hello again from the computer\n" {
		t.Errorf("file = %q, %v", got, err)
	}
}

func TestAgentEditRefusesNonTextAndOversizeChanges(t *testing.T) {
	if !localtools.SupportsEdit() {
		t.Skip("workspace edits are not supported on this platform")
	}
	r := fakeRuntimeStart(t)
	state, ws := agentTestPair(t, r), t.TempDir()
	fixtures := []struct{ file, content, newText, errorText string }{
		{"binary.txt", strings.Repeat("a", localtools.ReadPageBytes) + "\x00", "", "UTF-8 text"},
		{"limit.txt", strings.Repeat("a", localtools.MaxFileBytes-1) + "b", "bc", "larger than"},
	}
	for _, tc := range fixtures {
		if err := os.WriteFile(filepath.Join(ws, tc.file), []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agentTestRun(t, AgentConfig{StateDir: state, Workspaces: map[string]string{"proj": ws}})
	c, _ := r.welcome(t)
	for _, tc := range fixtures {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(ws, tc.file)
			read := c.do(t, "read", CapRead, "proj", `{"path":"`+tc.file+`"}`)
			var page struct{ Revision string }
			if read.Status != StatusOK || json.Unmarshal(read.Result, &page) != nil || page.Revision == "" {
				t.Fatalf("read did not return a revision: %s %s", read.Status, read.Error)
			}
			old := tc.content[len(tc.content)-1:]
			args, _ := json.Marshal(map[string]string{"path": tc.file, "old": old, "new": tc.newText, "revision": page.Revision})
			out := c.do(t, "edit", CapEdit, "proj", string(args))
			if out.Status != StatusFailed || !strings.Contains(out.Error, tc.errorText) {
				t.Errorf("unexpected edit outcome: %+v", out)
			}
			if got, err := agentTestReadFile(path); err != nil || string(got) != tc.content {
				t.Errorf("file changed or could not be read: %v", err)
			}
		})
	}
}

func TestUnsupportedCapabilitiesFailAndChangeNothing(t *testing.T) {
	ws := agentTestWorkspace(t)
	_, c := agentTestServe(t, ws, nil)
	args := map[string]string{
		"shell":    `{"command":"touch pwned.txt"}`,
		"fs.write": `{"path":"pwned.txt","content":"x"}`,
		"write":    `{"path":"pwned.txt","content":"x"}`,
		"edit":     `{"path":"notes.txt","old":"hello","new":"pwned","revision":"r"}`,
		"list":     `{"path":"."}`,
		"":         `{"path":"."}`,
	}
	for capability, a := range args {
		out := c.do(t, "op_"+capability, capability, "proj", a)
		if out.Status != StatusFailed || out.Error != agentErrCapability || out.Result != nil {
			t.Errorf("capability %q: %+v, want failed as not offered", capability, out)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, "pwned.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused capability created a file: %v", err)
	}
	b, err := agentTestReadFile(filepath.Join(ws, "notes.txt"))
	if err != nil || string(b) != "hello from the computer\n" {
		t.Errorf("notes.txt changed: %q, %v", b, err)
	}
}

func TestNotPairedIsTerminal(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	done := agentTestRun(t, AgentConfig{StateDir: dir})

	c := r.accept(t)
	if f := c.read(t); f.Type != TypeHello {
		t.Fatalf("first frame = %q, want hello", f.Type)
	}
	c.write(t, Frame{Type: TypeError, Error: ErrNotPaired})
	select {
	case err := <-done:
		if !errors.Is(err, ErrRejected) {
			t.Fatalf("err = %v, want ErrRejected", err)
		}
	case <-time.After(agentTestWait):
		t.Fatal("RunAgent kept running after not paired")
	}
	if n := r.accepted.Load(); n != 2 {
		t.Errorf("runtime saw %d connections, want pairing plus one hello", n)
	}
}

func TestProtocolMismatchIsTerminal(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	done := agentTestRun(t, AgentConfig{StateDir: dir})
	c := r.accept(t)
	c.read(t)
	c.write(t, Frame{Type: TypeError, Error: ErrProtocol})
	select {
	case err := <-done:
		if !errors.Is(err, ErrRejected) {
			t.Fatalf("err = %v, want ErrRejected", err)
		}
	case <-time.After(agentTestWait):
		t.Fatal("RunAgent kept running after a protocol mismatch")
	}
}

func TestReconnectsAfterDroppedConnection(t *testing.T) {
	r := fakeRuntimeStart(t)
	state := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: state, Workspaces: map[string]string{"proj": agentTestWorkspace(t)}})
	c, initial := r.welcome(t)
	if out := c.do(t, "op_1", CapList, "proj", `{"path":"."}`); out.Status != StatusOK {
		t.Fatalf("before drop: %+v", out)
	}
	_ = c.Close()

	c2, hello := r.welcome(t)
	if !slices.Equal(hello.Capabilities, initial.Capabilities) {
		t.Errorf("reconnect hello capabilities = %+v, want %+v", hello.Capabilities, initial.Capabilities)
	}
	if out := c2.do(t, "op_2", CapRead, "proj", `{"path":"notes.txt"}`); out.Status != StatusOK {
		t.Fatalf("after reconnect: %+v", out)
	}
}

func TestReconnectsAfterRuntimeRestart(t *testing.T) {
	r, c := agentTestServe(t, agentTestWorkspace(t), nil)
	if out := c.do(t, "op_1", CapList, "proj", `{"path":"."}`); out.Status != StatusOK {
		t.Fatalf("before restart: %+v", out)
	}
	r.restart(t)

	c2, _ := r.welcome(t)
	if out := c2.do(t, "op_2", CapList, "proj", `{"path":"sub"}`); out.Status != StatusOK {
		t.Fatalf("after restart: %+v", out)
	}
}

func TestKeepalive(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: dir, PingInterval: 20 * time.Millisecond})
	c, _ := r.welcome(t)

	c.write(t, Frame{Type: TypePing})
	sawPing, sawPong := false, false
	for !sawPing || !sawPong {
		f, err := c.readAny()
		if err != nil {
			t.Fatalf("read: %v (ping %v, pong %v)", err, sawPing, sawPong)
		}
		switch f.Type {
		case TypePing:
			sawPing = true
			c.write(t, Frame{Type: TypePong})
		case TypePong:
			sawPong = true
		default:
			t.Fatalf("unexpected %q frame", f.Type)
		}
	}
}

func TestCancelStopsAgentPromptly(t *testing.T) {
	r := fakeRuntimeStart(t)
	dir := agentTestPair(t, r)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- RunAgent(ctx, AgentConfig{StateDir: dir, Workspaces: map[string]string{"proj": t.TempDir()}})
	}()
	c, _ := r.welcome(t)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
	case <-time.After(agentTestWait):
		t.Fatal("RunAgent did not return after cancel")
	}
	if _, err := c.readAny(); err == nil {
		t.Error("connection still open after the agent stopped")
	}
}

// agentTestHold returns a beforeCall hook that reports each operation as it
// starts and holds it until its context ends.
func agentTestHold() (func(context.Context), <-chan struct{}, <-chan struct{}) {
	started, ended := make(chan struct{}, 16), make(chan struct{}, 16)
	return func(ctx context.Context) {
		started <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
	}, started, ended
}

func agentTestReceive(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(agentTestWait):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestCancelFrameCancelsInFlightOperation(t *testing.T) {
	hold, started, _ := agentTestHold()
	_, c := agentTestServe(t, agentTestWorkspace(t), hold)

	c.write(t, Frame{Type: TypeOp, ID: "op_1", Capability: CapRead, Workspace: "proj", Args: json.RawMessage(`{"path":"notes.txt"}`)})
	agentTestReceive(t, started, "the operation to start")
	c.write(t, Frame{Type: TypeCancel, ID: "op_1"})
	if out := c.outcome(t, "op_1"); out.Status != StatusCancelled || out.Result != nil {
		t.Fatalf("outcome = %+v, want cancelled", out)
	}
}

func TestBusyAndDuplicateOperationsFail(t *testing.T) {
	hold, started, _ := agentTestHold()
	_, c := agentTestServe(t, agentTestWorkspace(t), hold)

	ids := make([]string, agentMaxOps)
	for i := range ids {
		ids[i] = "op_" + string(rune('a'+i))
		c.write(t, Frame{Type: TypeOp, ID: ids[i], Capability: CapList, Workspace: "proj", Args: json.RawMessage(`{"path":"."}`)})
		agentTestReceive(t, started, "an operation to start")
	}
	if out := c.do(t, ids[0], CapList, "proj", `{"path":"."}`); out.Status != StatusFailed || out.Error != agentErrDuplicate {
		t.Errorf("duplicate: %+v", out)
	}
	if out := c.do(t, "op_extra", CapList, "proj", `{"path":"."}`); out.Status != StatusFailed || out.Error != agentErrBusy {
		t.Errorf("over the limit: %+v", out)
	}
	for _, id := range ids {
		c.write(t, Frame{Type: TypeCancel, ID: id})
	}
	got := map[string]string{}
	for range ids {
		out := c.read(t)
		got[out.ID] = out.Status
	}
	for _, id := range ids {
		if got[id] != StatusCancelled {
			t.Errorf("%s: %q, want cancelled", id, got[id])
		}
	}
}

func TestLostConnectionCancelsOperationsWithoutLaterOutcome(t *testing.T) {
	hold, started, ended := agentTestHold()
	r, c := agentTestServe(t, agentTestWorkspace(t), hold)

	c.write(t, Frame{Type: TypeOp, ID: "op_1", Capability: CapRead, Workspace: "proj", Args: json.RawMessage(`{"path":"notes.txt"}`)})
	agentTestReceive(t, started, "the operation to start")
	_ = c.Close()
	agentTestReceive(t, ended, "the operation to be cancelled by the lost connection")

	c2, _ := r.welcome(t)
	c2.write(t, Frame{Type: TypeOp, ID: "op_2", Capability: CapRead, Workspace: "proj", Args: json.RawMessage(`{"path":"notes.txt"}`)})
	agentTestReceive(t, started, "the second operation to start")
	c2.write(t, Frame{Type: TypeCancel, ID: "op_2"})
	if f := c2.read(t); f.ID != "op_2" {
		t.Fatalf("new connection received %q for %q, want only the outcome of op_2", f.Type, f.ID)
	}
}

func TestUnknownFrameReconnects(t *testing.T) {
	r, c := agentTestServe(t, agentTestWorkspace(t), nil)
	c.write(t, Frame{Type: "bogus"})
	for { // skip any keepalive until the agent closes the connection
		if _, err := c.readAny(); err != nil {
			break
		}
	}
	c2, _ := r.welcome(t)
	if out := c2.do(t, "op_1", CapList, "proj", `{"path":"."}`); out.Status != StatusOK {
		t.Fatalf("after reconnect: %+v", out)
	}
}
