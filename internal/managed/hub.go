//go:build darwin || linux

package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// States only a Computer hub can have.
const (
	StateAbsent    = "absent"    // no hub is installed for the user
	StateUnmanaged = "unmanaged" // the service definition is not one of ours
)

// hubStartWait bounds the wait for a started hub to accept connections.
const hubStartWait = 10 * time.Second

// hubTemplate also renders the old unit, with its original command, so
// previously installed and documented units are recognized in place.
const hubTemplate = `[Unit]
Description=Callosum Computer hub for {name}
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=exec
User={account}
Group={account}
WorkingDirectory={home}
ExecStart={command} --state {state} --listen {endpoint}
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths={data}
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=30

[Install]
WantedBy=multi-user.target
`

var hubListen = regexp.MustCompile(`(?m)^ExecStart=.* --listen (\S+)$`)

// computerName limits what reaches a command line that root runs.
var computerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// Hub is the Computer hub of a user: a second service of the same account.
type Hub struct {
	User     string
	Service  string
	Endpoint string // empty unless the definition is one of ours
	State    string
	Detail   string // how to go on, when State is not ready
}

// hub is what the actions on one user's hub need.
type hub struct {
	Hub
	owner      User
	executable string // unified callosum CLI
	legacy     bool   // existing unit runs under the old basename
	stateDir   string // the hub's identity, pairings and control socket
	unitPath   string
}

// hubOf finds r's hub, installed or not. Its service has an '@', which no
// user name can contain, so it is never the runtime of another user. A hub
// written by hand from the operator guide keeps its name callosum-hub-NAME,
// unless that is the runtime of a user called hub-NAME.
func (in *Installation) hubOf(m manifest, r record) (hub, error) {
	u := in.describe(m, r)
	h := hub{
		Hub: Hub{User: u.Name, Service: "callosum-computer@" + u.Name + ".service"}, owner: u,
		executable: m.Executable,
		stateDir:   filepath.Join(u.DataDir, "computers"),
	}
	h.unitPath = filepath.Join(in.UnitDir, h.Service)
	if m.find("hub-"+u.Name) >= 0 {
		return h, h.read()
	}
	manual := "callosum-hub-" + u.Name + ".service"
	manualPath := filepath.Join(in.UnitDir, manual)
	if _, err := os.Lstat(manualPath); errors.Is(err, fs.ErrNotExist) {
		return h, h.read()
	} else if err != nil {
		return h, err
	}
	if _, err := os.Lstat(h.unitPath); !errors.Is(err, fs.ErrNotExist) {
		h.State, h.Detail = StateUnmanaged, manualPath+" and "+h.unitPath+" both define this hub; remove one of them"
		return h, nil
	}
	h.Service, h.unitPath = manual, manualPath
	return h, h.read()
}

// findHub returns the hub of a completely provisioned user, installed or not.
func (in *Installation) findHub(name string) (manifest, hub, error) {
	m, err := in.load()
	if err != nil {
		return m, hub{}, err
	}
	i := m.find(name)
	if i < 0 {
		return m, hub{}, fmt.Errorf("there is no user %q; nothing was changed", name)
	}
	if !m.Users[i].Ready {
		return m, hub{}, fmt.Errorf("user %s is incomplete; finish it first with: callosum server user add %s", name, name)
	}
	h, err := in.hubOf(m, m.Users[i])
	return m, h, err
}

func (h *hub) legacyExecutable() string {
	return filepath.Join(filepath.Dir(h.executable), "callosum-computer")
}

func (h *hub) unit(endpoint string, legacy bool) string {
	command := h.executable + " computer hub serve"
	if legacy {
		command = h.legacyExecutable() + " runtime serve"
	}
	return strings.NewReplacer(
		"{name}", h.User, "{account}", h.owner.Account, "{home}", h.owner.Home, "{data}", h.owner.DataDir,
		"{command}", command, "{state}", h.stateDir, "{endpoint}", endpoint,
	).Replace(hubTemplate)
}

// read sets State to absent or unmanaged, or else sets Endpoint. A
// definition is ours only if we would write the same for its endpoint.
func (h *hub) read() error {
	info, err := os.Lstat(h.unitPath)
	if errors.Is(err, fs.ErrNotExist) {
		h.State, h.Detail = StateAbsent, "install it with: callosum server hub install "+h.User+" --listen IP:PORT"
		return nil
	}
	if err != nil {
		return err
	}
	h.State, h.Detail = StateUnmanaged, h.unitPath+" is not what callosum writes, or was edited; callosum leaves it alone, manage it with systemctl"
	if !info.Mode().IsRegular() || !administrative(info) {
		return nil
	}
	content, err := os.ReadFile(h.unitPath)
	if err != nil {
		return err
	}
	found := hubListen.FindSubmatch(content)
	if found == nil {
		return nil
	}
	endpoint, err := hubEndpoint(string(found[1]))
	if err == nil {
		h.recognizeUnit(endpoint, strings.TrimSpace(string(content)))
	}
	return nil
}

// Invalid endpoints and edited services stay unmanaged.
func (h *hub) recognizeUnit(endpoint, definition string) {
	h.legacy = definition == strings.TrimSpace(h.unit(endpoint, true))
	if h.legacy || definition == strings.TrimSpace(h.unit(endpoint, false)) {
		h.Endpoint, h.State, h.Detail = endpoint, "", ""
	}
}

// hubEndpoint accepts one specific interface address. Unlike a runtime's it
// may be on the LAN: Computers need not be on the tailnet.
func hubEndpoint(listen string) (string, error) {
	endpoint, err := netip.ParseAddrPort(listen)
	addr := endpoint.Addr().Unmap()
	if err != nil || addr.Zone() != "" || addr.IsUnspecified() || addr.IsMulticast() || endpoint.Port() < minPort {
		return "", fmt.Errorf("--listen needs one IP address of this machine and a port from %d, such as 192.168.1.20:7777; nothing was changed", minPort)
	}
	return netip.AddrPortFrom(addr, endpoint.Port()).String(), nil
}

// observe completes State from systemd and the endpoint.
func (in *Installation) observe(ctx context.Context, h *hub) error {
	if h.State == StateAbsent {
		return nil
	}
	if h.State == StateUnmanaged {
		property, err := in.properties(ctx, h.Service)
		if err == nil {
			h.Detail += "; systemd reports it as " + property["ActiveState"]
		}
		return err
	}
	var err error
	h.State, h.Detail, err = in.supervised(ctx, h.Service, h.Endpoint)
	if h.State == StateStopped {
		h.Detail = "start it with: callosum server hub install " + h.User + " --listen " + h.Endpoint
	}
	return err
}

// HubStatus reports the hub of name. It changes nothing and needs no
// privileges.
func (in *Installation) HubStatus(ctx context.Context, name string) (Hub, error) {
	_, h, err := in.findHub(name)
	if err == nil {
		err = in.observe(ctx, &h)
	}
	return h.Hub, err
}

// Hubs reports every user's hub, leaving out users without one.
func (in *Installation) Hubs(ctx context.Context) ([]Hub, error) {
	m, err := in.load()
	if err != nil {
		return nil, err
	}
	var all []Hub
	for _, r := range m.Users {
		h, err := in.hubOf(m, r)
		if err != nil {
			return nil, err
		}
		if h.State == StateAbsent {
			continue
		}
		if err := in.observe(ctx, &h); err != nil {
			return nil, err
		}
		all = append(all, h.Hub)
	}
	return all, nil
}

// InstallHub starts a hub for name on listen, now and at boot, and waits
// until it accepts connections. After a failure what was created stays;
// calling it again finishes. A running hub with this endpoint is left
// running. Another endpoint is refused, since paired Computers dial the old
// one, and so is a definition that is not ours.
func (in *Installation) InstallHub(ctx context.Context, name, listen string) (Hub, error) {
	endpoint, err := hubEndpoint(listen)
	if err != nil {
		return Hub{}, err
	}
	unlock, err := in.lock()
	if err != nil {
		return Hub{}, err
	}
	defer unlock()
	m, h, err := in.findHub(name)
	if err != nil {
		return h.Hub, err
	}
	switch {
	case h.State == StateUnmanaged:
		return h.Hub, fmt.Errorf("%s; to replace it, stop %s, move the file away and install again with the same address; pairings are kept", h.Detail, h.Service)
	case h.State != StateAbsent && h.Endpoint != endpoint:
		return h.Hub, fmt.Errorf("the hub of %s is installed on %s, which paired Computers dial; to move it, uninstall it first; nothing was changed", name, h.Endpoint)
	}
	if err = h.trustService(); err != nil {
		return h.Hub, err
	}
	if _, err = in.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return h.Hub, err
	}
	property, err := in.properties(ctx, h.Service)
	if err != nil {
		return h.Hub, err
	}
	if h.State == StateAbsent && property["LoadState"] != "not-found" {
		return h.Hub, fmt.Errorf("systemd already has a service %s from elsewhere; nothing was changed", h.Service)
	}
	if h.State == StateAbsent || property["ActiveState"] != "active" {
		if err := in.hubConflict(ctx, m, h, endpoint); err != nil {
			return h.Hub, err
		}
	}
	return in.startHub(ctx, h, endpoint)
}

func (in *Installation) startHub(ctx context.Context, h hub, endpoint string) (Hub, error) {
	if err := ctx.Err(); err != nil {
		return h.Hub, err
	}
	if h.State == StateAbsent {
		if err := createFile(h.unitPath, []byte(h.unit(endpoint, false)), 0o644); err != nil {
			return h.Hub, err
		}
		h.Endpoint, h.State, h.Detail = endpoint, "", ""
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", h.Service}} {
		if _, err := in.Run(ctx, "systemctl", args...); err != nil {
			return h.Hub, fmt.Errorf("%s exists but the hub was not started; run the command again to finish: %w", h.unitPath, err)
		}
	}
	return in.awaitHub(ctx, h)
}

// awaitHub waits while a started hub may still come up by itself.
func (in *Installation) awaitHub(ctx context.Context, h hub) (Hub, error) {
	deadline := time.Now().Add(hubStartWait)
	for {
		if err := in.observe(ctx, &h); err != nil {
			return h.Hub, err
		}
		if h.State == StateReady {
			return h.Hub, nil
		}
		if h.State != StateStarting || time.Now().After(deadline) {
			return h.Hub, fmt.Errorf("the hub of %s is installed but %s: %s", h.User, h.State, h.Detail)
		}
		select {
		case <-ctx.Done():
			return h.Hub, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// hubConflict looks for whatever would keep the hub from starting, or that
// it would keep from starting later.
func (in *Installation) hubConflict(ctx context.Context, m manifest, h hub, endpoint string) error {
	for _, r := range m.Users {
		other, err := in.hubOf(m, r)
		if err != nil {
			return err
		}
		if other.owner.Endpoint == endpoint || other.User != h.User && other.Endpoint == endpoint {
			return fmt.Errorf("%s belongs to user %s; choose another port; nothing was changed", endpoint, other.User)
		}
	}
	if inUse(ctx, endpoint) {
		return fmt.Errorf("another program listens on %s; if it is a hub started by hand, stop it first; nothing was changed", endpoint)
	}
	// A hub on another address would still hold the same state directory.
	if _, err := in.runHub(ctx, h, "computers"); err == nil {
		return fmt.Errorf("a hub that %s does not run already uses %s; stop it first; nothing was changed", h.Service, h.stateDir)
	}
	return ctx.Err()
}

func (h *hub) trustService() error {
	if err := trustedExecutable(h.executable); err != nil {
		return err
	}
	if h.legacy {
		if err := trustedExecutable(h.legacyExecutable()); err != nil {
			return fmt.Errorf("legacy hub service needs %s; rerun the server installer: %w", h.legacyExecutable(), err)
		}
	}
	return nil
}

// runHub runs a client command of the hub as the account that owns it: root
// never connects to a socket that the account controls.
func (in *Installation) runHub(ctx context.Context, h hub, verb string, args ...string) ([]byte, error) {
	return in.Run(ctx, "runuser", append([]string{"-u", h.owner.Account, "--",
		"env", "HOME=" + h.owner.Home, "CALLOSUM_HOME=" + h.owner.DataDir,
		h.executable, "computer", "hub", verb, "--state", h.stateDir}, args...)...)
}

// InviteComputer asks name's running hub for a pairing token for a Computer
// called device. The token is a secret: errors never contain it. It works
// with any hub that serves the user's state directory, also an unmanaged one.
func (in *Installation) InviteComputer(ctx context.Context, name, device string) ([]byte, error) {
	if !computerName.MatchString(device) {
		return nil, errors.New("a Computer name is 1 to 63 letters, digits, '.', '_' or '-', starting with a letter or digit; no invitation was issued")
	}
	_, h, err := in.findHub(name)
	if err == nil {
		err = trustedExecutable(h.executable)
	}
	if err != nil {
		return nil, err
	}
	token, err := in.runHub(ctx, h, "pair", "--name", device)
	if err != nil {
		return nil, fmt.Errorf("the hub of %s issued no invitation; check: callosum server hub status %s: %w", name, name, err)
	}
	return token, nil
}

// managedHub returns name's hub if its definition is ours.
func (in *Installation) managedHub(name string) (hub, error) {
	_, h, err := in.findHub(name)
	if err == nil && h.State != "" {
		err = fmt.Errorf("the hub of %s is %s (%s); nothing was changed", name, h.State, h.Detail)
	}
	return h, err
}

// RestartHub restarts or starts name's hub and waits until it accepts
// connections. Unused invitations become invalid.
func (in *Installation) RestartHub(ctx context.Context, name string) (Hub, error) {
	unlock, err := in.lock()
	if err != nil {
		return Hub{}, err
	}
	defer unlock()
	h, err := in.managedHub(name)
	if err == nil {
		err = h.trustService()
	}
	if err != nil {
		return h.Hub, err
	}
	if _, err := in.Run(ctx, "systemctl", "restart", h.Service); err != nil {
		return h.Hub, err
	}
	return in.awaitHub(ctx, h)
}

// UninstallHub stops name's hub and removes its service definition. The
// hub's identity and pairings stay for a later install.
func (in *Installation) UninstallHub(ctx context.Context, name string) (Hub, error) {
	unlock, err := in.lock()
	if err != nil {
		return Hub{}, err
	}
	defer unlock()
	h, err := in.managedHub(name)
	if err != nil {
		return h.Hub, err
	}
	if _, err := in.Run(ctx, "systemctl", "disable", "--now", h.Service); err != nil {
		return h.Hub, err
	}
	if err := os.Remove(h.unitPath); err != nil {
		return h.Hub, err
	}
	if _, err := in.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return h.Hub, fmt.Errorf("the hub is uninstalled, but systemd did not notice; run systemctl daemon-reload: %w", err)
	}
	return h.Hub, nil
}

// HubComputers reports the actual paired Computers, not just listener readiness.
// Query as the owner and decode only inventory data before displaying it.
func (in *Installation) HubComputers(ctx context.Context, name string) ([]computer.ComputerInfo, error) {
	_, h, err := in.findHub(name)
	if err != nil {
		return nil, err
	}
	if err = trustedExecutable(h.executable); err != nil {
		return nil, err
	}
	data, err := in.runHub(ctx, h, "computers")
	if err != nil {
		return nil, fmt.Errorf("cannot list Computers for %s: %w", name, err)
	}
	var peers []computer.ComputerInfo
	if json.Unmarshal(data, &peers) != nil || peers == nil {
		return nil, errors.New("invalid Computer inventory from hub")
	}
	return peers, nil
}
