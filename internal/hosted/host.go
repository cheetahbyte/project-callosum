package hosted

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	callosum "github.com/cheetahbyte/project-callosum"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// RunFunc performs one run. It follows inference.Run's contract: ctx may have a
// deadline; a non-nil error means the input was rejected before the run
// started (an *inference.InputError has a message safe to show); otherwise
// the run started, obs received EventStarted first, and Result holds its
// single outcome.
type RunFunc func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error)

// Inference returns the RunFunc that sends each prompt as one text-only
// inference.Run with cfg. The credential in cfg stays in the host process.
func Inference(cfg inference.Config) RunFunc {
	return func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error) {
		return inference.Run(ctx, cfg, prompt, obs)
	}
}

// Options configures a Host. Zero values select the defaults.
type Options struct {
	SocketPath string
	// Remote is optional. Nil keeps the host socket-only.
	Remote *RemoteConfig
	// Run performs each run of an in-memory host. Exactly one of Run and
	// Runtime is required.
	Run RunFunc
	// Runtime makes the host durable: it performs each start as an agent
	// run of Runtime, under the start's request ID, in Runtime's workspace,
	// and reads the work history in Runtime's data directory, which must be
	// set. Configure Runtime with the model defaults (Environment) the
	// runs use; the credential stays in the host process.
	Runtime *runtime.Runtime
	// DataDir is Runtime's data directory, where the screenshots of its runs
	// are read. Without it they cannot be read through the host.
	DataDir string
	// MaxActive is the number of active runs admitted at once; default 8.
	MaxActive int
	// RetainEvents is the number of events kept per run for cursor replay;
	// default 512.
	RetainEvents int
	// RetainBytes is the text bytes kept per run in the replay window;
	// default 256 KiB.
	RetainBytes int
	// RetainRuns is the number of ended runs kept for late observers and
	// request-ID deduplication; default 32.
	RetainRuns int
	// DefaultTimeout and MaxTimeout are optional operator policies. Zero
	// means no default deadline or maximum, respectively.
	DefaultTimeout, MaxTimeout time.Duration
	// WriteTimeout bounds the write of each frame to an observer; a client
	// that does not read for that long is dropped. Default 10s.
	WriteTimeout time.Duration
}

// maxSocketPath is the longest socket path that fits sun_path on darwin
// (104 bytes with the terminating NUL); linux allows 107.
const maxSocketPath = 103

// shutdownGrace bounds the graceful HTTP shutdown once every run ended.
const shutdownGrace = 5 * time.Second

// recoverWait bounds the recovery sweep of a durable host's Listen.
const recoverWait = 30 * time.Second

func (o Options) withDefaults() (Options, error) {
	switch {
	case o.SocketPath == "":
		return o, errors.New("hosted: a socket path is required")
	case !filepath.IsAbs(o.SocketPath):
		return o, fmt.Errorf("hosted: the socket path %q must be absolute", o.SocketPath)
	case len(o.SocketPath) > maxSocketPath:
		return o, fmt.Errorf("hosted: the socket path is %d bytes, over the limit of %d; choose a shorter path", len(o.SocketPath), maxSocketPath)
	case (o.Run == nil) == (o.Runtime == nil):
		return o, errors.New("hosted: exactly one of a RunFunc and a Runtime is required")
	case o.MaxActive < 0 || o.RetainEvents < 0 || o.RetainBytes < 0 || o.RetainRuns < 0:
		return o, errors.New("hosted: limits must not be negative")
	case o.DefaultTimeout < 0 || o.MaxTimeout < 0 || o.WriteTimeout < 0:
		return o, errors.New("hosted: timeouts must not be negative")
	}
	o.MaxActive = orDefault(o.MaxActive, 8)
	o.RetainEvents = orDefault(o.RetainEvents, 512)
	o.RetainBytes = orDefault(o.RetainBytes, 256<<10)
	o.RetainRuns = orDefault(o.RetainRuns, 32)
	o.WriteTimeout = orDefault(o.WriteTimeout, 10*time.Second)
	if o.MaxTimeout > 0 && o.DefaultTimeout > o.MaxTimeout {
		return o, errors.New("hosted: the default timeout exceeds the maximum timeout")
	}
	return o, nil
}

func orDefault[T int | time.Duration](v, def T) T {
	if v == 0 {
		return def
	}
	return v
}

type Host struct {
	commands map[string][]wire.CommandPreview
	opts     Options
	ln       net.Listener
	lock     *os.File
	srv      *http.Server
	jobs     *jobs.Manager
	soma     *runtime.SomaConnector
	access   *remoteAccess // optional network listener and its socket-only administration

	info wire.HostInfo

	// base is the host's lifetime; every run's context derives from it.
	base     context.Context
	stopRuns context.CancelFunc

	mu            sync.Mutex
	shutting      bool
	updatePending bool
	working       int             // Includes the work an assistant owns after its reply has ended.
	runs          map[string]*run // started runs by run ID
	requests      map[string]*run // reserved runs by request ID
	ended         []*run          // retained ended runs, oldest first
	active        int             // reserved runs that have not ended
	// listChanged is closed and replaced when a run starts, stops or ends.
	listChanged     chan struct{}
	startupRecovery []*wire.Diagnostic // local workspace notices for the next accepted local turn

	// registry authenticates remote clients once ServeRemote was called.
	registry atomic.Pointer[remote.Registry]

	uploading chan struct{}

	wg        sync.WaitGroup
	served    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// Listen validates opts, secures the socket's directory, takes the socket's
// lock and binds the socket. Call Serve to serve it, or Close to release it.
//
// A durable host first resolves its workspace and records the recovery of
// every dead unfinished run of the work history, as the next durable
// prompt would; a run live in another process is left to its owner.
func Listen(opts Options) (*Host, error) {
	opts, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	info := wire.HostInfo{InstanceID: rand.Text(), PID: os.Getpid(), StartedAt: time.Now().UTC(), Durable: opts.Runtime != nil, Attachments: opts.Runtime != nil, Skills: opts.Runtime != nil, Questions: opts.Runtime != nil, MCPDefinitions: opts.Runtime != nil}
	var startupRecovery []*wire.Diagnostic
	info.Version, info.Revision = callosum.Version(), callosum.Revision()
	if rt := opts.Runtime; rt != nil {
		if info.Workspace, err = rt.Workspace(); err != nil {
			return nil, fmt.Errorf("hosted: %w", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), recoverWait)
		err = rt.Recover(ctx, func(ev runtime.Event) {
			// Recovery sweeps the shared store. Retain only notices for this
			// workspace, and keep the same bound as pre-start diagnostics.
			if ev.Kind != runtime.EventRecovered || len(startupRecovery) >= 64 {
				return
			}
			if _, resolveErr := rt.ResolveConversation(ctx, ev.Recovery.ConversationID); resolveErr == nil {
				startupRecovery = append(startupRecovery, diagnostic(ev))
			}
		})
		cancel()
		if err != nil {
			return nil, fmt.Errorf("hosted: cannot recover the work history: %w", err)
		}
	}
	ln, lock, err := bindSocket(opts.SocketPath)
	if err != nil {
		return nil, err
	}
	base, stop := context.WithCancel(context.Background())
	h := &Host{
		opts:     opts,
		info:     info,
		ln:       ln,
		lock:     lock,
		base:     base,
		stopRuns: stop,
		runs:     map[string]*run{},
		requests: map[string]*run{},

		listChanged:     make(chan struct{}),
		startupRecovery: startupRecovery,
		uploading:       make(chan struct{}, maxUploading),
	}
	if opts.Runtime != nil {
		h.soma = opts.Runtime.OpenSomaConnector()
		ctx, cancel := context.WithTimeout(context.Background(), recoverWait)
		h.jobs, err = opts.Runtime.OpenJobManager(ctx)
		cancel()
		if err != nil {
			return nil, errors.Join(fmt.Errorf("hosted: cannot open jobs: %w", err), h.Close())
		}
	}
	if opts.Remote != nil {
		h.access, err = openRemoteAccess(opts.SocketPath, *opts.Remote)
		if err != nil {
			return nil, errors.Join(err, h.Close())
		}
	}
	h.srv = &http.Server{
		Handler:           h.guardUpdates(h.routes()),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
		IdleTimeout:       2 * time.Minute,
		// No WriteTimeout: event streams are long-lived and each frame has
		// its own write deadline. Server diagnostics are discarded so that
		// nothing about requests reaches a log.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return h, nil
}

// Serve serves the socket and any explicitly configured network listener
// until ctx is done or a listener fails, then shuts down: it refuses
// new runs, cancels active ones, waits for every run to end so connected
// observers receive its outcome, closes the server and removes the socket.
// It returns nil after a clean shutdown and may be called once.
func (h *Host) Serve(ctx context.Context) error {
	if !h.served.CompareAndSwap(false, true) {
		return errors.New("hosted: Serve was already called")
	}
	errc := make(chan error, 1)
	go func() { errc <- h.srv.Serve(h.ln) }()

	remoteCtx, stopRemote := context.WithCancel(ctx)
	defer stopRemote()
	remoteDone := h.serveAccess(remoteCtx)
	if rt := h.opts.Runtime; rt != nil {
		h.backgroundWork(func() { _ = rt.ResumeAssistantWork(remoteCtx) })
		h.wg.Go(func() { _ = rt.ServeHostedCleanup(remoteCtx, h.beginWork) })
		h.wg.Go(func() { _ = rt.ServeQueue(remoteCtx, h.startQueued) })
	}
	var serveErr, remoteErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errc:
		errc = nil
	case remoteErr = <-remoteDone:
		remoteDone = nil
	}
	stopRemote()
	h.shutdown()
	h.wg.Wait()

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	if err := h.srv.Shutdown(sctx); err != nil {
		_ = h.srv.Close()
	}
	cancel()
	if errc != nil {
		serveErr = <-errc
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	if remoteDone != nil {
		remoteErr = <-remoteDone
	}
	return errors.Join(serveErr, remoteErr, h.Close())
}

// Close removes the socket, closes any configured listener and releases
// the socket lock. It is for a Host that
// is not served; Serve calls it on return, and later calls do nothing.
func (h *Host) Close() error {
	h.closeOnce.Do(func() {
		h.stopRuns()
		if err := h.ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			h.closeErr = err
		}
		if err := os.Remove(h.opts.SocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			h.closeErr = errors.Join(h.closeErr, fmt.Errorf("hosted: cannot remove the socket: %w", err))
		}
		if h.access != nil {
			if err := h.access.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				h.closeErr = errors.Join(h.closeErr, err)
			}
		}
		if h.soma != nil {
			h.soma.Close()
		}
		if h.jobs != nil {
			h.closeErr = errors.Join(h.closeErr, h.jobs.Close())
		}
		h.closeErr = errors.Join(h.closeErr, h.lock.Close())
	})
	return h.closeErr
}

func (h *Host) shutdown() {
	h.mu.Lock()
	h.shutting = true
	for _, r := range h.requests {
		r.stop()
	}
	h.notifyListLocked()
	h.mu.Unlock()
	h.stopRuns()
	if h.soma != nil {
		h.soma.Close() // answers the requests that wait for a code
	}
}

// listChanges returns a channel that is closed at the next change of the
// active runs.
func (h *Host) listChanges() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listChanged
}

// notifyListLocked reports a change of the active runs. h.mu is held.
func (h *Host) notifyListLocked() {
	close(h.listChanged)
	h.listChanged = make(chan struct{})
}

func (h *Host) notifyList() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notifyListLocked()
}
