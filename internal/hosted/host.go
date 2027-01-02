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
	"github.com/cheetahbyte/project-callosum/internal/update"
)

// RunFunc performs one run. It follows inference.Run's contract: ctx may have a
// deadline; a non-nil error means the input was rejected before the run
// started (an *inference.InputError has a message safe to show); otherwise
// the run started, obs received EventStarted first, and Result holds its
// single outcome.
type RunFunc func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error)

func Inference(cfg inference.Config) RunFunc {
	return func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error) {
		return inference.Run(ctx, cfg, prompt, obs)
	}
}

type Options struct {
	SocketPath string
	Remote     *RemoteConfig
	Run        RunFunc
	Runtime    *runtime.Runtime
	// DataDir is Runtime's data directory, where the screenshots of its runs
	// are read. Without it they cannot be read through the host.
	DataDir                    string
	UpdateChecker              *update.Checker
	OnRestart                  func()
	MaxActive                  int
	RetainEvents               int
	RetainBytes                int
	RetainRuns                 int
	DefaultTimeout, MaxTimeout time.Duration
	WriteTimeout               time.Duration
}

const maxSocketPath = 103

const shutdownGrace = 5 * time.Second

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
	o.RetainRuns = orDefault(o.RetainRuns, 8)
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
	access   *remoteAccess

	info wire.HostInfo

	base     context.Context
	stopRuns context.CancelFunc

	mu              sync.Mutex
	shutting        bool
	updatePending   bool
	working         int // Includes the work an assistant owns after its reply has ended.
	runs            map[string]*run
	requests        map[string]*run
	ended           []*run
	active          int
	listChanged     chan struct{}
	startupRecovery []*wire.Diagnostic

	registry atomic.Pointer[remote.Registry]

	uploading chan struct{}

	wg        sync.WaitGroup
	served    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func Listen(opts Options) (*Host, error) {
	opts, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	info := wire.HostInfo{InstanceID: rand.Text(), PID: os.Getpid(), StartedAt: time.Now().UTC(), Durable: opts.Runtime != nil, Attachments: opts.Runtime != nil, Skills: opts.Runtime != nil, Questions: opts.Runtime != nil, MCPDefinitions: opts.Runtime != nil, AxonMCP: opts.Runtime != nil, MCPHealth: opts.Runtime != nil}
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
		opts.Runtime.UseJobs(h.jobs)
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
		ErrorLog:          log.New(io.Discard, "", 0),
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
		h.soma.Close()
	}
}

func (h *Host) listChanges() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listChanged
}

func (h *Host) notifyListLocked() {
	close(h.listChanged)
	h.listChanged = make(chan struct{})
}

func (h *Host) notifyList() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notifyListLocked()
}
