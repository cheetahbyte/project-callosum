package computer

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

const (
	hubStateFile       = "computers.json"
	hubIdentityName    = "callosum-runtime"
	hubDefaultPing     = 15 * time.Second
	hubDefaultTTL      = 10 * time.Minute
	hubProgressBuffer  = 16
	hubErrPairing      = "pairing refused"
	hubErrNoCapability = "unknown computer or capability; nothing was sent"
	hubErrNotAdvert    = "the computer does not currently offer this capability on this workspace"
	hubErrDisconnected = "the computer is not connected; nothing was sent"
	hubErrInterrupted  = "the connection to the computer was lost after the operation was sent; its effect is unknown and it was not replayed"
	hubErrBadStatus    = "the computer reported an invalid status"
	hubErrFailed       = "the computer failed the operation"
	hubErrCancelled    = "the operation was cancelled"
	hubErrTooLarge     = "the operation arguments are too large; nothing was sent"
)

// ComputerInfo describes a paired Computer.
//
//nolint:revive // exported: the name is fixed by the task contract; a bare Info would not say what it describes.
type ComputerInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Connected   bool   `json:"connected"`
	// Capabilities are those advertised by the current connection; empty
	// when disconnected.
	Capabilities []Capability `json:"capabilities"`
}

// Request asks a Computer to perform one operation.
type Request struct {
	Computer   string // computer ID
	Capability string
	Workspace  string
	Args       json.RawMessage
	// OperationID names the operation so a caller can trace its outcome;
	// empty generates one. It must be unique among operations.
	OperationID string
	// Wait bounds how long to wait for a disconnected Computer to connect;
	// zero does not wait.
	Wait time.Duration
}

// Outcome is how an operation settled. Status is one of the Status constants.
type Outcome struct {
	OperationID string          `json:"operation_id"`
	Computer    string          `json:"computer"`
	Capability  string          `json:"capability"`
	Workspace   string          `json:"workspace"`
	Status      string          `json:"status"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       string          `json:"error,omitempty"`
}

// Hub is the Runtime side: it pairs Computers, accepts their outbound
// connections and dispatches operations the Computer advertises to them.
type Hub struct {
	// PingInterval is the keepalive period; a session silent for three
	// intervals is closed. Zero means 15 seconds. Set it before Serve.
	PingInterval time.Duration

	id  Identity
	dir string
	log *slog.Logger

	mu        sync.Mutex
	computers map[string]*hubComputer // by ID
	pairings  map[string]hubPairing   // by pairing ID; memory only
	sessions  map[string]*hubSession  // by computer ID
	changed   chan struct{}           // closed and replaced when a session attaches
}

type hubComputer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

type hubStateDoc struct {
	Computers []hubComputer `json:"computers"`
}

type hubPairing struct {
	name       string
	secretHash string // hex SHA-256 of the secret; the secret is not kept
	expires    time.Time
}

// OpenHub loads or creates the Runtime identity and paired Computers in
// stateDir. A nil log discards diagnostics.
func OpenHub(stateDir string, log *slog.Logger) (*Hub, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	id, err := LoadOrCreateIdentity(stateDir, hubIdentityName)
	if err != nil {
		return nil, err
	}
	h := &Hub{
		id:        id,
		dir:       stateDir,
		log:       log,
		computers: map[string]*hubComputer{},
		pairings:  map[string]hubPairing{},
		sessions:  map[string]*hubSession{},
		changed:   make(chan struct{}),
	}
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		return nil, fmt.Errorf("computer: open state: %w", err)
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(hubStateFile)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, fmt.Errorf("computer: load computers: %w", err)
	}
	var doc hubStateDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("computer: load computers: %w", err)
	}
	for _, c := range doc.Computers {
		h.computers[c.ID] = &c
	}
	return h, nil
}

// Fingerprint is the Runtime's public key fingerprint.
func (h *Hub) Fingerprint() string { return h.id.Fingerprint }

// persistLocked writes the paired Computers atomically. h.mu must be held.
func (h *Hub) persistLocked() error {
	doc := hubStateDoc{Computers: make([]hubComputer, 0, len(h.computers))}
	for _, c := range h.computers {
		doc.Computers = append(doc.Computers, *c)
	}
	slices.SortFunc(doc.Computers, func(a, b hubComputer) int { return strings.Compare(a.ID, b.ID) })
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return hubWriteFile(filepath.Join(h.dir, hubStateFile), b)
}

// hubWriteFile replaces path with data through a temporary file and rename,
// readable by the owner only.
func hubWriteFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".computers-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// NewPairing creates a single-use pairing for a Computer called name with
// no Workspace policy of its own, returning the token for the Computer operator. addr is
// the address the Computer should dial; ttl <= 0 means 10 minutes.
func (h *Hub) NewPairing(name, addr string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("computer: pairing needs a computer name")
	}
	if strings.TrimSpace(addr) == "" {
		return "", errors.New("computer: pairing needs the address the computer dials")
	}
	if ttl <= 0 {
		ttl = hubDefaultTTL
	}
	tok := PairingToken{Addr: addr, Fingerprint: h.id.Fingerprint, PairingID: NewID("pair_"), Secret: NewSecret()}
	now := time.Now()
	h.mu.Lock()
	for pid, p := range h.pairings {
		if now.After(p.expires) {
			delete(h.pairings, pid)
		}
	}
	h.pairings[tok.PairingID] = hubPairing{
		name:       name,
		secretHash: hubHashSecret(tok.Secret),
		expires:    now.Add(ttl),
	}
	h.mu.Unlock()
	h.log.Info("pairing created", "expires_in", ttl.String())
	return tok.Encode(), nil
}

func hubHashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Computers lists paired Computers sorted by name, then ID.
func (h *Hub) Computers() []ComputerInfo {
	h.mu.Lock()
	out := make([]ComputerInfo, 0, len(h.computers))
	for _, c := range h.computers {
		info := ComputerInfo{
			ID:           c.ID,
			Name:         c.Name,
			Fingerprint:  c.Fingerprint,
			Capabilities: []Capability{},
		}
		if s := h.sessions[c.ID]; s != nil {
			info.Connected = true
			info.Capabilities = slices.Clone(s.caps)
		}
		out = append(out, info)
	}
	h.mu.Unlock()
	slices.SortFunc(out, func(a, b ComputerInfo) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Revoke unpairs a Computer: it is forgotten, its connection is closed, its
// in-flight operations settle as interrupted and its identity is refused.
func (h *Hub) Revoke(id string) error {
	h.mu.Lock()
	c, ok := h.computers[id]
	if !ok {
		h.mu.Unlock()
		return fmt.Errorf("computer: unknown computer %q", id)
	}
	delete(h.computers, id)
	if err := h.persistLocked(); err != nil {
		h.computers[id] = c
		h.mu.Unlock()
		return fmt.Errorf("computer: save computers: %w", err)
	}
	s := h.sessions[id]
	delete(h.sessions, id)
	h.mu.Unlock()
	if s != nil {
		s.close()
	}
	h.log.Info("computer revoked", "computer", id)
	return nil
}

// Serve accepts Computer connections on ln, a plain TCP listener the Hub
// wraps in TLS. After ctx is cancelled it closes the listener and every
// connection, waits for its goroutines and returns nil.
func (h *Hub) Serve(ctx context.Context, ln net.Listener) error {
	ping := h.PingInterval
	if ping <= 0 {
		ping = hubDefaultPing
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	defer func() { _ = ln.Close() }()
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		wg.Go(func() { h.serveConn(ctx, raw, ping) })
	}
}

// serveConn authenticates one connection and, for a hello, runs its session.
func (h *Hub) serveConn(ctx context.Context, raw net.Conn, ping time.Duration) {
	defer func() { _ = raw.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()

	conn, first, fp, err := h.preAuth(ctx, raw)
	if err != nil {
		return
	}
	switch first.Type {
	case TypePair:
		h.handlePair(conn, first, fp)
	case TypeHello:
		h.handleHello(conn, first, fp, ping)
	default:
		// Anything else grants nothing; close without a reply.
	}
}

// preAuth runs the TLS handshake and reads the first frame under one small
// deadline and size bound.
func (h *Hub) preAuth(ctx context.Context, raw net.Conn) (*Conn, Frame, string, error) {
	if err := raw.SetDeadline(time.Now().Add(PreAuthTimeout)); err != nil {
		return nil, Frame{}, "", err
	}
	tc := tls.Server(raw, ServerTLS(h.id))
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, Frame{}, "", err
	}
	fp, err := PeerFingerprint(tc.ConnectionState())
	if err != nil {
		return nil, Frame{}, "", err
	}
	conn := NewConn(tc)
	first, err := conn.Read(PreAuthFrameBytes)
	if err != nil {
		return nil, Frame{}, "", err
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return nil, Frame{}, "", err
	}
	return conn, first, fp, nil
}

func (h *Hub) handlePair(conn *Conn, f Frame, fp string) {
	id, ok := h.redeemPairing(f, fp)
	if !ok {
		h.log.Warn("pairing refused")
		_ = conn.Write(Frame{Type: TypeError, Error: hubErrPairing})
		return
	}
	h.log.Info("computer paired", "computer", id)
	_ = conn.Write(Frame{Type: TypePaired, ComputerID: id})
}

// redeemPairing consumes the pairing on the first attempt and registers the
// presenting identity if the secret matches.
func (h *Hub) redeemPairing(f Frame, fp string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.pairings[f.PairingID]
	delete(h.pairings, f.PairingID)
	if !ok || time.Now().After(p.expires) || !SameSecret(hubHashSecret(f.Secret), p.secretHash) {
		return "", false
	}
	if h.byFingerprintLocked(fp) != nil {
		return "", false
	}
	c := &hubComputer{ID: NewID("cmp_"), Name: p.name, Fingerprint: fp}
	h.computers[c.ID] = c
	if err := h.persistLocked(); err != nil {
		delete(h.computers, c.ID)
		h.log.Error("save computers failed", "computer", c.ID, "err", err)
		return "", false
	}
	return c.ID, true
}

func (h *Hub) byFingerprintLocked(fp string) *hubComputer {
	for _, c := range h.computers {
		if SameSecret(c.Fingerprint, fp) {
			return c
		}
	}
	return nil
}

func (h *Hub) handleHello(conn *Conn, f Frame, fp string, ping time.Duration) {
	h.mu.Lock()
	c := h.byFingerprintLocked(fp)
	var id string
	if c != nil {
		id = c.ID
	}
	h.mu.Unlock()
	if c == nil {
		h.log.Warn("hello from an unpaired identity refused")
		_ = conn.Write(Frame{Type: TypeError, Error: ErrNotPaired})
		return
	}
	if f.Protocol != ProtocolVersion {
		h.log.Warn("hello with unsupported protocol refused", "computer", id)
		_ = conn.Write(Frame{Type: TypeError, Error: ErrProtocol})
		return
	}
	if err := conn.Write(Frame{Type: TypeWelcome, ComputerID: id}); err != nil {
		return
	}
	s := &hubSession{
		hub:        h,
		computerID: id,
		conn:       conn,
		caps:       slices.Clone(f.Capabilities),
		ops:        map[string]*hubOp{},
		done:       make(chan struct{}),
	}
	if !h.attach(s) {
		_ = conn.Write(Frame{Type: TypeError, Error: ErrNotPaired})
		return
	}
	h.log.Info("computer connected", "computer", id)
	s.run(ping)
	h.log.Info("computer disconnected", "computer", id)
}

// attach makes s its Computer's session, closing any older one. It fails if
// the Computer was revoked meanwhile.
func (h *Hub) attach(s *hubSession) bool {
	h.mu.Lock()
	if _, ok := h.computers[s.computerID]; !ok {
		h.mu.Unlock()
		return false
	}
	old := h.sessions[s.computerID]
	h.sessions[s.computerID] = s
	close(h.changed)
	h.changed = make(chan struct{})
	h.mu.Unlock()
	if old != nil {
		h.log.Info("older connection replaced", "computer", s.computerID)
		old.close()
	}
	return true
}

func (h *Hub) detach(s *hubSession) {
	h.mu.Lock()
	if h.sessions[s.computerID] == s {
		delete(h.sessions, s.computerID)
	}
	h.mu.Unlock()
}

// hubSession is one authenticated connection from a Computer.
type hubSession struct {
	hub        *Hub
	computerID string
	conn       *Conn
	caps       []Capability // immutable after creation

	mu     sync.Mutex
	ops    map[string]*hubOp
	closed bool

	done      chan struct{}
	closeOnce sync.Once
}

type hubOp struct {
	progress chan string
	outcome  chan Frame // buffered 1; receives at most one frame
}

func (s *hubSession) close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.done)
		_ = s.conn.Close()
		s.hub.detach(s)
	})
}

// run serves the session until the connection ends.
func (s *hubSession) run(ping time.Duration) {
	var wg sync.WaitGroup
	wg.Go(func() { s.pingLoop(ping) })
	s.readLoop(3 * ping)
	s.close()
	wg.Wait()
}

func (s *hubSession) pingLoop(ping time.Duration) {
	t := time.NewTicker(ping)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if err := s.conn.Write(Frame{Type: TypePing}); err != nil {
				s.close()
				return
			}
		}
	}
}

func (s *hubSession) readLoop(idle time.Duration) {
	for {
		if err := s.conn.SetReadDeadline(time.Now().Add(idle)); err != nil {
			return
		}
		f, err := s.conn.Read(MaxFrameBytes)
		if err != nil {
			return
		}
		switch f.Type {
		case TypeOutcome:
			s.mu.Lock()
			op := s.ops[f.ID]
			delete(s.ops, f.ID)
			s.mu.Unlock()
			if op != nil {
				op.outcome <- f
			}
		case TypeProgress:
			s.mu.Lock()
			op := s.ops[f.ID]
			s.mu.Unlock()
			if op != nil {
				select {
				case op.progress <- f.Message:
				default: // a slow requester loses progress, never blocks the session
				}
			}
		case TypePing:
			if err := s.conn.Write(Frame{Type: TypePong}); err != nil {
				return
			}
		case TypePong:
		default:
			return
		}
	}
}

func (s *hubSession) advertises(capability, workspace string) bool {
	return slices.ContainsFunc(s.caps, func(c Capability) bool {
		return c.Name == capability && c.Workspace == workspace && (!requiresConfirmation(capability) || !c.ReadOnly)
	})
}

// addOp registers an operation, failing if the session already ended.
func (s *hubSession) addOp(id string) (*hubOp, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	op := &hubOp{progress: make(chan string, hubProgressBuffer), outcome: make(chan Frame, 1)}
	s.ops[id] = op
	return op, true
}

func (s *hubSession) removeOp(id string) {
	s.mu.Lock()
	delete(s.ops, id)
	s.mu.Unlock()
}

// Do performs one operation on the requested Computer and reports how it
// settled. It never replays an operation or uses another Computer. progress
// may be nil.
func (h *Hub) Do(ctx context.Context, req Request, progress func(string)) Outcome {
	out := Outcome{
		OperationID: cmp.Or(req.OperationID, NewID("op_")),
		Computer:    req.Computer,
		Capability:  req.Capability,
		Workspace:   req.Workspace,
	}
	if !h.dispatchable(req) {
		return h.settle(out, StatusDenied, hubErrNoCapability)
	}
	s, status := h.awaitSession(ctx, req.Computer, req.Wait)
	if s == nil {
		if status == StatusCancelled {
			return h.settle(out, status, hubErrCancelled)
		}
		return h.settle(out, status, hubErrDisconnected)
	}
	if !s.advertises(req.Capability, req.Workspace) {
		return h.settle(out, StatusDenied, hubErrNotAdvert)
	}
	op, ok := s.addOp(out.OperationID)
	if !ok {
		return h.settle(out, StatusDisconnected, hubErrDisconnected)
	}
	defer s.removeOp(out.OperationID)
	err := s.conn.Write(Frame{
		Type:       TypeOp,
		ID:         out.OperationID,
		Capability: req.Capability,
		Workspace:  req.Workspace,
		Args:       req.Args,
	})
	if errors.Is(err, ErrFrameTooLarge) {
		return h.settle(out, StatusFailed, hubErrTooLarge)
	}
	if err != nil {
		s.close()
		return h.settle(out, StatusInterrupted, hubErrInterrupted)
	}
	h.log.Info("operation sent", "computer", out.Computer, "operation", out.OperationID,
		"capability", out.Capability, "workspace", out.Workspace)
	return h.awaitOutcome(ctx, s, op, out, progress)
}

// dispatchable reports whether req names a paired Computer and one of the
// protocol's Capabilities. Which Workspaces and Capabilities a
// Computer provides is decided by its operator and learned from what it
// advertises; the Runtime keeps no second policy (ADR 0011).
func (h *Hub) dispatchable(req Request) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.computers[req.Computer] != nil && (req.Capability == CapList || req.Capability == CapRead || req.Capability == CapEdit || req.Capability == CapShell || req.Capability == CapTransfer || req.Capability == CapFile ||
		(req.Capability == CapDesktop && req.Workspace == desktop.Workspace))
}

// awaitSession returns the Computer's session, waiting up to wait for one.
// Without a session it reports disconnected, or cancelled if ctx ended.
func (h *Hub) awaitSession(ctx context.Context, id string, wait time.Duration) (*hubSession, string) {
	var expired <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		expired = t.C
	}
	for {
		if ctx.Err() != nil {
			return nil, StatusCancelled
		}
		h.mu.Lock()
		s, changed := h.sessions[id], h.changed
		h.mu.Unlock()
		if s != nil {
			return s, ""
		}
		if expired == nil {
			return nil, StatusDisconnected
		}
		select {
		case <-changed:
		case <-expired:
			return nil, StatusDisconnected
		case <-ctx.Done():
			return nil, StatusCancelled
		}
	}
}

func (h *Hub) awaitOutcome(ctx context.Context, s *hubSession, op *hubOp, out Outcome, progress func(string)) Outcome {
	report := func(msg string) {
		if progress != nil {
			progress(msg)
		}
	}
	for {
		select {
		case msg := <-op.progress:
			report(msg)
		case f := <-op.outcome:
			hubDrainProgress(op, report)
			return h.finish(out, f)
		case <-s.done:
			// The read loop delivers an outcome before the session ends.
			select {
			case f := <-op.outcome:
				hubDrainProgress(op, report)
				return h.finish(out, f)
			default:
			}
			return h.settle(out, StatusInterrupted, hubErrInterrupted)
		case <-ctx.Done():
			s.removeOp(out.OperationID)
			// Send the cancel without holding up the requester; Write is
			// bounded by WriteTimeout.
			go func() { _ = s.conn.Write(Frame{Type: TypeCancel, ID: out.OperationID}) }()
			return h.settle(out, StatusCancelled, hubErrCancelled)
		}
	}
}

func hubDrainProgress(op *hubOp, report func(string)) {
	for {
		select {
		case msg := <-op.progress:
			report(msg)
		default:
			return
		}
	}
}

// finish settles an operation with the Computer's outcome frame.
func (h *Hub) finish(out Outcome, f Frame) Outcome {
	switch f.Status {
	case StatusOK:
		out.Result = f.Result
		out.Error = f.Error
		return h.settle(out, StatusOK, out.Error)
	case StatusFailed, StatusCancelled:
		out.Result = f.Result
		msg := f.Error
		if msg == "" {
			msg = hubErrFailed
			if f.Status == StatusCancelled {
				msg = hubErrCancelled
			}
		}
		return h.settle(out, f.Status, msg)
	default:
		if out.Capability == CapDesktop || out.Capability == CapTransfer || out.Capability == CapShell {
			return h.settle(out, StatusInterrupted, hubErrInterrupted)
		}
		if out.Capability == CapEdit {
			return h.settle(out, StatusInterrupted, "the computer did not confirm the edit; its effect is unknown and it was not replayed")
		}
		return h.settle(out, StatusFailed, hubErrBadStatus)
	}
}

func (h *Hub) settle(out Outcome, status, msg string) Outcome {
	out.Status = status
	out.Error = msg
	h.log.Info("operation settled", "computer", out.Computer, "operation", out.OperationID,
		"capability", out.Capability, "workspace", out.Workspace, "status", status)
	return out
}
