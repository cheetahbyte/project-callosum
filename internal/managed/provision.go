//go:build darwin || linux

package managed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// environmentTemplate is a new user's environment file.
const environmentTemplate = `# Optional Soma settings of one Callosum user, who can connect Soma from a
# paired Mac instead; that connection replaces these. Only root can read this
# file; systemd passes the values to the service. Restart it after a change.
# Use a token that belongs to this person, never a shared one.
SOMA_URL=
SOMA_UPSTREAM=
SOMA_MODEL=
SOMA_TOKEN=
`

// unitTemplate is a user's service. The host exits when it cannot bind its
// address, so systemd keeps retrying until the tailnet is up; it never binds
// another address. Agents run native commands inside this service: the
// protections limit what they can reach but still let them build and test.
const unitTemplate = `[Unit]
Description=Callosum runtime of {name}
Wants=network-online.target
After=network-online.target tailscaled.service
StartLimitIntervalSec=0

[Service]
Type=exec
User={account}
Group={account}
UMask=0077
WorkingDirectory={workspace}
Environment=HOME={home}
Environment=CALLOSUM_HOME={data}
Environment=SHELL=/bin/sh
EnvironmentFile={credentials}
ExecStart={exe} host serve --listen {endpoint} --socket {socket}
Restart=on-failure
RestartSec=5
KillMode=mixed
OOMPolicy=continue

NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ReadWritePaths={home}
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectProc=invisible
ProtectClock=yes
ProtectHostname=yes
ProtectControlGroups=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native
KeyringMode=private
RemoveIPC=yes

[Install]
WantedBy=multi-user.target
`

func unit(executable string, u User) []byte {
	return []byte(strings.NewReplacer(
		"{name}", u.Name, "{account}", u.Account, "{workspace}", u.Workspace, "{home}", u.Home, "{data}", u.DataDir,
		"{credentials}", u.Credentials, "{exe}", executable, "{endpoint}", u.Endpoint, "{socket}", u.Socket,
	).Replace(unitTemplate))
}

// AddUser provisions and starts a runtime for name. created lists what this
// call made, also when it fails; nothing is rolled back. Calling it again
// for the same name finishes an interrupted attempt with the same port. It
// refuses an account, directory or file that it did not create.
func (in *Installation) AddUser(ctx context.Context, name string) (u User, created []string, err error) {
	if !userName.MatchString(name) {
		return u, nil, errors.New("a user name is 1 to 23 lowercase letters, digits or '-', starting with a letter")
	}
	unlock, err := in.lock()
	if err != nil {
		return u, nil, err
	}
	defer unlock()
	m, err := in.load()
	if err != nil {
		return u, nil, err
	}
	i := m.find(name)
	switch {
	case i >= 0 && m.Users[i].Ready:
		return u, nil, fmt.Errorf("user %q already exists; nothing was changed", name)
	case i < 0:
		if i, err = in.reserve(ctx, &m, name); err != nil {
			return u, nil, err
		}
	}
	u = in.describe(m, m.Users[i])
	created, err = in.provision(ctx, m.Executable, u)
	if err == nil {
		m.Users[i].Ready = true
		err = in.save(m)
	}
	return u, created, err
}

// reserve records name with a port before anything is created for it, so
// that a later call can tell its own leftovers from somebody else's files.
func (in *Installation) reserve(ctx context.Context, m *manifest, name string) (int, error) {
	port := m.FirstPort
	for _, other := range m.Users {
		port = max(port, other.Port+1)
	}
	for port <= maxPort && inUse(ctx, net.JoinHostPort(m.Address, strconv.Itoa(port))) {
		port++
	}
	if port > maxPort {
		return 0, errors.New("no port is left to assign")
	}
	added := record{Name: name, Port: port}
	u := in.describe(*m, added)
	_, exists, err := in.Lookup(u.Account)
	if err != nil {
		return 0, err
	}
	if exists {
		return 0, fmt.Errorf("the account %s already exists and was not created here; nothing was changed", u.Account)
	}
	for _, path := range []string{u.Home, u.Credentials, in.unitPath(u)} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("%s already exists or cannot be inspected; nothing was changed", path)
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.Users = append(m.Users, added)
	return len(m.Users) - 1, in.save(*m)
}

// inUse reports whether another service has the endpoint. An address that
// is not up yet does not count.
func inUse(ctx context.Context, endpoint string) bool {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", endpoint)
	if err == nil {
		_ = ln.Close()
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

// provision performs every step that is still missing. Cancellation takes
// effect between steps, never in the middle of one.
func (in *Installation) provision(ctx context.Context, executable string, u User) (created []string, err error) {
	var account Account
	for _, step := range []func() (string, error){
		func() (string, error) { return in.ensureAccount(ctx, u, &account) },
		func() (string, error) { return "", ensureDir(in.StateDir, 0o711) },
		func() (string, error) { return ensureHome(u, account) },
		func() (string, error) { return "", ensureDir(filepath.Dir(u.Credentials), 0o700) },
		func() (string, error) {
			err := createFile(u.Credentials, []byte(environmentTemplate), 0o600)
			switch {
			case errors.Is(err, fs.ErrExist):
				return "", nil // an earlier attempt made it; it may hold settings by now
			case err != nil:
				return "", err
			}
			return u.Credentials, nil
		},
		func() (string, error) { return ensureUnit(in.unitPath(u), unit(executable, u)) },
		func() (string, error) {
			_, err := in.Run(ctx, "systemctl", "daemon-reload")
			return "", err
		},
		func() (string, error) {
			_, err := in.Run(ctx, "systemctl", "enable", "--now", u.Service)
			return "", err
		},
	} {
		if err := ctx.Err(); err != nil {
			return created, err
		}
		made, err := step()
		if made != "" {
			created = append(created, made)
		}
		if err != nil {
			return created, err
		}
	}
	return created, nil
}

func (in *Installation) ensureAccount(ctx context.Context, u User, account *Account) (string, error) {
	found, exists, err := in.Lookup(u.Account)
	if err != nil {
		return "", err
	}
	made := ""
	if !exists {
		if _, err = in.Run(ctx, "useradd", "--system", "--user-group", "--no-create-home",
			"--home-dir", u.Home, "--shell", "/usr/sbin/nologin", u.Account); err != nil {
			return "", err
		}
		made = "account " + u.Account
		if found, exists, err = in.Lookup(u.Account); err != nil {
			return made, err
		}
		if !exists {
			return made, fmt.Errorf("useradd reported success but there is no account %s", u.Account)
		}
	}
	*account = found
	return made, nil
}

// ensureHome creates the user's private directories. The home is handed
// over last: until then only root can enter it, and afterwards root changes
// nothing below it, where the account could plant links.
func ensureHome(u User, account Account) (string, error) {
	made := u.Home
	if err := os.Mkdir(u.Home, 0o700); errors.Is(err, fs.ErrExist) {
		made = ""
	} else if err != nil {
		return "", err
	}
	info, err := os.Lstat(u.Home)
	if err != nil {
		return "", err
	}
	uid, ok := owner(info)
	if !ok || !info.IsDir() || info.Mode().Perm() != 0o700 || uid != os.Geteuid() && uid != account.UID {
		return "", fmt.Errorf("%s is not a private directory of %s", u.Home, u.Account)
	}
	if uid != os.Geteuid() {
		return made, nil // already handed over
	}
	for _, dir := range []string{u.DataDir, u.Workspace, filepath.Dir(u.Socket)} {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		if err := os.Lchown(dir, account.UID, account.GID); err != nil {
			return "", err
		}
	}
	return made, os.Lchown(u.Home, account.UID, account.GID)
}

func ensureUnit(path string, content []byte) (string, error) {
	err := createFile(path, content, 0o644)
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	existing, err := os.ReadFile(path) //nolint:gosec // The path is in the administrator's unit directory.
	if err != nil {
		return "", err
	}
	if string(existing) != string(content) {
		return "", fmt.Errorf("%s was changed since it was created; it was left as it is", path)
	}
	return "", nil
}

func (in *Installation) unitPath(u User) string { return filepath.Join(in.UnitDir, u.Service) }

// lock keeps administrators from provisioning at the same time.
func (in *Installation) lock() (unlock func(), err error) {
	dir, err := os.Open(in.ConfigDir)
	if errors.Is(err, fs.ErrNotExist) {
		_, err = in.load() // words the missing installation
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = dir.Close()
		return nil, errors.New("another callosum server command is changing this installation; try again when it is done")
	}
	return func() { _ = dir.Close() }, nil
}
