//go:build darwin || linux

// Package managed provisions independent personal runtimes on one Linux
// machine and leaves their supervision to systemd.
//
// Each person gets a dedicated system account, a private directory, a
// credentials file only root can read, a stable port and one service. The
// package runs only while an administrator uses it: there is no management
// daemon, and it never reads conversations. It never replaces anything it
// finds, and deletes only a Computer hub's service definition, on request.
package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
)

// Installation is where personal runtimes are provisioned.
type Installation struct {
	// ConfigDir holds the manifest and the credentials files, StateDir each
	// person's private directory and UnitDir the service definitions.
	ConfigDir, StateDir, UnitDir string
	// Executable is the callosum binary the services run.
	Executable string
	// Run executes an administrative command and returns its stdout.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Lookup finds a local account; false means there is none.
	Lookup func(account string) (Account, bool, error)
}

// Account is the numeric identity of a system account.
type Account struct{ UID, GID int }

// User is a person's runtime on this machine.
type User struct {
	Name, Account, Service string
	Endpoint               string // the listen address, HOST:PORT
	Home                   string // private to Account
	DataDir                string // the runtime's CALLOSUM_HOME
	Workspace              string
	Socket                 string // its directory also keeps the certificate and pairings
	Credentials            string // the environment file only root can read
}

// manifest is the stored record of an installation. It holds no secrets.
type manifest struct {
	Address    string   `json:"address"`
	FirstPort  int      `json:"first_port"`
	Executable string   `json:"executable"`
	Users      []record `json:"users"`
}

// record is one provisioned person. Ready is false until every step of
// provisioning succeeded once.
type record struct {
	Name  string `json:"name"`
	Port  int    `json:"port"`
	Ready bool   `json:"ready"`
}

const (
	minPort = 1024
	maxPort = 65535
)

// Tailscale assigns node addresses from these two ranges only.
var tailnet = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd7a:115c:a1e0::/48"),
}

// userName keeps account names within Linux's 32 bytes.
var userName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,22}$`)

// safePath matches paths that need no quoting in a service definition.
var safePath = regexp.MustCompile(`^/[A-Za-z0-9/._+-]+$`)

// Init records the address every runtime listens on and the first port to
// assign. It refuses to change an existing installation.
func (in *Installation) Init(ctx context.Context, address string, firstPort int) error {
	if err := validAddress(address); err != nil {
		return err
	}
	if firstPort < minPort || firstPort > maxPort {
		return fmt.Errorf("the first port must be from %d to %d", minPort, maxPort)
	}
	for _, path := range []string{in.ConfigDir, in.StateDir, in.UnitDir, in.Executable} {
		if !safePath.MatchString(path) {
			return fmt.Errorf("the path %q must be absolute, without spaces or special characters", path)
		}
	}
	if err := trustedExecutable(in.Executable); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ensureDir(in.ConfigDir, 0o755); err != nil {
		return err
	}
	data, err := encode(manifest{Address: address, FirstPort: firstPort, Executable: in.Executable, Users: []record{}})
	if err != nil {
		return err
	}
	err = createFile(in.manifestPath(), data, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("managed hosting is already initialized in %s; nothing was changed", in.ConfigDir)
	}
	return err
}

func (in *Installation) manifestPath() string { return filepath.Join(in.ConfigDir, "managed.json") }

// validAddress accepts a literal Tailscale address, or loopback for a
// trial. Anything else could expose a runtime on the ordinary network.
func validAddress(address string) error {
	ip, err := netip.ParseAddr(address)
	if err == nil && ip.Zone() == "" {
		if ip.IsLoopback() {
			return nil
		}
		for _, prefix := range tailnet {
			if prefix.Contains(ip) {
				return nil
			}
		}
	}
	return errors.New("the address must be this machine's Tailscale IP address, as printed by: tailscale ip -4")
}

func encode(m manifest) ([]byte, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	return append(data, '\n'), err
}

// load reads and validates the manifest: root acts on what it names.
func (in *Installation) load() (manifest, error) {
	var m manifest
	info, err := os.Lstat(in.manifestPath())
	if errors.Is(err, fs.ErrNotExist) {
		return m, errors.New("managed hosting is not initialized; run: callosum server init --address TAILSCALE_IP")
	}
	if err != nil {
		return m, err
	}
	if !info.Mode().IsRegular() || !administrative(info) {
		return m, fmt.Errorf("%s must be a regular file only the administrator can change", in.manifestPath())
	}
	data, err := os.ReadFile(in.manifestPath())
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("read %s: %w", in.manifestPath(), err)
	}
	names, ports := map[string]bool{}, map[int]bool{}
	valid := validAddress(m.Address) == nil && safePath.MatchString(m.Executable) && m.FirstPort >= minPort
	for _, u := range m.Users {
		valid = valid && userName.MatchString(u.Name) && !names[u.Name] && u.Port >= m.FirstPort && u.Port <= maxPort && !ports[u.Port]
		names[u.Name], ports[u.Port] = true, true
	}
	if !valid {
		return m, fmt.Errorf("%s is not valid; restore it from a backup", in.manifestPath())
	}
	return m, nil
}

func (in *Installation) save(m manifest) error {
	data, err := encode(m)
	if err != nil {
		return err
	}
	return replaceFile(in.manifestPath(), data, 0o644)
}

// find returns the index of the user called name, or -1.
func (m manifest) find(name string) int {
	return slices.IndexFunc(m.Users, func(u record) bool { return u.Name == name })
}

// describe derives everything about a user from its record.
func (in *Installation) describe(m manifest, u record) User {
	account := "callosum-" + u.Name
	home := filepath.Join(in.StateDir, u.Name)
	return User{
		Name: u.Name, Account: account, Service: account + ".service",
		Endpoint:    net.JoinHostPort(m.Address, strconv.Itoa(u.Port)),
		Home:        home,
		DataDir:     filepath.Join(home, ".callosum"),
		Workspace:   filepath.Join(home, "workspace"),
		Socket:      filepath.Join(home, "host", "callosum.sock"),
		Credentials: filepath.Join(in.ConfigDir, "credentials", u.Name+".env"),
	}
}
