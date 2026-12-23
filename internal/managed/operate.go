//go:build darwin || linux

package managed

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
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
	var err error
	s.State, s.Detail, err = in.supervised(ctx, s.Service, s.Endpoint)
	return s, err
}

// supervised is the state of a service that should listen on endpoint.
func (in *Installation) supervised(ctx context.Context, service, endpoint string) (state, detail string, err error) {
	property, err := in.properties(ctx, service)
	if err != nil {
		return "", "", err
	}
	logs := "see: journalctl -u " + service
	switch active := property["ActiveState"]; {
	case property["LoadState"] != "loaded":
		return StateMissing, "systemd cannot load " + filepath.Join(in.UnitDir, service), nil
	case active == "active" && accepts(ctx, endpoint):
		return StateReady, "", nil
	case active == "active":
		return StateStarting, "nothing answers at the endpoint yet; " + logs, nil
	case active == "activating":
		address, _, _ := net.SplitHostPort(endpoint)
		return StateRetrying, "the listener is unavailable; check that " + address + " is up on this machine; " + logs, nil
	case active == "failed":
		return StateFailed, logs, nil
	default:
		return StateStopped, "start it with: systemctl start " + service, nil
	}
}

// properties is what systemd knows about a service.
func (in *Installation) properties(ctx context.Context, service string) (map[string]string, error) {
	shown, err := in.Run(ctx, "systemctl", "show", "--property=LoadState,ActiveState,SubState", service)
	if err != nil {
		return nil, err
	}
	property := map[string]string{}
	for line := range strings.Lines(string(shown)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		property[key] = value
	}
	return property, nil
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
