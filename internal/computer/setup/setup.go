//go:build darwin || linux

package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// LocalNetworkHelp explains a macOS permission that nothing here can check or
// grant.
const LocalNetworkHelp = `On a Mac, open System Settings > Privacy & Security > Local Network on this
computer (in a VM: inside the guest) and allow callosum or Callosum.
Without it the connector gets "no route to host", even when the same address
works in Terminal: macOS exempts commands run in Terminal, not background
services. It is separate from Accessibility and Screen Recording.`

const (
	maxInvitations   = 16
	defaultWorkspace = "work"
)

var ErrDeclined = errors.New("not confirmed; nothing was paired or installed")

type Access struct {
	User       string
	New        []string // addresses of the invitations' Runtimes; untrusted text
	Existing   []string
	Workspaces []Workspace
	Installed  bool
	Running    bool
}

type Workspace struct {
	Name, Path string
	Create     bool
}

type Options struct {
	Invitations []string
	// Confirm is asked before anything changes. Nil means that the caller
	// already has the owner's explicit consent.
	Confirm func(context.Context, Access) error
	Update  func(context.Context, string, func(background.Current) (background.Job, error), func(context.Context) error) (background.Status, error)
}

func Run(ctx context.Context, opts Options) (background.Status, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return background.Status{}, err
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return background.Status{}, err
	}
	s := &setup{home: home}
	if err = s.accept(opts.Invitations); err != nil {
		return background.Status{}, err
	}
	update := opts.Update
	if update == nil {
		update = background.Update
	}
	status, err := update(ctx, background.RoleConnector, s.plan, func(ctx context.Context) error {
		return s.commit(ctx, opts.Confirm)
	})
	if err != nil && s.paired {
		return status, fmt.Errorf("pairing succeeded, but the connector service was not set up: %w. Run setup again with the same invitations to finish; they are saved and are not used again", err)
	}
	return status, err
}

type setup struct {
	home        string
	invitations []invitation
	access      Access
	paired      bool
}

type invitation struct {
	token string
	addr  string
	state string
	done  bool
}

func (s *setup) accept(tokens []string) error {
	for i, text := range tokens {
		token, err := computer.ParsePairingToken(text)
		if err != nil {
			return fmt.Errorf("invitation %d is not complete or not an invitation; nothing was changed", i+1)
		}
		// The name comes from 256 secret random bits, so it reveals nothing.
		sum := sha256.Sum256([]byte(token.Encode()))
		inv := invitation{
			token: text, addr: token.Addr,
			state: filepath.Join(s.home, ".callosum", "connections", hex.EncodeToString(sum[:12])),
		}
		if !slices.ContainsFunc(s.invitations, func(known invitation) bool { return known.state == inv.state }) {
			s.invitations = append(s.invitations, inv)
		}
	}
	if len(s.invitations) == 0 {
		return errors.New("no invitation was given; nothing was changed")
	}
	if len(s.invitations) > maxInvitations {
		return fmt.Errorf("at most %d invitations at once; nothing was changed", maxInvitations)
	}
	return nil
}

func (s *setup) plan(current background.Current) (background.Job, error) {
	job, err := s.plannedJob(current)
	if err != nil {
		return job, fmt.Errorf("%w; nothing was changed", err)
	}
	return job, nil
}

func (s *setup) plannedJob(current background.Current) (background.Job, error) {
	job := current.Job
	account, err := user.Current()
	if err != nil {
		return job, err
	}
	s.access = Access{User: account.Username, Installed: current.Installed, Running: current.Running}
	if !current.Running {
		if err = noForegroundDesktop(s.home); err != nil {
			return job, err
		}
	}
	var states []string
	if current.Installed {
		if states, err = s.keep(current); err != nil {
			return job, err
		}
		job.Args = slices.Clone(job.Args)
		// Its program may have gone with an upgrade; otherwise it stays, and
		// with it the permissions that macOS tied to it.
		if _, statErr := os.Stat(job.Executable); errors.Is(statErr, fs.ErrNotExist) {
			if job.Executable, err = executable(); err != nil {
				return job, err
			}
		}
	} else if job, err = s.fresh(); err != nil {
		return job, err
	}
	for i := range s.invitations {
		inv := &s.invitations[i]
		if inv.done, err = pairedIn(inv.state); err != nil {
			return job, err
		}
		if slices.Contains(states, inv.state) {
			continue
		}
		s.access.New = append(s.access.New, inv.addr)
		job.Args = append(job.Args, "--state", inv.state)
		if err = s.outsideWorkspaces(inv.state); err != nil {
			return job, err
		}
	}
	return job, nil
}

func (s *setup) keep(current background.Current) ([]string, error) {
	var states []string
	for pair := range slices.Chunk(current.Job.Args[2:], 2) {
		if pair[0] == "--workspace" {
			name, path, _ := strings.Cut(pair[1], "=")
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				return nil, fmt.Errorf("the connector's folder %q is not available", path)
			}
			s.access.Workspaces = append(s.access.Workspaces, Workspace{Name: name, Path: path})
			continue
		}
		dir := pair[1]
		if _, err := computer.PrivateState(dir, false); err != nil {
			return nil, fmt.Errorf("an existing pairing is not usable: %w", err)
		}
		if err := computer.CheckPairing(dir); err != nil {
			return nil, fmt.Errorf("the existing pairing in %s is not usable: %w", dir, err)
		}
		if !current.Running {
			lock, err := computer.LockState(dir)
			if err != nil {
				return nil, fmt.Errorf("the existing pairing in %s: %w; stop that command first", dir, err)
			}
			_ = lock.Close()
		}
		addr, err := computer.PairedAddr(dir)
		if err != nil {
			return nil, err
		}
		s.access.Existing = append(s.access.Existing, addr)
		states = append(states, dir)
	}
	return states, nil
}

func (s *setup) fresh() (background.Job, error) {
	job := background.Job{Role: background.RoleConnector, Directory: s.home}
	var err error
	if job.Executable, err = executable(); err != nil {
		return job, err
	}
	// An app's PATH lacks ~/.local/bin, where the driver may be.
	for _, name := range []string{"cua-driver", filepath.Join(s.home, ".local", "bin", "cua-driver")} {
		if path, findErr := exec.LookPath(name); findErr == nil {
			job.DriverDir = filepath.Dir(path)
			break
		}
	}
	work := Workspace{Name: defaultWorkspace, Path: filepath.Join(s.home, "Work")}
	if _, err = os.Lstat(work.Path); errors.Is(err, fs.ErrNotExist) {
		work.Create = true
	} else {
		if err == nil {
			work.Path, err = filepath.EvalSymlinks(work.Path)
		}
		if err != nil {
			return job, fmt.Errorf("~/Work is not usable: %w", err)
		}
		if info, statErr := os.Stat(work.Path); statErr != nil || !info.IsDir() {
			return job, errors.New("~/Work is not a folder")
		}
	}
	s.access.Workspaces = []Workspace{work}
	job.Args = []string{"computer", "connect", "--workspace", work.Name + "=" + work.Path}
	return job, nil
}

func (s *setup) outsideWorkspaces(state string) error {
	existing := state
	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			existing = resolved
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		existing = filepath.Dir(existing)
	}
	for _, ws := range s.access.Workspaces {
		if ws.Create {
			continue
		}
		inside, err := computer.Contains(ws.Path, existing)
		if err != nil {
			return err
		}
		if inside {
			return fmt.Errorf("the shared folder %q contains ~/.callosum, where pairing keys are kept; share a folder that does not", ws.Path)
		}
	}
	return nil
}

func (s *setup) commit(ctx context.Context, confirm func(context.Context, Access) error) error {
	if confirm != nil {
		if err := confirm(ctx, s.access); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, ws := range s.access.Workspaces {
		if !ws.Create {
			continue
		}
		if err := os.Mkdir(ws.Path, 0o700); err != nil {
			return fmt.Errorf("could not create the shared folder: %w", err)
		}
	}
	for i, inv := range s.invitations {
		if inv.done {
			continue
		}
		if err := pair(ctx, inv); err != nil {
			return fmt.Errorf("invitation %d of %d: %w. The connector service was not changed.%s", i+1, len(s.invitations), err, s.saved())
		}
		s.invitations[i].done = true
	}
	s.paired = true
	return nil
}

func (s *setup) saved() string {
	for _, inv := range s.invitations {
		if inv.done {
			return " Invitations that already succeeded are saved: give them again together with the others"
		}
	}
	return ""
}

func pair(ctx context.Context, inv invitation) error {
	dir, err := computer.PrivateState(inv.state, true)
	if err != nil {
		return err
	}
	lock, err := computer.LockState(dir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }() // before the service needs it
	if _, err = computer.Pair(ctx, dir, inv.token); err != nil {
		return explain(ctx, err)
	}
	return nil
}

// explain tells whether an invitation is still good after Pair failed. It
// omits the cause, which can quote the address or the peer.
func explain(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, computer.ErrPairingRefused):
		return errors.New("the runtime refused it because it expired or was used before; create a new one there")
	case errors.Is(err, computer.ErrUnreachable) && ctx.Err() != nil:
		return errors.New("interrupted; the invitation was not used")
	case errors.Is(err, computer.ErrUnreachable) && errors.Is(err, syscall.EHOSTUNREACH):
		return errors.New("no route to host; the invitation was not used.\n" + LocalNetworkHelp + "\nThen try again")
	case errors.Is(err, computer.ErrUnreachable):
		return errors.New("the runtime could not be reached or is not the one that made the invitation; the invitation was not used. Check that its Computer hub is running and that this computer can reach it")
	}
	return errors.New("the runtime did not confirm the pairing, and the invitation may be used up. Try it once more; if it is refused, revoke this computer on the runtime if it is listed, and create a new invitation")
}

func pairedIn(dir string) (bool, error) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if _, err := computer.PrivateState(dir, false); err != nil {
		return false, err
	}
	err := computer.CheckPairing(dir)
	if errors.Is(err, computer.ErrUnpaired) {
		return false, nil
	}
	return err == nil, err
}

func noForegroundDesktop(home string) error {
	dir := filepath.Join(home, ".callosum", "desktop")
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := computer.PrivateState(dir, false); err != nil {
		return err
	}
	lock, err := computer.LockState(dir)
	if err != nil {
		return fmt.Errorf("'computer connect' seems to run in a terminal; stop it first: %w", err)
	}
	return lock.Close()
}

func executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}
