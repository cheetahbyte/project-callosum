//go:build darwin || linux

package managed_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/managed"
)

// newInstallation is an installation whose directories are all temporary.
func newInstallation(t *testing.T) *managed.Installation {
	t.Helper()
	root := t.TempDir()
	exe := filepath.Join(root, "callosum")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // The fixture executable must be executable.
		t.Fatal(err)
	}
	in := &managed.Installation{
		ConfigDir:  filepath.Join(root, "etc"),
		StateDir:   filepath.Join(root, "var"),
		UnitDir:    filepath.Join(root, "units"),
		Executable: exe,
	}
	if err := os.Mkdir(in.UnitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return in
}

// machine stands in for the account database and systemd, the two parts of
// a Linux host a test must not touch.
type machine struct {
	accounts map[string]bool
	services map[string]string // unit name to its `systemctl show` properties
	invite   func(args []string) ([]byte, error)
	fail     string               // the command that fails, such as "systemctl enable"
	started  func(service string) // when set, called as a service starts
	ran      []string             // commands so far, queries left out
}

func (m *machine) lookup(account string) (managed.Account, bool, error) {
	// Only root may give files away, so every account is the test's own.
	return managed.Account{UID: os.Getuid(), GID: os.Getgid()}, m.accounts[account], nil
}

func (m *machine) run(_ context.Context, name string, args ...string) ([]byte, error) {
	command := name
	if name == "systemctl" {
		command += " " + args[0]
	}
	if command == m.fail {
		return nil, errors.New(command + " failed")
	}
	if command != "systemctl show" {
		m.ran = append(m.ran, command)
	}
	switch command {
	case "useradd":
		m.accounts[args[len(args)-1]] = true
	case "systemctl daemon-reload":
	case "systemctl enable", "systemctl restart":
		service := args[len(args)-1]
		was := m.services[service]
		m.services[service] = "LoadState=loaded\nActiveState=active\nSubState=running\n"
		if m.started != nil && was != m.services[service] {
			m.started(service)
		}
	case "systemctl disable":
		delete(m.services, args[len(args)-1])
	case "systemctl show":
		if shown, ok := m.services[args[len(args)-1]]; ok {
			return []byte(shown), nil
		}
		return []byte("LoadState=not-found\nActiveState=inactive\nSubState=dead\n"), nil
	case "runuser":
		return m.invite(args)
	default:
		return nil, errors.New("unexpected command " + command)
	}
	return nil, nil
}

// initialized is an installation on loopback with its stand-in machine.
func initialized(t *testing.T) (*managed.Installation, *machine) {
	t.Helper()
	in, m := newInstallation(t), &machine{accounts: map[string]bool{}, services: map[string]string{}}
	in.Run, in.Lookup = m.run, m.lookup
	if err := in.Init(t.Context(), "127.0.0.1", 18443); err != nil {
		t.Fatal(err)
	}
	return in, m
}

func add(t *testing.T, in *managed.Installation, name string) managed.User {
	t.Helper()
	u, created, err := in.AddUser(t.Context(), name)
	if err != nil {
		t.Fatalf("add %s: %v (created %v)", name, err, created)
	}
	return u
}

// tree maps every path below dirs to its mode and content.
func tree(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			files[path] = info.Mode().String()
			if info.Mode().IsRegular() {
				data, err := os.ReadFile(path) //nolint:gosec // The path is inside the test's own directory.
				files[path] += string(data)
				return err
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func TestInitAcceptsOnlyAnExplicitPrivateAddress(t *testing.T) {
	for _, address := range []string{"", "0.0.0.0", "::", "192.168.1.10", "203.0.113.7", "mini.example", "100.64.0.1:8443", "100.128.0.1"} {
		in := newInstallation(t)
		if err := in.Init(t.Context(), address, 8443); err == nil {
			t.Errorf("address %q was accepted", address)
		}
		if _, err := os.Lstat(in.ConfigDir); !os.IsNotExist(err) {
			t.Errorf("address %q: refusal left %s behind", address, in.ConfigDir)
		}
	}
	for _, address := range []string{"100.101.102.103", "fd7a:115c:a1e0::1", "127.0.0.1"} {
		if err := newInstallation(t).Init(t.Context(), address, 8443); err != nil {
			t.Errorf("address %q: %v", address, err)
		}
	}
}

func TestInitNeverReplacesAnInstallation(t *testing.T) {
	in := newInstallation(t)
	if err := in.Init(t.Context(), "100.101.102.103", 8443); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(in.ConfigDir, "managed.json")
	before, err := os.ReadFile(path) //nolint:gosec // The path is inside the test's own directory.
	if err != nil {
		t.Fatal(err)
	}
	if err = in.Init(t.Context(), "100.101.102.104", 9000); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("second init: %v", err)
	}
	after, err := os.ReadFile(path) //nolint:gosec // The path is inside the test's own directory.
	if err != nil || string(after) != string(before) {
		t.Errorf("second init changed the installation: %v\n%s", err, after)
	}
}

func TestTwoUsersShareNothingPrivate(t *testing.T) {
	in, m := initialized(t)
	ada, ben := add(t, in, "ada"), add(t, in, "ben")
	if ada.Account == ben.Account || ada.Endpoint == ben.Endpoint || ada.Home == ben.Home || ada.Socket == ben.Socket || ada.Credentials == ben.Credentials {
		t.Fatalf("users share an identity: %+v %+v", ada, ben)
	}
	if !m.accounts[ada.Account] || !m.accounts[ben.Account] {
		t.Errorf("accounts = %v", m.accounts)
	}
	for _, u := range []managed.User{ada, ben} {
		for path, want := range map[string]fs.FileMode{
			u.Home: 0o700, u.DataDir: 0o700, u.Workspace: 0o700, filepath.Dir(u.Socket): 0o700,
			u.Credentials: 0o600, filepath.Dir(u.Credentials): 0o700,
		} {
			if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: want mode %#o, got %v, %v", path, want, info, err)
			}
		}
		// Pins and pairings live beside the socket, so it must outlast a reboot.
		if !strings.HasPrefix(u.Socket, u.Home+"/") {
			t.Errorf("socket %s is outside %s", u.Socket, u.Home)
		}
	}
}

func TestServiceRunsUnprivilegedOnItsOwnEndpoint(t *testing.T) {
	in, _ := initialized(t)
	ada, ben := add(t, in, "ada"), add(t, in, "ben")
	data, err := os.ReadFile(filepath.Join(in.UnitDir, ada.Service))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for _, want := range []string{
		"User=callosum-ada", "Group=callosum-ada", "UMask=0077",
		"WorkingDirectory=" + ada.Workspace,
		"Environment=HOME=" + ada.Home,
		"Environment=CALLOSUM_HOME=" + ada.DataDir,
		"EnvironmentFile=" + ada.Credentials,
		"ExecStart=" + in.Executable + " host serve --listen " + ada.Endpoint + " --socket " + ada.Socket,
		"Restart=on-failure", "StartLimitIntervalSec=0", "WantedBy=multi-user.target",
		"NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectSystem=strict", "ProtectHome=yes",
		"PrivateTmp=yes", "ProtectProc=invisible", "ReadWritePaths=" + ada.Home,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing %q in\n%s", want, data)
		}
	}
	if strings.Contains(string(data), ben.Home) || strings.Contains(string(data), "SOMA_TOKEN") {
		t.Errorf("the service names another user or a token:\n%s", data)
	}
}

func TestInterruptedUserLeavesOthersUnchangedAndCanBeFinished(t *testing.T) {
	for _, step := range []string{"useradd", "systemctl daemon-reload", "systemctl enable"} {
		t.Run(step, func(t *testing.T) {
			in, m := initialized(t)
			users := []managed.User{add(t, in, "ada"), add(t, in, "ben")}
			var before []map[string]string
			for _, u := range users {
				before = append(before, tree(t, u.Home, u.Credentials, filepath.Join(in.UnitDir, u.Service)))
			}
			m.fail = step
			cleo, created, err := in.AddUser(t.Context(), "cleo")
			if err == nil {
				t.Fatal("the failure was not reported")
			}
			if _, err := in.Invite(t.Context(), "cleo", "mac"); err == nil {
				t.Error("an unfinished user was invited")
			}
			if step == "systemctl enable" && !slices.Contains(created, cleo.Home) {
				t.Errorf("created = %v, want it to name %s", created, cleo.Home)
			}
			m.fail = ""
			if again := add(t, in, "cleo"); again != cleo {
				t.Errorf("finished as %+v, began as %+v", again, cleo)
			}
			for i, u := range users {
				if now := tree(t, u.Home, u.Credentials, filepath.Join(in.UnitDir, u.Service)); !maps.Equal(now, before[i]) {
					t.Errorf("%s changed", u.Name)
				}
			}
		})
	}
}

func TestAddUserRefusesWhatItDidNotCreate(t *testing.T) {
	for name, occupy := range map[string]func(in *managed.Installation, m *machine) string{
		"account": func(_ *managed.Installation, m *machine) string {
			m.accounts["callosum-ada"] = true
			return ""
		},
		"home": func(in *managed.Installation, _ *machine) string { return filepath.Join(in.StateDir, "ada") },
		"service": func(in *managed.Installation, _ *machine) string {
			return filepath.Join(in.UnitDir, "callosum-ada.service")
		},
	} {
		t.Run(name, func(t *testing.T) {
			in, m := initialized(t)
			if path := occupy(in, m); path != "" {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			before := tree(t, filepath.Dir(in.ConfigDir))
			if _, created, err := in.AddUser(t.Context(), "ada"); err == nil || len(created) != 0 {
				t.Fatalf("created %v, err %v", created, err)
			}
			if after := tree(t, filepath.Dir(in.ConfigDir)); !maps.Equal(after, before) {
				t.Errorf("the refusal changed files:\n%v\n%v", before, after)
			}
		})
	}
}

func TestAddUserRefusesUnsafeAndRepeatedNames(t *testing.T) {
	in, _ := initialized(t)
	for _, name := range []string{"", "-x", "Ada", "../ada", "a b", "ada\nUser=root", "root%h", strings.Repeat("a", 24)} {
		if _, _, err := in.AddUser(t.Context(), name); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	add(t, in, "ada")
	if _, _, err := in.AddUser(t.Context(), "ada"); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("repeated name: %v", err)
	}
}

// listen serves u's endpoint until the test ends.
func listen(t *testing.T, u managed.User) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", u.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
}

func TestStatusReportsEachServiceSeparately(t *testing.T) {
	const loaded = "LoadState=loaded\n"
	for _, tc := range []struct {
		name, shown string
		listening   bool
		want        string
	}{
		{"serving", loaded + "ActiveState=active\nSubState=running\n", true, "ready"},
		{"not listening yet", loaded + "ActiveState=active\nSubState=running\n", false, "starting"},
		{"address unavailable", loaded + "ActiveState=activating\nSubState=auto-restart\n", false, "retrying"},
		{"stopped", loaded + "ActiveState=inactive\nSubState=dead\n", false, "stopped"},
		{"another program has the port", loaded + "ActiveState=inactive\nSubState=dead\n", true, "stopped"},
		{"failed", loaded + "ActiveState=failed\nSubState=failed\n", false, "failed"},
		{"definition removed", "LoadState=not-found\nActiveState=inactive\nSubState=dead\n", false, "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, m := initialized(t)
			ada, ben := add(t, in, "ada"), add(t, in, "ben")
			m.services[ada.Service] = tc.shown
			if tc.listening {
				listen(t, ada)
			}
			listen(t, ben)
			got, err := in.Status(t.Context())
			if err != nil || len(got) != 2 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if got[0].User != ada || got[0].State != tc.want || (got[0].Detail == "") != (tc.want == "ready") {
				t.Errorf("ada = %+v, want %s", got[0], tc.want)
			}
			if got[1].User != ben || got[1].State != "ready" {
				t.Errorf("ben = %+v, want ready", got[1])
			}
		})
	}
	t.Run("unfinished", func(t *testing.T) {
		in, m := initialized(t)
		m.fail = "useradd"
		if _, _, err := in.AddUser(t.Context(), "ada"); err == nil {
			t.Fatal("useradd did not fail")
		}
		if got, err := in.Status(t.Context()); err != nil || len(got) != 1 || got[0].State != "incomplete" {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestInviteAsksTheSelectedRuntimeAsItsOwnAccount(t *testing.T) {
	in, m := initialized(t)
	ada, ben := add(t, in, "ada"), add(t, in, "ben")
	listen(t, ada)
	listen(t, ben)
	var asked []string
	m.invite = func(args []string) ([]byte, error) {
		asked = args
		return []byte("invitation\n"), nil
	}
	got, err := in.Invite(t.Context(), "ben", "mac")
	if err != nil || string(got) != "invitation\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	want := []string{"-u", ben.Account, "--", "env", "HOME=" + ben.Home, "CALLOSUM_HOME=" + ben.DataDir,
		in.Executable, "device", "invite", "--socket", ben.Socket, "mac"}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestNoInvitationWithoutAReadyRuntime(t *testing.T) {
	in, m := initialized(t)
	ada, ben := add(t, in, "ada"), add(t, in, "ben")
	listen(t, ada)
	asked := 0
	m.invite = func([]string) ([]byte, error) {
		asked++
		return []byte("secret"), errors.New("the host refused")
	}
	for name, args := range map[string][2]string{
		"unknown user": {"cleo", "mac"}, "not listening": {ben.Name, "mac"},
		"option as device": {"ada", "--socket"}, "blank device": {"ada", ""}, "device with a line break": {"ada", "a\nb"},
	} {
		if got, err := in.Invite(t.Context(), args[0], args[1]); err == nil || len(got) != 0 {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	if asked != 0 {
		t.Errorf("a runtime was asked %d times", asked)
	}
	if got, err := in.Invite(t.Context(), "ada", "mac"); err == nil || len(got) != 0 || strings.Contains(err.Error(), "secret") {
		t.Errorf("refused invitation: got %q, %v", got, err)
	}
}

func TestInitRefusesAnExecutableOthersCanReplace(t *testing.T) {
	in := newInstallation(t)
	if err := os.Chmod(in.Executable, 0o777); err != nil { //nolint:gosec // The unsafe mode is what the test refuses.
		t.Fatal(err)
	}
	if err := in.Init(t.Context(), "127.0.0.1", 8443); err == nil || !strings.Contains(err.Error(), "replaced") {
		t.Errorf("err = %v", err)
	}
}

func TestPortsSkipOtherServicesAndStayAssigned(t *testing.T) {
	in, _ := initialized(t)
	listen(t, managed.User{Endpoint: "127.0.0.1:18443"})
	ada := add(t, in, "ada")
	if ada.Endpoint != "127.0.0.1:18444" {
		t.Errorf("ada has %s, want the first free port 18444", ada.Endpoint)
	}
	if ben := add(t, in, "ben"); ben.Endpoint != "127.0.0.1:18445" {
		t.Errorf("ben has %s, want 18445: ada keeps hers also while nothing listens on it", ben.Endpoint)
	}
}

func TestCancellationStopsBetweenStepsAndReportsWhatExists(t *testing.T) {
	in, m := initialized(t)
	ctx, cancel := context.WithCancel(t.Context())
	in.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		defer cancel() // the interrupt arrives during useradd
		return m.run(ctx, name, args...)
	}
	_, created, err := in.AddUser(ctx, "ada")
	if !errors.Is(err, context.Canceled) || !slices.Equal(created, []string{"account callosum-ada"}) {
		t.Errorf("created %v, err %v", created, err)
	}
	if len(m.services) != 0 {
		t.Errorf("a service was started after the interrupt: %v", m.services)
	}
}
