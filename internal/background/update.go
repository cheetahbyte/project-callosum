//go:build darwin || linux

package background

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// restoreWait bounds putting a service back, also after a cancellation. It
// is longer than stopping and starting it take.
const restoreWait = 2 * time.Minute

// Current is the service that Update found. Job is empty unless Installed.
type Current struct {
	Job       Job
	Installed bool
	Running   bool
}

// Update changes the hub or connector based on what is installed, while no
// other command can change services. plan returns the wanted job and must not
// change anything. Once that job proves installable, commit does whatever has
// to happen before the service starts, such as pairing. An error of either
// leaves the service untouched.
//
// Unlike a failed install, a failed update puts an earlier service back, and
// starts it again if it was running. Without an earlier one the new service
// can stay installed; repeating the update finishes it.
func Update(ctx context.Context, role string, plan func(Current) (Job, error), commit func(context.Context) error) (Status, error) {
	m, err := system()
	if err != nil {
		return Status{}, err
	}
	return m.update(ctx, role, plan, commit)
}

func (m *manager) update(ctx context.Context, role string, plan func(Current) (Job, error), commit func(context.Context) error) (Status, error) {
	if m.uid == 0 {
		return Status{}, errors.New("services run as an ordinary user, never as root; run this without sudo")
	}
	if role != RoleHub && role != RoleConnector {
		return Status{}, errors.New("only a hub or connector can be updated")
	}
	s := service{manager: m, label: label(Job{Role: role})}
	dir := filepath.Dir(m.sup.path(s.label))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return s.status(), err
	}
	unlock, err := lock(dir)
	if err != nil {
		return s.status(), err
	}
	defer unlock()
	if err = s.refresh(ctx); err != nil {
		return s.status(), err
	}
	current, err := s.current(role)
	if err != nil {
		return s.status(), err
	}
	job, err := plan(current)
	if err != nil {
		return s.status(), err
	}
	if job.Role != role {
		return s.status(), errors.New("an update cannot change the role of a service")
	}
	if job, err = m.check(job, true); err != nil {
		return s.status(), fmt.Errorf("%w; nothing was changed", err)
	}
	if err = commit(ctx); err != nil {
		return s.status(), err
	}
	// Commit can take long, and the service manager has other clients.
	before := s.definition
	if err = s.refresh(ctx); err != nil {
		return s.status(), err
	}
	if !bytes.Equal(before, s.definition) {
		return s.status(), errors.New("the service was changed meanwhile; it was left as it is")
	}
	err = s.replace(ctx, job)
	if refreshErr := s.refresh(context.WithoutCancel(ctx)); err == nil {
		err = refreshErr
	}
	return s.status(), err
}

// current reads the installed job back from its definition.
func (s *service) current(role string) (Current, error) {
	if s.definition == nil {
		if s.now.source != "" || s.now.running {
			return Current{}, fmt.Errorf("%s still runs although its definition is gone; uninstall it first", s.label)
		}
		return Current{}, nil
	}
	job, err := s.sup.parse(s.definition)
	job.Role = role
	if err == nil {
		err = checkArgs(job)
	}
	if err != nil {
		return Current{}, fmt.Errorf("the installed service cannot be read, so it was left as it is: %w", err)
	}
	return Current{Job: job, Installed: true, Running: s.now.running}, nil
}

// replace installs job, or puts back the service that was there.
func (s *service) replace(ctx context.Context, job Job) error {
	previous, wasRunning := s.definition, s.now.running
	unchanged := bytes.Equal(previous, seal(s.label, s.sup.render(s.label, job)))
	if unchanged && wasRunning {
		return nil
	}
	err := ctx.Err()
	if err != nil {
		return err
	}
	if err = s.install(ctx, job); err == nil {
		err = s.stays(ctx)
	}
	if err == nil || previous == nil || unchanged {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreWait)
	defer cancel()
	if restoreErr := s.restore(ctx, previous, wasRunning); restoreErr != nil {
		return fmt.Errorf("%w; the previous service could not be restored either: %w", err, restoreErr)
	}
	return fmt.Errorf("%w; the previous service was restored", err)
}

// stays fails when the service ends right after its start: a connector is
// not started again after an error.
func (s *service) stays(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.settle):
	}
	if err := s.refresh(ctx); err != nil {
		return err
	}
	if !s.now.running {
		return fmt.Errorf("the service was started but did not stay running; see %s", s.sup.logs(s.label))
	}
	return nil
}

func (s *service) restore(ctx context.Context, previous []byte, run bool) error {
	if err := s.refresh(ctx); err != nil {
		return err
	}
	if err := s.stop(ctx); err != nil {
		// The failure may have been that the old service cannot be stopped.
		if s.refresh(ctx) == nil && bytes.Equal(s.definition, previous) && s.now.running == run {
			return nil
		}
		return err
	}
	if err := writeDefinition(s.sup.path(s.label), previous); err != nil {
		return err
	}
	if !run {
		return s.sup.removed(ctx) // the new definition is gone
	}
	if err := s.start(ctx); err != nil {
		return err
	}
	return s.stays(ctx)
}
