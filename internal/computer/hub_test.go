package computer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const hubTestTimeout = 5 * time.Second

// hubTestEnv is a Hub serving on a loopback listener.
type hubTestEnv struct {
	hub  *Hub
	dir  string
	addr string
	stop func()
}

func hubTestStart(t *testing.T, dir string) *hubTestEnv {
	t.Helper()
	h, err := OpenHub(dir, nil)
	if err != nil {
		t.Fatalf("OpenHub: %v", err)
	}
	h.PingInterval = 50 * time.Millisecond
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- h.Serve(ctx, ln) }()
	env := &hubTestEnv{hub: h, dir: dir, addr: ln.Addr().String()}
	stopped := false
	env.stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("Serve returned %v after cancel, want nil", err)
			}
		case <-time.After(hubTestTimeout):
			t.Errorf("Serve did not return after cancel")
		}
	}
	t.Cleanup(env.stop)
	return env
}

func (e *hubTestEnv) token(t *testing.T, name string, grants []Grant, ttl time.Duration) PairingToken {
	t.Helper()
	s, err := e.hub.NewPairing(name, e.addr, grants, ttl)
	if err != nil {
		t.Fatalf("NewPairing: %v", err)
	}
	tok, err := ParsePairingToken(s)
	if err != nil {
		t.Fatalf("ParsePairingToken: %v", err)
	}
	if tok.Addr != e.addr || tok.Fingerprint != e.hub.Fingerprint() {
		t.Fatalf("token addr/fingerprint = %q/%q, want %q/%q", tok.Addr, tok.Fingerprint, e.addr, e.hub.Fingerprint())
	}
	return tok
}

func (e *hubTestEnv) computer(t *testing.T, id string) (ComputerInfo, bool) {
	t.Helper()
	for _, c := range e.hub.Computers() {
		if c.ID == id {
			return c, true
		}
	}
	return ComputerInfo{}, false
}

func hubTestEventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(hubTestTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func testPeerIdentity(t *testing.T) Identity {
	t.Helper()
	id, err := LoadOrCreateIdentity(t.TempDir(), "test-computer")
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	return id
}

func testPeerDial(t *testing.T, e *hubTestEnv, id Identity) *Conn {
	t.Helper()
	d := tls.Dialer{Config: ClientTLS(id, e.hub.Fingerprint())}
	c, err := d.DialContext(t.Context(), "tcp", e.addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn := NewConn(c)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// testPeerExchange sends one first frame and returns the reply.
func testPeerExchange(t *testing.T, e *hubTestEnv, id Identity, f Frame) Frame {
	t.Helper()
	c := testPeerDial(t, e, id)
	if err := c.Write(f); err != nil {
		t.Fatalf("write %s: %v", f.Type, err)
	}
	if err := c.SetReadDeadline(time.Now().Add(hubTestTimeout)); err != nil {
		t.Fatal(err)
	}
	reply, err := c.Read(MaxFrameBytes)
	if err != nil {
		t.Fatalf("read reply to %s: %v", f.Type, err)
	}
	_ = c.Close()
	return reply
}

func testPeerPair(t *testing.T, e *hubTestEnv, id Identity, tok PairingToken) Frame {
	t.Helper()
	return testPeerExchange(t, e, id, Frame{Type: TypePair, PairingID: tok.PairingID, Secret: tok.Secret})
}

func testPeerExpectRefused(t *testing.T, reply Frame) {
	t.Helper()
	if reply.Type != TypeError || reply.Error != "pairing refused" || reply.ComputerID != "" {
		t.Fatalf("reply = %+v, want generic pairing refusal", reply)
	}
}

// testPeer is a connected Computer that answers pings by itself and queues
// every other frame.
type testPeer struct {
	conn   *Conn
	frames chan Frame
	closed chan struct{}
}

func testPeerHello(t *testing.T, e *hubTestEnv, id Identity, caps []Capability) *testPeer {
	t.Helper()
	c := testPeerDial(t, e, id)
	if err := c.Write(Frame{Type: TypeHello, Protocol: ProtocolVersion, Capabilities: caps}); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	if err := c.SetReadDeadline(time.Now().Add(hubTestTimeout)); err != nil {
		t.Fatal(err)
	}
	w, err := c.Read(MaxFrameBytes)
	if err != nil || w.Type != TypeWelcome {
		t.Fatalf("hello reply = %+v, %v; want welcome", w, err)
	}
	if err := c.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	p := &testPeer{conn: c, frames: make(chan Frame, 64), closed: make(chan struct{})}
	go func() {
		defer close(p.closed)
		for {
			f, err := c.Read(MaxFrameBytes)
			if err != nil {
				return
			}
			if f.Type == TypePing {
				_ = c.Write(Frame{Type: TypePong})
				continue
			}
			p.frames <- f
		}
	}()
	return p
}

// testPeerConnect says hello and waits until the Hub lists the session.
func testPeerConnect(t *testing.T, e *hubTestEnv, id Identity, computerID string, caps []Capability) *testPeer {
	t.Helper()
	p := testPeerHello(t, e, id, caps)
	hubTestEventually(t, "computer connected", func() bool {
		c, ok := e.computer(t, computerID)
		return ok && c.Connected
	})
	return p
}

func (p *testPeer) next(t *testing.T) Frame {
	t.Helper()
	select {
	case f := <-p.frames:
		return f
	case <-p.closed:
		t.Fatalf("peer connection closed while waiting for a frame")
	case <-time.After(hubTestTimeout):
		t.Fatalf("timed out waiting for a frame")
	}
	return Frame{}
}

func (p *testPeer) send(t *testing.T, f Frame) {
	t.Helper()
	if err := p.conn.Write(f); err != nil {
		t.Fatalf("peer write %s: %v", f.Type, err)
	}
}

func (p *testPeer) waitClosed(t *testing.T) {
	t.Helper()
	select {
	case <-p.closed:
	case <-time.After(hubTestTimeout):
		t.Fatalf("peer connection was not closed")
	}
}

func hubTestCaps(names ...string) []Capability {
	var caps []Capability
	for _, n := range names {
		capName, ws, _ := strings.Cut(n, "@")
		caps = append(caps, Capability{Name: capName, Workspace: ws, ReadOnly: true})
	}
	return caps
}

var hubTestGrants = []Grant{{Workspace: "docs", Capability: CapList}, {Workspace: "docs", Capability: CapRead}}

// hubTestPaired pairs a fresh identity with the given grants.
func hubTestPaired(t *testing.T, e *hubTestEnv, grants []Grant) (Identity, string) {
	t.Helper()
	id := testPeerIdentity(t)
	reply := testPeerPair(t, e, id, e.token(t, "laptop", grants, time.Minute))
	if reply.Type != TypePaired || !strings.HasPrefix(reply.ComputerID, "cmp_") {
		t.Fatalf("pair reply = %+v, want paired", reply)
	}
	return id, reply.ComputerID
}

type hubTestResult struct {
	out      Outcome
	progress []string
}

func hubTestDo(ctx context.Context, e *hubTestEnv, req Request) <-chan hubTestResult {
	ch := make(chan hubTestResult, 1)
	go func() {
		var msgs []string
		out := e.hub.Do(ctx, req, func(m string) { msgs = append(msgs, m) })
		ch <- hubTestResult{out: out, progress: msgs}
	}()
	return ch
}

func hubTestAwait(t *testing.T, ch <-chan hubTestResult) hubTestResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(hubTestTimeout):
		t.Fatalf("Do did not return")
	}
	return hubTestResult{}
}

func hubTestReq(computerID, capability string) Request {
	return Request{Computer: computerID, Capability: capability, Workspace: "docs", Args: json.RawMessage(`{"path":"."}`)}
}

// hubTestRoundTrip performs one operation the peer answers with ok, and
// returns the op frame the peer saw.
func hubTestRoundTrip(t *testing.T, e *hubTestEnv, p *testPeer, req Request) Frame {
	t.Helper()
	ch := hubTestDo(t.Context(), e, req)
	op := p.next(t)
	if op.Type != TypeOp {
		t.Fatalf("peer got %+v, want op", op)
	}
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusOK, Result: json.RawMessage(`{"n":1}`)})
	if r := hubTestAwait(t, ch); r.out.Status != StatusOK || r.out.OperationID != op.ID {
		t.Fatalf("outcome = %+v, want ok for %s", r.out, op.ID)
	}
	return op
}

func TestHubPairsAndListsConnectedComputer(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)

	c, ok := e.computer(t, cid)
	if !ok {
		t.Fatalf("paired computer %s not listed", cid)
	}
	if c.Name != "laptop" || c.Fingerprint != id.Fingerprint || len(c.Grants) != 2 || c.Connected || len(c.Capabilities) != 0 {
		t.Fatalf("after pairing: %+v", c)
	}

	caps := hubTestCaps("fs.list@docs", "fs.read@docs")
	testPeerConnect(t, e, id, cid, caps)
	c, _ = e.computer(t, cid)
	if !c.Connected || len(c.Capabilities) != 2 || c.Capabilities[0] != caps[0] || c.Capabilities[1] != caps[1] {
		t.Fatalf("after hello: %+v", c)
	}
}

func TestHubComputersSortedByName(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	for _, name := range []string{"zeta", "alpha", "mid"} {
		reply := testPeerPair(t, e, testPeerIdentity(t), e.token(t, name, nil, time.Minute))
		if reply.Type != TypePaired {
			t.Fatalf("pair %s: %+v", name, reply)
		}
	}
	var names []string
	for _, c := range e.hub.Computers() {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "alpha,mid,zeta" {
		t.Fatalf("names = %v, want sorted", names)
	}
}

func TestHubRefusesInvalidPairingRequests(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	if _, err := e.hub.NewPairing("x", e.addr, []Grant{{Workspace: "docs", Capability: "shell"}}, 0); err == nil {
		t.Fatalf("NewPairing accepted a shell grant")
	}
	if _, err := e.hub.NewPairing("", e.addr, nil, 0); err == nil {
		t.Fatalf("NewPairing accepted an empty name")
	}
}

func TestHubWrongSecretConsumesPairing(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	tok := e.token(t, "laptop", hubTestGrants, time.Minute)
	id := testPeerIdentity(t)

	wrong := tok
	wrong.Secret = NewSecret()
	testPeerExpectRefused(t, testPeerPair(t, e, id, wrong))
	testPeerExpectRefused(t, testPeerPair(t, e, id, tok))
	if n := len(e.hub.Computers()); n != 0 {
		t.Fatalf("%d computers registered, want 0", n)
	}
}

func TestHubRefusesReusedToken(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	tok := e.token(t, "laptop", hubTestGrants, time.Minute)
	if reply := testPeerPair(t, e, testPeerIdentity(t), tok); reply.Type != TypePaired {
		t.Fatalf("first use: %+v", reply)
	}
	testPeerExpectRefused(t, testPeerPair(t, e, testPeerIdentity(t), tok))
	if n := len(e.hub.Computers()); n != 1 {
		t.Fatalf("%d computers registered, want 1", n)
	}
}

func TestHubRefusesExpiredToken(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	tok := e.token(t, "laptop", hubTestGrants, time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	testPeerExpectRefused(t, testPeerPair(t, e, testPeerIdentity(t), tok))
	if n := len(e.hub.Computers()); n != 0 {
		t.Fatalf("%d computers registered, want 0", n)
	}
}

func TestHubRefusesUnknownPairingID(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	tok := e.token(t, "laptop", hubTestGrants, time.Minute)
	tok.PairingID = NewID("pair_")
	testPeerExpectRefused(t, testPeerPair(t, e, testPeerIdentity(t), tok))
}

func TestHubRefusesPairingAnAlreadyPairedIdentity(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, _ := hubTestPaired(t, e, hubTestGrants)
	testPeerExpectRefused(t, testPeerPair(t, e, id, e.token(t, "again", nil, time.Minute)))
	if n := len(e.hub.Computers()); n != 1 {
		t.Fatalf("%d computers registered, want 1", n)
	}
}

func TestHubRefusesHelloFromUnpairedIdentity(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	reply := testPeerExchange(t, e, testPeerIdentity(t), Frame{Type: TypeHello, Protocol: ProtocolVersion, Capabilities: hubTestCaps("fs.list@docs")})
	if reply.Type != TypeError || reply.Error != ErrNotPaired {
		t.Fatalf("reply = %+v, want %q", reply, ErrNotPaired)
	}
}

func TestHubRefusesProtocolMismatch(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	reply := testPeerExchange(t, e, id, Frame{Type: TypeHello, Protocol: ProtocolVersion + 1})
	if reply.Type != TypeError || reply.Error == "" {
		t.Fatalf("reply = %+v, want error", reply)
	}
	if c, _ := e.computer(t, cid); c.Connected {
		t.Fatalf("computer connected despite protocol mismatch")
	}
}

// testPeerExpectEOF asserts the Hub closes the connection without a frame.
func testPeerExpectEOF(t *testing.T, c net.Conn) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(hubTestTimeout)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	for {
		_, err := c.Read(buf)
		if err == nil {
			continue // TLS alerts or partial records may arrive before the close
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("connection still open")
		}
		return
	}
}

func TestHubClosesPlainTCPGarbage(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	var d net.Dialer
	c, err := d.DialContext(t.Context(), "tcp", e.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("{\"type\":\"hello\",\"protocol\":1}\nGET / HTTP/1.1\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	testPeerExpectEOF(t, c)
	if n := len(e.hub.Computers()); n != 0 {
		t.Fatalf("%d computers registered, want 0", n)
	}
}

func TestHubClosesOversizedFirstFrame(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	tok := e.token(t, "laptop", hubTestGrants, time.Minute)
	id := testPeerIdentity(t)
	c := testPeerDial(t, e, id)
	big := Frame{Type: TypePair, PairingID: tok.PairingID, Secret: tok.Secret, Message: strings.Repeat("x", PreAuthFrameBytes)}
	if err := c.Write(big); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := c.SetReadDeadline(time.Now().Add(hubTestTimeout)); err != nil {
		t.Fatal(err)
	}
	if f, err := c.Read(MaxFrameBytes); err == nil {
		t.Fatalf("got frame %+v, want the connection closed", f)
	}
	if n := len(e.hub.Computers()); n != 0 {
		t.Fatalf("%d computers registered, want 0", n)
	}
}

func TestHubClosesUnexpectedFirstFrame(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	c := testPeerDial(t, e, id)
	if err := c.Write(Frame{Type: TypeOutcome, ID: "op_x", Status: StatusOK}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetReadDeadline(time.Now().Add(hubTestTimeout)); err != nil {
		t.Fatal(err)
	}
	if f, err := c.Read(MaxFrameBytes); err == nil {
		t.Fatalf("got frame %+v, want the connection closed", f)
	}
	if ci, _ := e.computer(t, cid); ci.Connected {
		t.Fatalf("computer connected without hello")
	}
}

func TestHubSilentConnectionDoesNotBlockOthers(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	var d net.Dialer
	silent, err := d.DialContext(t.Context(), "tcp", e.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	testPeerDial(t, e, testPeerIdentity(t)) // handshake done, no frame

	start := time.Now()
	id, cid := hubTestPaired(t, e, hubTestGrants)
	testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))
	if elapsed := time.Since(start); elapsed >= PreAuthTimeout/2 {
		t.Fatalf("pairing took %v behind silent connections", elapsed)
	}
}

func TestHubDoPassesResultAndProgress(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs", "fs.read@docs"))

	req := hubTestReq(cid, CapRead)
	ch := hubTestDo(t.Context(), e, req)
	op := p.next(t)
	if op.Type != TypeOp || !strings.HasPrefix(op.ID, "op_") || op.Capability != CapRead || op.Workspace != "docs" || string(op.Args) != string(req.Args) {
		t.Fatalf("peer got %+v", op)
	}
	p.send(t, Frame{Type: TypeProgress, ID: op.ID, Message: "reading"})
	p.send(t, Frame{Type: TypeProgress, ID: "op_unknown", Message: "ignored"})
	p.send(t, Frame{Type: TypeOutcome, ID: "op_unknown", Status: StatusFailed})
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusOK, Result: json.RawMessage(`{"content":"hi"}`)})

	r := hubTestAwait(t, ch)
	want := Outcome{OperationID: op.ID, Computer: cid, Capability: CapRead, Workspace: "docs", Status: StatusOK, Result: json.RawMessage(`{"content":"hi"}`)}
	if r.out.OperationID != want.OperationID || r.out.Computer != want.Computer || r.out.Capability != want.Capability ||
		r.out.Workspace != want.Workspace || r.out.Status != want.Status || string(r.out.Result) != string(want.Result) || r.out.Error != "" {
		t.Fatalf("outcome = %+v, want %+v", r.out, want)
	}
	if len(r.progress) != 1 || r.progress[0] != "reading" {
		t.Fatalf("progress = %v, want [reading]", r.progress)
	}
}

func TestHubDoPassesFailureAndSanitizesStatus(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))

	ch := hubTestDo(t.Context(), e, hubTestReq(cid, CapList))
	op := p.next(t)
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed, Error: "path escapes workspace"})
	if r := hubTestAwait(t, ch); r.out.Status != StatusFailed || r.out.Error != "path escapes workspace" {
		t.Fatalf("outcome = %+v, want failed with the computer's error", r.out)
	}

	ch = hubTestDo(t.Context(), e, hubTestReq(cid, CapList))
	op = p.next(t)
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusDenied, Error: "pretend"})
	if r := hubTestAwait(t, ch); r.out.Status != StatusFailed || r.out.Error == "pretend" {
		t.Fatalf("outcome = %+v, want failed with a fixed error", r.out)
	}
}

func TestHubDeniesWithoutSending(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, []Grant{{Workspace: "docs", Capability: CapList}, {Workspace: "docs", Capability: CapRead}})
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs", "fs.list@other", "fs.read@other"))

	denied := []Request{
		{Computer: cid, Capability: CapList, Workspace: "other"},          // advertised, not granted
		{Computer: cid, Capability: CapRead, Workspace: "other"},          // advertised, not granted
		{Computer: cid, Capability: CapRead, Workspace: "docs"},           // granted, not advertised
		{Computer: cid, Capability: "shell", Workspace: "docs"},           // never granted
		{Computer: "cmp_unknown", Capability: CapList, Workspace: "docs"}, // unknown computer
		{Computer: cid, Capability: CapList, Workspace: "Docs"},           // grants match exactly
		{Computer: cid, Capability: CapList, Workspace: "docs"},           // allowed, sent below
	}
	for _, req := range denied[:len(denied)-1] {
		// Bounded so a regression that sends the op fails instead of hanging.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		out := e.hub.Do(ctx, req, nil)
		cancel()
		if out.Status != StatusDenied || out.Error == "" || out.OperationID == "" {
			t.Fatalf("Do(%+v) = %+v, want denied", req, out)
		}
	}
	// The first frame the peer receives is the allowed operation: nothing
	// was sent for the denied ones.
	op := hubTestRoundTrip(t, e, p, denied[len(denied)-1])
	if op.Capability != CapList || op.Workspace != "docs" {
		t.Fatalf("first op = %+v, want the granted fs.list", op)
	}
}

func TestHubDisconnectedWithoutWaiting(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	_, cid := hubTestPaired(t, e, hubTestGrants)
	out := e.hub.Do(t.Context(), hubTestReq(cid, CapList), nil)
	if out.Status != StatusDisconnected {
		t.Fatalf("outcome = %+v, want disconnected", out)
	}
	start := time.Now()
	r := e.hub.Do(t.Context(), Request{Computer: cid, Capability: CapList, Workspace: "docs", Wait: 30 * time.Millisecond}, nil)
	if r.Status != StatusDisconnected || time.Since(start) < 30*time.Millisecond {
		t.Fatalf("outcome after bounded wait = %+v, want disconnected", r)
	}
}

func TestHubWaitCancelled(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	_, cid := hubTestPaired(t, e, hubTestGrants)
	ctx, cancel := context.WithCancel(t.Context())
	req := hubTestReq(cid, CapList)
	req.Wait = time.Minute
	ch := hubTestDo(ctx, e, req)
	cancel()
	if r := hubTestAwait(t, ch); r.out.Status != StatusCancelled {
		t.Fatalf("outcome = %+v, want cancelled", r.out)
	}
}

func TestHubWaitsForComputerToConnect(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	req := hubTestReq(cid, CapList)
	req.Wait = hubTestTimeout
	ch := hubTestDo(t.Context(), e, req)

	p := testPeerHello(t, e, id, hubTestCaps("fs.list@docs"))
	op := p.next(t)
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusOK, Result: json.RawMessage(`[]`)})
	if r := hubTestAwait(t, ch); r.out.Status != StatusOK {
		t.Fatalf("outcome = %+v, want ok", r.out)
	}
}

func TestHubInterruptedIsNotReplayed(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	caps := hubTestCaps("fs.list@docs")
	p := testPeerConnect(t, e, id, cid, caps)

	ch := hubTestDo(t.Context(), e, hubTestReq(cid, CapList))
	first := p.next(t)
	_ = p.conn.Close()
	r := hubTestAwait(t, ch)
	if r.out.Status != StatusInterrupted || !strings.Contains(r.out.Error, "not replayed") {
		t.Fatalf("outcome = %+v, want interrupted", r.out)
	}
	hubTestEventually(t, "computer disconnected", func() bool {
		c, _ := e.computer(t, cid)
		return !c.Connected
	})

	p2 := testPeerConnect(t, e, id, cid, caps)
	second := hubTestRoundTrip(t, e, p2, hubTestReq(cid, CapList))
	if second.ID == first.ID {
		t.Fatalf("operation %s was replayed after reconnect", first.ID)
	}
}

func TestHubCancelTellsComputerAndDropsLateOutcome(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))

	ctx, cancel := context.WithCancel(t.Context())
	ch := hubTestDo(ctx, e, hubTestReq(cid, CapList))
	op := p.next(t)
	cancel()
	if r := hubTestAwait(t, ch); r.out.Status != StatusCancelled || r.out.OperationID != op.ID {
		t.Fatalf("outcome = %+v, want cancelled", r.out)
	}
	if f := p.next(t); f.Type != TypeCancel || f.ID != op.ID {
		t.Fatalf("peer got %+v, want cancel for %s", f, op.ID)
	}
	// A late outcome is dropped and the session keeps working.
	p.send(t, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusOK})
	hubTestRoundTrip(t, e, p, hubTestReq(cid, CapList))
}

func TestHubNewerSessionReplacesOlder(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	old := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))

	ch := hubTestDo(t.Context(), e, hubTestReq(cid, CapList))
	old.next(t)
	newer := testPeerHello(t, e, id, hubTestCaps("fs.list@docs", "fs.read@docs"))
	old.waitClosed(t)
	if r := hubTestAwait(t, ch); r.out.Status != StatusInterrupted {
		t.Fatalf("in-flight outcome = %+v, want interrupted", r.out)
	}
	c, _ := e.computer(t, cid)
	if !c.Connected || len(c.Capabilities) != 2 {
		t.Fatalf("after replacement: %+v", c)
	}
	hubTestRoundTrip(t, e, newer, hubTestReq(cid, CapRead))
}

func TestHubClosesSessionThatStopsAnswering(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	c := testPeerDial(t, e, id)
	if err := c.Write(Frame{Type: TypeHello, Protocol: ProtocolVersion}); err != nil {
		t.Fatal(err)
	}
	// Never read or answer pings: the Hub must time the session out.
	hubTestEventually(t, "silent session closed", func() bool {
		ci, _ := e.computer(t, cid)
		return !ci.Connected
	})
}

func TestHubAnswersPingAndKeepsActiveSession(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))
	p.send(t, Frame{Type: TypePing})
	if f := p.next(t); f.Type != TypePong {
		t.Fatalf("peer got %+v, want pong", f)
	}
	// Outlive several read deadlines while answering pings.
	time.Sleep(4 * e.hub.PingInterval)
	hubTestRoundTrip(t, e, p, hubTestReq(cid, CapList))
}

func TestHubRevokeDisconnectsAndRefuses(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e, hubTestGrants)
	p := testPeerConnect(t, e, id, cid, hubTestCaps("fs.list@docs"))

	ch := hubTestDo(t.Context(), e, hubTestReq(cid, CapList))
	p.next(t)
	if err := e.hub.Revoke(cid); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	p.waitClosed(t)
	if r := hubTestAwait(t, ch); r.out.Status != StatusInterrupted {
		t.Fatalf("in-flight outcome = %+v, want interrupted", r.out)
	}
	if n := len(e.hub.Computers()); n != 0 {
		t.Fatalf("%d computers listed after revoke, want 0", n)
	}
	reply := testPeerExchange(t, e, id, Frame{Type: TypeHello, Protocol: ProtocolVersion})
	if reply.Type != TypeError || reply.Error != ErrNotPaired {
		t.Fatalf("reconnect reply = %+v, want %q", reply, ErrNotPaired)
	}
	if out := e.hub.Do(t.Context(), hubTestReq(cid, CapList), nil); out.Status != StatusDenied {
		t.Fatalf("Do after revoke = %+v, want denied", out)
	}
	if err := e.hub.Revoke(cid); err == nil {
		t.Fatalf("Revoke of an unknown computer succeeded")
	}

	reopened, err := OpenHub(e.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(reopened.Computers()); n != 0 {
		t.Fatalf("revoked computer restored after reopen")
	}
}

func TestHubReopenKeepsComputersAndIdentity(t *testing.T) {
	dir := t.TempDir()
	e := hubTestStart(t, dir)
	id, cid := hubTestPaired(t, e, hubTestGrants)
	pending := e.token(t, "pending", nil, time.Minute)
	fp := e.hub.Fingerprint()
	e.stop()

	e2 := hubTestStart(t, dir)
	if e2.hub.Fingerprint() != fp {
		t.Fatalf("fingerprint changed across reopen")
	}
	c, ok := e2.computer(t, cid)
	if !ok || c.Name != "laptop" || c.Fingerprint != id.Fingerprint || len(c.Grants) != 2 || c.Grants[0] != hubTestGrants[0] || c.Grants[1] != hubTestGrants[1] {
		t.Fatalf("after reopen: %+v (found %v)", c, ok)
	}
	p := testPeerConnect(t, e2, id, cid, hubTestCaps("fs.list@docs"))
	hubTestRoundTrip(t, e2, p, hubTestReq(cid, CapList))

	// Pending pairings do not survive a restart.
	testPeerExpectRefused(t, testPeerPair(t, e2, testPeerIdentity(t), pending))
}

func TestHubStateIsOwnerOnlyAndHoldsNoSecrets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	e := hubTestStart(t, dir)
	hubTestPaired(t, e, hubTestGrants)
	pending := e.token(t, "pending", nil, time.Minute)

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("state dir mode %v, want 0700", info.Mode().Perm())
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ent := range entries {
		fi, err := root.Stat(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v, want 0600", ent.Name(), fi.Mode().Perm())
		}
		raw, err := root.ReadFile(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), pending.Secret) || strings.Contains(string(raw), pending.PairingID) {
			t.Fatalf("%s contains pairing material", ent.Name())
		}
		found = found || ent.Name() == "computers.json"
	}
	if !found {
		t.Fatalf("computers.json not written; entries: %v", entries)
	}
}
