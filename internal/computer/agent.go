package computer

// This file is the Computer side: Pair consumes a pairing token once, and
// RunAgent keeps an outbound connection to the paired Runtime, performing
// only the advertised operations on the Workspaces its operator exposes.

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/transfer"
)

var (
	// ErrUnpaired reports that the state directory holds no pairing.
	ErrUnpaired = errors.New("computer: not paired with a runtime; pair first")
	// ErrRejected reports that the Runtime refused this Computer: its identity
	// is unknown or revoked, or the protocol does not match. It is terminal.
	ErrRejected = errors.New("computer: the runtime refused this computer")
	// ErrUnreachable reports that Pair failed before it sent the secret, so
	// the token is unused.
	ErrUnreachable = errors.New("computer: pair: connect to runtime")
	// ErrPairingRefused reports that the Runtime did not accept the token,
	// such as an expired or used one.
	ErrPairingRefused = errors.New("computer: pair: runtime refused")
)

const (
	agentStateFile    = "runtime.json"
	agentIdentityName = "callosum-computer"
	// agentMaxOps bounds the operations performed at once; more are refused.
	agentMaxOps = 8

	agentDefaultPing       = 15 * time.Second
	agentDefaultMinBackoff = 500 * time.Millisecond
	agentDefaultMaxBackoff = 30 * time.Second
)

// Fixed refusal messages, safe to show and to log.
const (
	agentErrCapability = "capability is not offered by this computer"
	agentErrWorkspace  = "workspace is not exposed by this computer"
	agentErrBusy       = "computer busy"
	agentErrDuplicate  = "duplicate operation id"
	agentErrNoID       = "operation without id"
	agentErrTooLarge   = "result is too large to send"
	agentErrCancelled  = "cancelled"
)

// Desktop serves a connected desktop. Owner identifies one
// authenticated connection, not a caller-supplied run or computer ID.
type Desktop interface {
	Handle(context.Context, string, desktop.Request) (desktop.Response, error)
	Disconnect(owner string)
}

// AgentConfig configures RunAgent.
type AgentConfig struct {
	Native       bool              // connect as the OS user; legacy file-only agents leave this unset
	Desktop      Desktop           // nil for ordinary file sharing
	StateDir     string            // holds identity and runtime.json
	Workspaces   map[string]string // exposed Workspace name -> local directory
	Log          *slog.Logger      // nil = discard
	PingInterval time.Duration     // default 15s
	MinBackoff   time.Duration     // default 500ms
	MaxBackoff   time.Duration     // default 30s

	// beforeCall, if set, runs in an operation's goroutine just before the
	// Workspace call. Tests use it to hold an operation in flight.
	beforeCall func(context.Context)
}

// agentState is runtime.json: the Runtime this Computer is paired with.
type agentState struct {
	Addr        string `json:"addr"`
	Fingerprint string `json:"fingerprint"`
	ComputerID  string `json:"computer_id"`
}

// Pair consumes a pairing token: it creates the Computer identity if needed,
// dials the Runtime named in the token, and on success records the Runtime
// address, Runtime fingerprint and Computer ID in stateDir/runtime.json.
// Errors never contain the token or its secret.
func Pair(ctx context.Context, stateDir, token string) (string, error) {
	tok, err := ParsePairingToken(token)
	if err != nil {
		return "", err
	}
	if stateDir == "" {
		return "", errors.New("computer: pair: empty state directory")
	}
	// Check before dialing, so a refused re-pairing does not consume the token.
	_, statErr := os.Lstat(filepath.Join(stateDir, agentStateFile))
	if statErr == nil {
		return "", errors.New("computer: pair: this state directory is already paired; use a fresh state directory to pair again")
	}
	if !errors.Is(statErr, fs.ErrNotExist) {
		return "", fmt.Errorf("computer: pair: check pairing state: %w", statErr)
	}
	id, err := LoadOrCreateIdentity(stateDir, agentIdentityName)
	if err != nil {
		return "", err
	}

	// The pinned configuration fails the handshake on a fingerprint mismatch,
	// before any frame, so the secret never reaches an impostor.
	c, err := agentDial(ctx, tok.Addr, ClientTLS(id, tok.Fingerprint))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer agentClose(c)
	stop := context.AfterFunc(ctx, func() { agentClose(c) })
	defer stop()

	if err = c.Write(Frame{Type: TypePair, PairingID: tok.PairingID, Secret: tok.Secret}); err != nil {
		return "", agentCtxErr(ctx, fmt.Errorf("computer: pair: send: %w", err))
	}
	f, err := agentReadFirst(c)
	if err != nil {
		return "", agentCtxErr(ctx, fmt.Errorf("computer: pair: read reply: %w", err))
	}
	switch f.Type {
	case TypePaired:
		if f.ComputerID == "" {
			return "", errors.New("computer: pair: runtime sent no computer id")
		}
		st := agentState{Addr: tok.Addr, Fingerprint: tok.Fingerprint, ComputerID: f.ComputerID}
		if err = agentWriteState(stateDir, st); err != nil {
			return "", fmt.Errorf("computer: pair: save pairing: %w", err)
		}
		return f.ComputerID, nil
	case TypeError:
		return "", fmt.Errorf("%w: %s", ErrPairingRefused, f.Error)
	default:
		return "", fmt.Errorf("computer: pair: unexpected %q frame from runtime", f.Type)
	}
}

// RunAgent connects out to the paired Runtime and serves operations until ctx
// is cancelled (returns nil), reconnecting with backoff after connection
// loss. Terminal errors are returned without retrying.
func RunAgent(ctx context.Context, cfg AgentConfig) error {
	a, err := agentOpen(cfg)
	if err != nil {
		return err
	}
	defer a.close()
	return a.run(ctx)
}

// agent is a configured Computer: its pairing, identity and open Workspaces.
type agent struct {
	cfg        AgentConfig
	log        *slog.Logger
	state      agentState
	tls        *tls.Config
	workspaces map[string]*localtools.Workspace
	caps       []Capability
	owner      string
	receivers  map[string]*transfer.Receiver
	files      map[string]fileRoot
}

func agentOpen(cfg AgentConfig) (*agent, error) {
	if cfg.StateDir == "" {
		return nil, errors.New("computer: empty state directory")
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = agentDefaultPing
	}
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = agentDefaultMinBackoff
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = agentDefaultMaxBackoff
	}
	cfg.MaxBackoff = max(cfg.MaxBackoff, cfg.MinBackoff)

	st, err := agentLoadState(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	id, err := LoadOrCreateIdentity(cfg.StateDir, agentIdentityName)
	if err != nil {
		return nil, err
	}
	ws, caps, err := agentOpenWorkspaces(cfg.Workspaces, cfg.Native)
	if err != nil {
		return nil, err
	}
	if cfg.Desktop != nil {
		caps = append(caps, Capability{Name: CapDesktop, Workspace: desktop.Workspace})
	}
	a := &agent{
		cfg:        cfg,
		log:        log.With("computer_id", st.ComputerID),
		state:      st,
		tls:        ClientTLS(id, st.Fingerprint),
		workspaces: ws,
		caps:       caps,
	}
	if cfg.Native {
		a.receivers = make(map[string]*transfer.Receiver)
		a.files = make(map[string]fileRoot)
		for name, dir := range cfg.Workspaces {
			root, absErr := filepath.Abs(dir)
			if absErr != nil {
				a.close()
				return nil, absErr
			}
			recv, openErr := transfer.NewReceiver(root)
			if openErr != nil {
				a.close()
				return nil, openErr
			}
			a.receivers[name] = recv
			files, openErr := openFileRoot(root)
			if openErr != nil {
				a.close()
				return nil, openErr
			}
			a.files[name] = files
		}
	}
	return a, nil
}

// agentOpenWorkspaces validates and opens each exposed Workspace and returns
// the Capabilities they provide, in a deterministic order.
func agentOpenWorkspaces(spec map[string]string, native bool) (map[string]*localtools.Workspace, []Capability, error) {
	names := make([]string, 0, len(spec))
	for name := range spec {
		names = append(names, name)
	}
	slices.Sort(names)
	open := make(map[string]*localtools.Workspace, len(names))
	fail := func(err error) (map[string]*localtools.Workspace, []Capability, error) {
		for _, w := range open {
			agentClose(w)
		}
		return nil, nil, err
	}
	caps := make([]Capability, 0, 3*len(names))
	canEdit := localtools.SupportsEdit()
	for _, name := range names {
		if name == "" || strings.ContainsFunc(name, unicode.IsSpace) {
			return fail(fmt.Errorf("computer: invalid workspace name %q: it must be non-empty without spaces", name))
		}
		w, err := agentOpenWorkspace(spec[name], canEdit, native)
		if err != nil {
			return fail(fmt.Errorf("computer: workspace %q: %w", name, err))
		}
		open[name] = w
		caps = append(caps,
			Capability{Name: CapList, Workspace: name, ReadOnly: true},
			Capability{Name: CapRead, Workspace: name, ReadOnly: true})
		if native {
			caps = append(caps, Capability{Name: CapShell, Workspace: name}, Capability{Name: CapTransfer, Workspace: name},
				Capability{Name: CapFile, Workspace: name, ReadOnly: true})
		}
		if canEdit {
			caps = append(caps, Capability{Name: CapEdit, Workspace: name})
		}
	}
	return open, caps, nil
}

func agentOpenWorkspace(dir string, editable, native bool) (*localtools.Workspace, error) {
	if dir == "" {
		return nil, errors.New("empty path")
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("not a directory")
	}
	if native {
		return localtools.OpenConnected(dir)
	}
	if editable {
		return localtools.OpenEditable(dir)
	}
	return localtools.Open(dir)
}

func (a *agent) close() {
	for _, recv := range a.receivers {
		agentClose(recv)
	}
	for _, files := range a.files {
		agentClose(files.root)
	}
	for _, w := range a.workspaces {
		agentClose(w)
	}
}

// run connects, serves and reconnects until ctx ends or the Runtime refuses
// this Computer.
func (a *agent) run(ctx context.Context) error {
	backoff := a.cfg.MinBackoff
	for ctx.Err() == nil {
		welcomed, err := a.session(ctx)
		select {
		case <-ctx.Done():
			continue // the session ended because ctx did; its error only restates that
		default:
		}
		if errors.Is(err, ErrRejected) {
			a.log.Error("runtime refused this computer", "err", err)
			return err
		}
		if welcomed {
			backoff = a.cfg.MinBackoff
		}
		wait := agentJitter(backoff)
		a.log.Warn("connection to runtime lost", "err", err, "retry_in", wait)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
		}
		backoff = min(2*backoff, a.cfg.MaxBackoff)
	}
	a.log.Info("computer agent stopped")
	return nil
}

// agentJitter returns a wait between half and all of d.
func agentJitter(d time.Duration) time.Duration {
	half := d / 2
	return half + rand.N(d-half+1) //nolint:gosec // G404: retry jitter only spreads reconnects; it protects nothing.
}

// session runs one connection. welcomed reports whether the Runtime accepted
// the hello, which resets the backoff.
func (a *agent) session(ctx context.Context) (welcomed bool, err error) {
	c, err := agentDial(ctx, a.state.Addr, a.tls)
	if err != nil {
		return false, fmt.Errorf("connect: %w", err)
	}
	defer agentClose(c)
	stop := context.AfterFunc(ctx, func() { agentClose(c) })
	defer stop()

	if err = c.Write(Frame{Type: TypeHello, Protocol: ProtocolVersion, Capabilities: a.caps}); err != nil {
		return false, fmt.Errorf("send hello: %w", err)
	}
	f, err := agentReadFirst(c)
	if err != nil {
		return false, fmt.Errorf("read welcome: %w", err)
	}
	switch f.Type {
	case TypeWelcome:
	case TypeError:
		if agentIsRejection(f.Error) {
			return false, fmt.Errorf("%w: %s", ErrRejected, f.Error)
		}
		return false, fmt.Errorf("runtime error: %s", f.Error)
	default:
		return false, fmt.Errorf("unexpected %q frame before welcome", f.Type)
	}
	a.owner = NewID("connection_")
	for _, recv := range a.receivers {
		defer recv.Disconnect(a.owner)
	}
	if a.cfg.Desktop != nil {
		defer a.cfg.Desktop.Disconnect(a.owner)
	}
	a.log.Info("connected to runtime", "capabilities", len(a.caps))
	return true, a.serve(ctx, c)
}

// agentIsRejection reports whether a Runtime error is terminal.
func agentIsRejection(msg string) bool {
	return msg == ErrNotPaired || msg == ErrProtocol
}

// agentSession is one welcomed connection and its in-flight operations.
type agentSession struct {
	a   *agent
	c   *Conn
	ctx context.Context // ends with the session; parents every operation

	mu  sync.Mutex
	ops map[string]context.CancelFunc

	wg sync.WaitGroup
}

// serve reads frames until the connection fails. On return every operation of
// this session is cancelled and finished, and its outcome, if any, went only
// to this connection.
func (a *agent) serve(ctx context.Context, c *Conn) error {
	sctx, cancel := context.WithCancel(ctx)
	s := &agentSession{a: a, c: c, ctx: sctx, ops: make(map[string]context.CancelFunc)}
	defer func() {
		cancel()
		agentClose(c)
		s.wg.Wait()
	}()
	s.wg.Go(s.pingLoop)
	return s.readLoop()
}

func (s *agentSession) pingLoop() {
	t := time.NewTicker(s.a.cfg.PingInterval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			if err := s.c.Write(Frame{Type: TypePing}); err != nil {
				agentClose(s.c) // unblocks the read loop, which ends the session
				return
			}
		}
	}
}

func (s *agentSession) readLoop() error {
	for {
		if err := s.c.SetReadDeadline(time.Now().Add(3 * s.a.cfg.PingInterval)); err != nil {
			return err
		}
		f, err := s.c.Read(MaxFrameBytes)
		if err != nil {
			return err
		}
		switch f.Type {
		case TypePing:
			if err = s.c.Write(Frame{Type: TypePong}); err != nil {
				return err
			}
		case TypePong:
		case TypeOp:
			s.start(f)
		case TypeCancel:
			s.cancel(f.ID)
		case TypeError:
			if f.Error == ErrNotPaired {
				return fmt.Errorf("%w: %s", ErrRejected, f.Error)
			}
			return fmt.Errorf("runtime error: %s", f.Error)
		default:
			return fmt.Errorf("unexpected %q frame", f.Type)
		}
	}
}

// start performs op concurrently, or refuses it at once.
func (s *agentSession) start(op Frame) {
	s.mu.Lock()
	refusal := ""
	switch {
	case op.ID == "":
		refusal = agentErrNoID
	case s.ops[op.ID] != nil:
		refusal = agentErrDuplicate
	case len(s.ops) >= agentMaxOps:
		refusal = agentErrBusy
	}
	if refusal != "" {
		s.mu.Unlock()
		s.send(op, Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed, Error: refusal})
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.ops[op.ID] = cancel
	s.mu.Unlock()

	s.wg.Go(func() {
		out := s.a.perform(ctx, op)
		s.mu.Lock()
		delete(s.ops, op.ID)
		s.mu.Unlock()
		cancel()
		s.send(op, out)
	})
}

func (s *agentSession) cancel(id string) {
	s.mu.Lock()
	cancel := s.ops[id]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// send writes an outcome and logs it, without arguments or results.
func (s *agentSession) send(op, out Frame) {
	err := s.c.Write(out)
	needsConfirmation := requiresConfirmation(op.Capability)
	if errors.Is(err, ErrFrameTooLarge) && !needsConfirmation {
		out = Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed, Error: agentErrTooLarge}
		err = s.c.Write(out)
	}
	log := s.a.log.With("op", op.ID, "capability", op.Capability, "workspace", op.Workspace, "status", out.Status)
	if err != nil {
		log.Warn("operation outcome not sent", "err", err)
		if needsConfirmation {
			agentClose(s.c) // no confirmation: let the hub settle the operation as interrupted
		}
		return
	}
	log.Info("operation settled")
}

// perform enforces this Computer's authority and runs one operation. Only the
// advertised Capabilities on exposed Workspaces reach the filesystem; the
// Runtime's request is not trusted.
func (a *agent) perform(ctx context.Context, op Frame) Frame {
	out := Frame{Type: TypeOutcome, ID: op.ID}
	var tool string
	switch op.Capability {
	case CapDesktop:
		return a.performDesktop(ctx, op)
	case CapTransfer:
		return a.performTransfer(ctx, op)
	case CapFile:
		return a.performFile(ctx, op)
	case CapList:
		tool = "list"
	case CapRead:
		tool = "read"
	case CapShell, CapEdit:
		if !slices.Contains(a.caps, Capability{Name: op.Capability, Workspace: op.Workspace}) {
			out.Status, out.Error = StatusFailed, agentErrCapability
			return out
		}
		tool = "edit"
		if op.Capability == CapShell {
			tool = "shell"
		}
	default:
		out.Status, out.Error = StatusFailed, agentErrCapability
		return out
	}
	ws, ok := a.workspaces[op.Workspace]
	if !ok {
		out.Status, out.Error = StatusFailed, agentErrWorkspace
		return out
	}
	if a.cfg.beforeCall != nil {
		a.cfg.beforeCall(ctx)
	}
	res, err := ws.Call(ctx, tool, op.Args)
	switch {
	case err == nil:
		out.Status, out.Result = StatusOK, json.RawMessage(res)
	case ctx.Err() != nil:
		out.Status, out.Error = StatusCancelled, agentErrCancelled
	default:
		// localtools errors are fixed messages without host paths or arguments.
		out.Status, out.Error = StatusFailed, err.Error()
	}
	return out
}

// agentDial opens a TLS connection, bounding the dial and handshake by
// PreAuthTimeout and ctx.
func agentDial(ctx context.Context, addr string, cfg *tls.Config) (*Conn, error) {
	dctx, cancel := context.WithTimeout(ctx, PreAuthTimeout)
	defer cancel()
	d := tls.Dialer{Config: cfg}
	nc, err := d.DialContext(dctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return NewConn(nc), nil
}

// agentReadFirst reads the Runtime's first reply under the pre-auth bounds.
func agentReadFirst(c *Conn) (Frame, error) {
	if err := c.SetReadDeadline(time.Now().Add(PreAuthTimeout)); err != nil {
		return Frame{}, err
	}
	f, err := c.Read(PreAuthFrameBytes)
	if err != nil {
		return Frame{}, err
	}
	return f, c.SetReadDeadline(time.Time{})
}

// agentCtxErr prefers the context's error, since a cancelled context closes
// the connection and the I/O error then only restates it.
func agentCtxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// CheckPairing verifies the saved target and key pair without creating keys
// or contacting the hub. Only the hub can tell whether access was revoked.
func CheckPairing(dir string) error {
	if _, err := agentLoadState(dir); err != nil {
		return err
	}
	_, err := loadIdentity(filepath.Join(dir, certFile), filepath.Join(dir, keyFile))
	return err
}

// PairedAddr returns the address of the Runtime that dir is paired with.
func PairedAddr(dir string) (string, error) {
	st, err := agentLoadState(dir)
	return st.Addr, err
}

func agentLoadState(dir string) (agentState, error) {
	b, err := os.ReadFile(filepath.Join(dir, agentStateFile)) //nolint:gosec // G304: the operator names their own state directory.
	if errors.Is(err, fs.ErrNotExist) {
		return agentState{}, ErrUnpaired
	}
	if err != nil {
		return agentState{}, fmt.Errorf("computer: read pairing state: %w", err)
	}
	var st agentState
	if err = json.Unmarshal(b, &st); err != nil || st.Addr == "" || st.Fingerprint == "" || st.ComputerID == "" {
		return agentState{}, errors.New("computer: pairing state is invalid; pair again with a fresh state directory")
	}
	return st, nil
}

// agentWriteState replaces runtime.json atomically, owner-only.
func agentWriteState(dir string, st agentState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".runtime-*.json") // created with mode 0600
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(append(b, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, filepath.Join(dir, agentStateFile))
	}
	if err != nil {
		_ = os.Remove(name) // best effort: the write error is the one to report
	}
	return err
}

// agentClose closes c where no caller can act on the error: the connection or
// Workspace is being abandoned.
func agentClose(c interface{ Close() error }) { _ = c.Close() }
