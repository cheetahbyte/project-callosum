// Package host runs one session per process behind a Unix domain socket: its
// exclusive session lock, ~/.axon/run metadata discovery, and the spawn of a
// detached headless host.
package host

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/rpc"
)

// ErrAlreadyHosted is returned when another live host already holds the
// exclusive lock for the session.
var ErrAlreadyHosted = errors.New("session is already hosted by another process")

// Info is the runtime metadata written to <axonHome>/run/<session_id>.json.
type Info struct {
	SessionID string           `json:"session_id"`
	Cwd       string           `json:"cwd"`
	PID       int              `json:"pid"`
	Socket    string           `json:"socket"`
	StartedAt time.Time        `json:"started_at"`
	Running   bool             `json:"running"`
	Clients   []rpc.ClientInfo `json:"clients"`
}

// RunDir returns the directory holding runtime metadata and locks.
func RunDir(axonHome string) string {
	return filepath.Join(axonHome, "run")
}

// SocketPath returns a Unix socket path for sessionID that stays within
// macOS's 104-byte sockaddr_un.sun_path limit.
func SocketPath(axonHome, sessionID string) string {
	p := filepath.Join(RunDir(axonHome), sessionID+".sock")
	if len(p) <= 100 {
		return p
	}
	sum := sha256.Sum256([]byte(axonHome))
	short := hex.EncodeToString(sum[:4])
	return filepath.Join("/tmp", "ax-"+short, sessionID+".sock")
}

func metaPath(axonHome, sessionID string) string {
	return filepath.Join(RunDir(axonHome), sessionID+".json")
}

func lockPath(axonHome, sessionID string) string {
	return filepath.Join(RunDir(axonHome), sessionID+".lock")
}

// Lock holds an exclusive non-blocking flock for one session.
type Lock struct {
	f    *os.File
	path string
}

// AcquireLock takes an exclusive non-blocking flock for sessionID.
func AcquireLock(axonHome, sessionID string) (*Lock, error) {
	if err := os.MkdirAll(RunDir(axonHome), 0o700); err != nil {
		return nil, err
	}
	lp := lockPath(axonHome, sessionID)
	f, err := os.OpenFile(lp, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyHosted
		}
		return nil, err
	}
	return &Lock{f: f, path: lp}, nil
}

// Release unlocks and closes the lock file.
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// WriteInfo atomically writes info to <axonHome>/run/<session_id>.json.
func WriteInfo(axonHome string, info Info) error {
	if err := os.MkdirAll(RunDir(axonHome), 0o700); err != nil {
		return err
	}
	if info.Clients == nil {
		info.Clients = []rpc.ClientInfo{}
	}
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	dst := metaPath(axonHome, info.SessionID)
	tmp, err := os.CreateTemp(RunDir(axonHome), ".info-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, dst)
}

// RemoveFiles removes the metadata JSON and Unix socket for sessionID.
func RemoveFiles(axonHome, sessionID, sockPath string) {
	_ = os.Remove(metaPath(axonHome, sessionID))
	if sockPath != "" {
		_ = os.Remove(sockPath)
	}
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Lookup returns the live host Info for sessionID, or false if none is running.
// Stale metadata from a dead PID is removed automatically.
func Lookup(axonHome, sessionID string) (Info, bool) {
	b, err := os.ReadFile(metaPath(axonHome, sessionID))
	if err != nil {
		return Info{}, false
	}
	var info Info
	if json.Unmarshal(b, &info) != nil || info.SessionID == "" || info.Socket == "" {
		return Info{}, false
	}
	if !pidAlive(info.PID) {
		RemoveFiles(axonHome, info.SessionID, info.Socket)
		return Info{}, false
	}
	if _, err := os.Stat(info.Socket); err != nil {
		return Info{}, false
	}
	return info, true
}

// List returns all currently live session hosts under axonHome.
func List(axonHome string) ([]Info, error) {
	entries, err := os.ReadDir(RunDir(axonHome))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		sid := strings.TrimSuffix(name, ".json")
		if info, ok := Lookup(axonHome, sid); ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// ServeOptions configures Start and Run, which host one session in the
// current process.
type ServeOptions struct {
	AxonHome    string
	App         app.Options
	GracePeriod time.Duration
	OnReady     func(Info) // called once the socket is listening and Info is written
}

// Runtime is a session hosted by this process: its hub, its Unix socket, its
// metadata, and the exclusive lock that names this process as its host. A
// terminal in the same process joins it with Connect; other clients use the
// socket.
type Runtime struct {
	hub  *rpc.Hub
	info Info
	stop context.CancelFunc
	done chan struct{}
	err  error
}

// Info returns the metadata written when the runtime started.
func (r *Runtime) Info() Info { return r.info }

// Connect joins an in-process client through an in-memory pipe.
func (r *Runtime) Connect() (*rpc.Client, error) { return r.hub.Connect() }

// Work returns the work that stopping the runtime would stop.
func (r *Runtime) Work() rpc.Work { return r.hub.Work() }

// Clients returns the attached clients.
func (r *Runtime) Clients() []rpc.ClientInfo { return r.hub.Status().Clients }

// Done closes after the runtime stopped and released its socket and lock.
func (r *Runtime) Done() <-chan struct{} { return r.done }

// Release ends the runtime at the first moment it has no client and no work,
// background commands and agents included. It returns at once; Done closes
// when the runtime has ended.
func (r *Runtime) Release() { r.hub.Release() }

// Stop cancels running work, closes the session, and returns after the
// socket, metadata, and lock are released.
func (r *Runtime) Stop() error {
	r.stop()
	<-r.done
	return r.err
}

// Run hosts one session in this process until ctx ends, a client sends
// shutdown, or the idle grace period expires with zero clients.
func Run(ctx context.Context, opts ServeOptions) error {
	r, err := Start(ctx, opts)
	if err != nil {
		return err
	}
	<-r.done
	return r.err
}

// Start acquires the exclusive session lock, starts a multi-client rpc.Hub,
// binds the Unix socket, writes metadata, calls OnReady, and serves in the
// background until ctx ends, Stop, shutdown, or the idle grace period.
func Start(ctx context.Context, opts ServeOptions) (*Runtime, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var earlyLock *Lock
	if opts.App.Resume != "" && opts.App.Resume != "last" && !strings.ContainsRune(opts.App.Resume, filepath.Separator) {
		l, err := AcquireLock(opts.AxonHome, opts.App.Resume)
		if err != nil {
			return nil, err
		}
		earlyLock = l
	}
	defer func() {
		if earlyLock != nil {
			earlyLock.Release()
		}
	}()

	startedAt := time.Now().UTC()
	var sockPath string
	var sessionID string

	ctx, stop := context.WithCancel(ctx)
	hub, err := rpc.NewHub(ctx, rpc.HubOptions{
		DiscoverMCP: true,
		App:         opts.App,
		GracePeriod: opts.GracePeriod,
		OnStatus: func(st rpc.HubStatus) {
			if sessionID == "" || sockPath == "" {
				return
			}
			_ = WriteInfo(opts.AxonHome, Info{
				SessionID: st.SessionID,
				Cwd:       st.Cwd,
				PID:       os.Getpid(),
				Socket:    sockPath,
				StartedAt: startedAt,
				Running:   st.Running,
				Clients:   st.Clients,
			})
		},
	})
	if err != nil {
		stop()
		return nil, err
	}
	// Until Serve owns the hub, a failure must close the session itself,
	// before it releases the lock another host would take.
	var lock *Lock
	fail := func(err error) (*Runtime, error) {
		stop()
		_ = hub.Serve(nil)
		lock.Release()
		return nil, err
	}
	sessionID = hub.SessionID()

	if earlyLock != nil && opts.App.Resume == sessionID {
		lock = earlyLock
		earlyLock = nil
	} else {
		if earlyLock != nil {
			earlyLock.Release()
			earlyLock = nil
		}
		l, err := AcquireLock(opts.AxonHome, sessionID)
		if err != nil {
			return fail(err)
		}
		lock = l
	}

	sockPath = SocketPath(opts.AxonHome, sessionID)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return fail(err)
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return fail(fmt.Errorf("listen %s: %w", sockPath, err))
	}
	_ = os.Chmod(sockPath, 0o600)

	st := hub.Status()
	info := Info{
		SessionID: st.SessionID,
		Cwd:       st.Cwd,
		PID:       os.Getpid(),
		Socket:    sockPath,
		StartedAt: startedAt,
		Running:   st.Running,
		Clients:   st.Clients,
	}
	if err := WriteInfo(opts.AxonHome, info); err != nil {
		_ = ln.Close()
		RemoveFiles(opts.AxonHome, sessionID, sockPath)
		return fail(err)
	}
	r := &Runtime{hub: hub, info: info, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		defer lock.Release()
		defer RemoveFiles(opts.AxonHome, sessionID, sockPath)
		defer stop()
		r.err = hub.Serve(ln)
	}()
	if opts.OnReady != nil {
		opts.OnReady(info)
	}
	return r, nil
}

// EnsureOptions configures Ensure, which connects to an existing live host or
// spawns a detached `axon --headless` child process.
type EnsureOptions struct {
	Bin      string // axon executable path; "" uses os.Executable()
	AxonHome string
	Dir      string
	Resume   string
	Model    string
	Effort   string
	ReadOnly *bool
	Env      []string
}

// Ensure returns a live host Info for opts.Resume, or spawns a new detached
// `axon --headless` process and waits for it to bind its socket.
func Ensure(ctx context.Context, opts EnsureOptions) (Info, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if opts.Resume != "" && opts.Resume != "last" {
		if info, ok := Lookup(opts.AxonHome, opts.Resume); ok {
			return info, nil
		}
	}
	bin := opts.Bin
	if bin == "" {
		var err error
		bin, err = os.Executable()
		if err != nil {
			return Info{}, err
		}
	}
	args := []string{"--headless"}
	if opts.Resume != "" {
		args = append(args, "--resume", opts.Resume)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.Effort != "" {
		args = append(args, "--effort", opts.Effort)
	}
	if opts.ReadOnly != nil {
		args = append(args, fmt.Sprintf("--ro=%t", *opts.ReadOnly))
	}

	cmd := exec.Command(bin, args...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.Dir = opts.Dir
	cmd.Env = append(os.Environ(), opts.Env...)
	if opts.Dir != "" {
		cmd.Env = append(cmd.Env, "PWD="+opts.Dir)
	}
	// Detach into its own session so closing the spawning terminal/app does
	// not send SIGHUP/SIGINT to the host.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Info{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return Info{}, err
	}
	if err := cmd.Start(); err != nil {
		return Info{}, err
	}

	type readRes struct {
		line string
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, rerr := r.ReadString('\n')
		_ = stdout.Close()
		ch <- readRes{strings.TrimSpace(line), rerr}
	}()

	var res readRes
	select {
	case res = <-ch:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return Info{}, ctx.Err()
	}

	if res.line != "" {
		var info Info
		if err := json.Unmarshal([]byte(res.line), &info); err == nil && info.Socket != "" {
			// Detach from child process; it lives independently.
			_ = stderr.Close()
			_ = cmd.Process.Release()
			return info, nil
		}
	}

	errBytes, _ := io.ReadAll(io.LimitReader(stderr, 8<<10))
	_ = stderr.Close()
	_ = cmd.Wait()
	// If we raced with another host for the same Resume ID, Lookup now succeeds.
	if opts.Resume != "" && opts.Resume != "last" {
		if info, ok := Lookup(opts.AxonHome, opts.Resume); ok {
			return info, nil
		}
	}
	msg := strings.TrimSpace(string(errBytes))
	if msg == "" && res.err != nil {
		msg = res.err.Error()
	}
	if msg == "" {
		msg = "axon --headless exited before reporting ready"
	}
	return Info{}, errors.New(msg)
}
