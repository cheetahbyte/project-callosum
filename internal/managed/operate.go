//go:build darwin || linux

package managed

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"
)

// States of a user's runtime.
const (
	StateReady      = "ready"      // running and accepting connections
	StateStarting   = "starting"   // running, but not accepting connections
	StateRetrying   = "retrying"   // exited; systemd starts it again
	StateStopped    = "stopped"    // not running
	StateFailed     = "failed"     // systemd gave up on it
	StateMissing    = "missing"    // systemd has no such service
	StateIncomplete = "incomplete" // provisioning did not finish
)

// dialTimeout bounds the check whether an endpoint accepts connections.
const dialTimeout = 2 * time.Second

// UserStatus is what systemd and the endpoint say about a user's runtime.
type UserStatus struct {
	User
	State  string
	Detail string // how to go on, when State is not ready
}

// Status reports every user's runtime in the order they were added. It
// changes nothing and needs no privileges.
func (in *Installation) Status(ctx context.Context) ([]UserStatus, error) {
	m, err := in.load()
	if err != nil {
		return nil, err
	}
	all := make([]UserStatus, 0, len(m.Users))
	for _, r := range m.Users {
		s, err := in.status(ctx, m, r)
		if err != nil {
			return nil, err
		}
		all = append(all, s)
	}
	return all, nil
}

func (in *Installation) status(ctx context.Context, m manifest, r record) (UserStatus, error) {
	s := UserStatus{User: in.describe(m, r)}
	if !r.Ready {
		s.State, s.Detail = StateIncomplete, "finish it with: callosum server user add "+s.Name
		return s, nil
	}
	shown, err := in.Run(ctx, "systemctl", "show", "--property=LoadState,ActiveState,SubState", s.Service)
	if err != nil {
		return s, err
	}
	property := map[string]string{}
	for line := range strings.Lines(string(shown)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		property[key] = value
	}
	logs := "see: journalctl -u " + s.Service
	switch active := property["ActiveState"]; {
	case property["LoadState"] != "loaded":
		s.State, s.Detail = StateMissing, "systemd cannot load "+in.unitPath(s.User)
	case active == "active" && accepts(ctx, s.Endpoint):
		s.State = StateReady
	case active == "active":
		s.State, s.Detail = StateStarting, "nothing answers at the endpoint yet; "+logs
	case active == "activating":
		s.State, s.Detail = StateRetrying, "the listener is unavailable; check that "+m.Address+" is up on this machine; "+logs
	case active == "failed":
		s.State, s.Detail = StateFailed, logs
	default:
		s.State, s.Detail = StateStopped, "start it with: systemctl start "+s.Service
	}
	return s, nil
}

func accepts(ctx context.Context, endpoint string) bool {
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Invite asks name's running runtime for an invitation for device and
// returns it. The invitation is a secret: errors never contain it.
func (in *Installation) Invite(ctx context.Context, name, device string) ([]byte, error) {
	// The runtime decides which names are valid. This only keeps the name
	// from being read as an option.
	if device == "" || device[0] == '-' || strings.IndexFunc(device, unicode.IsControl) >= 0 {
		return nil, errors.New("give the device a name such as mac; no invitation was issued")
	}
	m, err := in.load()
	if err != nil {
		return nil, err
	}
	i := m.find(name)
	if i < 0 {
		return nil, fmt.Errorf("there is no user %q; no invitation was issued", name)
	}
	s, err := in.status(ctx, m, m.Users[i])
	if err != nil {
		return nil, err
	}
	if s.State != StateReady {
		return nil, fmt.Errorf("the runtime of %s is %s (%s); no invitation was issued", name, s.State, s.Detail)
	}
	invitation, err := in.Run(ctx, "runuser", "-u", s.Account, "--",
		"env", "HOME="+s.Home, "CALLOSUM_HOME="+s.DataDir,
		m.Executable, "device", "invite", "--socket", s.Socket, device)
	if err != nil {
		return nil, fmt.Errorf("could not get an invitation from the runtime of %s: %w", name, err)
	}
	return invitation, nil
}
