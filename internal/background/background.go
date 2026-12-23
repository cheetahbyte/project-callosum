//go:build darwin || linux

// Package background installs and controls Callosum's foreground commands as
// services of the current user: launchd LaunchAgents on macOS and systemd user
// units on Linux. It changes nothing unless asked, and only definitions that
// it wrote itself.
package background

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// Roles of a Job.
const (
	RoleHub       = "hub"
	RoleConnector = "connector"
	RoleRuntime   = "runtime"
)

// Job is a foreground command to supervise. Status, stop, start, restart and
// uninstall need only its identity: Role, and for a runtime also Directory
// and DataDir. Args are stored in a file, so they must not hold secrets.
type Job struct {
	Role       string
	Executable string   // absolute path; a link is kept, so it can survive an upgrade
	Directory  string   // absolute working directory: a runtime's checkout, else the home
	DataDir    string   // absolute CALLOSUM_HOME; runtime only
	DriverDir  string   // optional directory of cua-driver; connector only
	Args       []string // without the executable, passed verbatim
}

// Status is the state of a service, not of its connections.
type Status struct {
	Installed bool   `json:"installed"` // it starts at login
	Running   bool   `json:"running"`   // it has a process
	Label     string `json:"label"`
}

// Manage performs install, status, stop, start, restart or uninstall and
// returns the resulting status, also with an error as far as it is known.
//
// Install also starts the service. Repeating it changes nothing unless the
// job differs, which replaces the definition and restarts the service. A
// failed install can leave the service installed; repeating it finishes.
// Stop lasts until start or the next login. Uninstall removes only the
// definition. Stop and uninstall end the work of the service.
func Manage(ctx context.Context, action string, job Job) (Status, error) {
	m, err := system()
	if err != nil {
		return Status{}, err
	}
	return m.manage(ctx, action, job)
}

// supervisor is a service manager of the operating system.
type supervisor interface {
	path(label string) string // of the definition
	render(label string, job Job) []byte
	// parse reads back a connector or hub that render wrote.
	parse(definition []byte) (Job, error)
	// query reports what the manager has under label. It changes nothing.
	query(ctx context.Context, label string) (loaded, error)
	// start runs the installed definition now and at every login.
	start(ctx context.Context, label string, now loaded) error
	// stop returns once the process is gone.
	stop(ctx context.Context, label string) error
	// disable undoes the login part of start, before the definition goes.
	disable(ctx context.Context, label string) error
	// removed tells the manager that the definition is gone.
	removed(ctx context.Context) error
	logs(label string) string // where to look after a failure
}

// loaded is a service as its manager knows it.
type loaded struct {
	source  string // path of its definition; empty when it is not loaded
	running bool
}

type manager struct {
	sup       supervisor
	home      string // canonical
	uid       int
	startWait time.Duration // for a started service to have a process
	settle    time.Duration // for an updated service to prove that it stays
}

func system() (*manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	account, err := user.Current()
	if err != nil {
		return nil, err
	}
	home, err = canonical(home)
	if err != nil {
		return nil, err
	}
	// The service manager uses the account's home, whatever HOME says.
	if own, ownErr := canonical(account.HomeDir); ownErr != nil || own != home {
		return nil, errors.New("HOME is not the home directory of this account, where its services belong; nothing was changed")
	}
	m := &manager{home: home, uid: os.Geteuid(), startWait: 10 * time.Second, settle: 2 * time.Second}
	switch runtime.GOOS {
	case "darwin":
		m.sup = newLaunchd(home, m.uid)
	default:
		m.sup = newSystemd(home, m.uid)
	}
	return m, nil
}

func (m *manager) manage(ctx context.Context, action string, job Job) (Status, error) {
	switch action {
	case "install", "status", "stop", "start", "restart", "uninstall":
	default:
		return Status{}, errors.New("the action is none of install, status, stop, start, restart and uninstall")
	}
	if m.uid == 0 {
		return Status{}, errors.New("services run as an ordinary user, never as root; run this without sudo")
	}
	job, err := m.check(job, action == "install")
	if err != nil {
		return Status{}, fmt.Errorf("%w; nothing was changed", err)
	}
	s := service{manager: m, label: label(job)}
	if action != "status" {
		dir := filepath.Dir(m.sup.path(s.label))
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return s.status(), err
		}
		unlock, lockErr := lock(dir)
		if lockErr != nil {
			return s.status(), lockErr
		}
		defer unlock()
	}
	if err = s.refresh(ctx); err != nil || action == "status" {
		return s.status(), err
	}
	err = s.perform(ctx, action, job)
	if refreshErr := s.refresh(ctx); err == nil {
		err = refreshErr
	}
	return s.status(), err
}

// service is one service and what was last seen of it.
type service struct {
	*manager
	label      string
	definition []byte // nil when it is not installed
	now        loaded
}

func (s *service) status() Status {
	return Status{Installed: s.definition != nil, Running: s.now.running, Label: s.label}
}

// refresh looks at the definition and the service manager. It fails when
// either has something under this label that is not ours.
func (s *service) refresh(ctx context.Context) error {
	path := s.sup.path(s.label)
	definition, err := readDefinition(path, s.label, s.uid)
	if err != nil {
		return err
	}
	s.definition = definition
	now, err := s.sup.query(ctx, s.label)
	if err != nil {
		return err
	}
	if now.source != "" && !samePath(now.source, path) {
		return fmt.Errorf("the service manager already has %s from %s, which is not Callosum's; it was left as it is", s.label, now.source)
	}
	s.now = now
	return nil
}

func (s *service) perform(ctx context.Context, action string, job Job) error {
	switch {
	case action == "install":
		return s.install(ctx, job)
	case action == "uninstall":
		return s.uninstall(ctx)
	case s.definition == nil:
		return errors.New("the service is not installed; nothing was changed")
	case action == "start":
		return s.start(ctx)
	}
	if err := s.stop(ctx); err != nil || action == "stop" {
		return err
	}
	return s.start(ctx)
}

// install stops a service before it changes its definition, so that a
// process always runs what the definition says.
func (s *service) install(ctx context.Context, job Job) error {
	definition := seal(s.label, s.sup.render(s.label, job))
	if !bytes.Equal(definition, s.definition) {
		if err := s.stop(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeDefinition(s.sup.path(s.label), definition); err != nil {
			return err
		}
	}
	return s.start(ctx)
}

func (s *service) uninstall(ctx context.Context) error {
	if err := s.stop(ctx); err != nil {
		return err
	}
	if s.definition == nil {
		return nil
	}
	if err := s.sup.disable(ctx, s.label); err != nil {
		return err
	}
	if err := os.Remove(s.sup.path(s.label)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.sup.removed(ctx)
}

func (s *service) stop(ctx context.Context) error {
	if s.now.source == "" && !s.now.running {
		return nil
	}
	if err := s.sup.stop(ctx, s.label); err != nil {
		return err
	}
	s.now = loaded{}
	return nil
}

func (s *service) start(ctx context.Context) error {
	if s.now.running {
		return nil
	}
	if err := s.sup.start(ctx, s.label, s.now); err != nil {
		return fmt.Errorf("the service is installed but could not be started: %w", err)
	}
	var err error
	up := poll(ctx, s.startWait, func() bool {
		var now loaded
		now, err = s.sup.query(ctx, s.label)
		return err != nil || now.running
	})
	switch {
	case err != nil:
		return err
	case !up:
		return fmt.Errorf("the service was started but did not stay running; see %s", s.sup.logs(s.label))
	}
	return nil
}

// poll asks done until it holds; it gives up after limit or with ctx.
func poll(ctx context.Context, limit time.Duration, done func() bool) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for !done() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return true
}

// lock keeps two commands from changing services at the same time.
func lock(dir string) (unlock func(), err error) {
	f, err := os.Open(dir) //nolint:gosec // The service manager's directory in the user's home.
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("another callosum command is changing services; try again when it is done")
	}
	return func() { _ = f.Close() }, nil
}
