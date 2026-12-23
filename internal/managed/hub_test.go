//go:build darwin || linux

package managed_test

import (
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/managed"
)

const retrying = "LoadState=loaded\nActiveState=activating\nSubState=auto-restart\n"

// withHubs is an installation with the user ada, where starting a hub makes
// something listen on the endpoint in its definition.
func withHubs(t *testing.T) (*managed.Installation, *machine) {
	t.Helper()
	in, m := initialized(t)
	exe := filepath.Join(filepath.Dir(in.Executable), "callosum-computer")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // The fixture executable must be executable.
		t.Fatal(err)
	}
	add(t, in, "ada")
	m.invite = func([]string) ([]byte, error) { return nil, errors.New("no hub") }
	m.started = func(service string) {
		data, err := os.ReadFile(filepath.Join(in.UnitDir, service)) //nolint:gosec // The path is inside the test's own directory.
		if err != nil {
			t.Fatal(err)
		}
		if _, after, ok := strings.Cut(string(data), "runtime serve --state "); ok {
			_, endpoint, _ := strings.Cut(strings.SplitN(after, "\n", 2)[0], " --listen ")
			listen(t, managed.User{Endpoint: endpoint})
		}
	}
	return in, m
}

func freeEndpoint(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// documentedHub is the unit that the operator guide had people write.
func documentedHub(in *managed.Installation, endpoint string) string {
	return `[Unit]
Description=Callosum Computer hub for ada
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=exec
User=callosum-ada
Group=callosum-ada
WorkingDirectory=` + in.StateDir + `/ada
ExecStart=` + filepath.Dir(in.Executable) + `/callosum-computer runtime serve --state ` + in.StateDir + `/ada/.callosum/computers --listen ` + endpoint + `
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=` + in.StateDir + `/ada/.callosum
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=30

[Install]
WantedBy=multi-user.target
`
}

func hubUnit(in *managed.Installation) string {
	return filepath.Join(in.UnitDir, "callosum-computer@ada.service")
}

// manualUnit is where the operator guide had people put it.
func manualUnit(in *managed.Installation) string {
	return filepath.Join(in.UnitDir, "callosum-hub-ada.service")
}

func writeUnit(t *testing.T, in *managed.Installation, content string) {
	t.Helper()
	if err := os.WriteFile(manualUnit(in), []byte(content), 0o644); err != nil { //nolint:gosec // Service definitions are world-readable.
		t.Fatal(err)
	}
}

func TestHubLifecycleKeepsPairings(t *testing.T) {
	in, m := withHubs(t)
	endpoint := freeEndpoint(t)
	if h, err := in.HubStatus(t.Context(), "ada"); err != nil || h.State != managed.StateAbsent {
		t.Fatalf("before: %+v, %v", h, err)
	}
	h, err := in.InstallHub(t.Context(), "ada", endpoint)
	if err != nil || h.State != managed.StateReady || h.Endpoint != endpoint {
		t.Fatalf("install: %+v, %v", h, err)
	}
	if data, err := os.ReadFile(hubUnit(in)); err != nil || string(data) != documentedHub(in, endpoint) {
		t.Fatalf("definition: %v\n%s", err, data)
	}
	if all, err := in.Hubs(t.Context()); err != nil || !slices.Equal(all, []managed.Hub{h}) {
		t.Errorf("list: %+v, %v", all, err)
	}
	if _, err := in.InstallHub(t.Context(), "ada", freeEndpoint(t)); err == nil || !strings.Contains(err.Error(), endpoint) {
		t.Errorf("moving a hub: %v", err)
	}
	if again, err := in.RestartHub(t.Context(), "ada"); err != nil || again != h {
		t.Errorf("restart: %+v, %v", again, err)
	}
	pairing := filepath.Join(in.StateDir, "ada", ".callosum", "computers")
	if err := os.Mkdir(pairing, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := in.UninstallHub(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(hubUnit(in)); !os.IsNotExist(err) || m.services[h.Service] != "" {
		t.Errorf("the service is still there: %v, %q", err, m.services[h.Service])
	}
	if _, err := os.Lstat(pairing); err != nil {
		t.Errorf("pairings: %v", err)
	}
	if m.services["callosum-ada.service"] == "" {
		t.Error("the runtime was affected")
	}
}

func TestHubFromTheGuideIsRecognizedWithoutARestart(t *testing.T) {
	in, m := withHubs(t)
	endpoint := freeEndpoint(t)
	writeUnit(t, in, documentedHub(in, endpoint)+"\n")
	listen(t, managed.User{Endpoint: endpoint})
	m.services["callosum-hub-ada.service"] = "LoadState=loaded\nActiveState=active\nSubState=running\n"
	m.started = nil
	before := tree(t, in.UnitDir)
	if h, err := in.InstallHub(t.Context(), "ada", endpoint); err != nil || h.State != managed.StateReady || h.Service != "callosum-hub-ada.service" {
		t.Fatalf("install: %+v, %v", h, err)
	}
	if !maps.Equal(tree(t, in.UnitDir), before) {
		t.Error("the definition changed")
	}
	if slices.Contains(m.ran, "systemctl restart") {
		t.Error("the hub was restarted")
	}
	if _, _, err := in.AddUser(t.Context(), "hub-ada"); err == nil || !strings.Contains(err.Error(), manualUnit(in)) {
		t.Errorf("a runtime with the name of the hub's service: %v", err)
	}
	m.started = func(string) {}
	if _, err := in.UninstallHub(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(manualUnit(in)); !os.IsNotExist(err) {
		t.Errorf("uninstall left the definition: %v", err)
	}
}

func TestHubNeverTouchesAnEditedDefinition(t *testing.T) {
	in, m := withHubs(t)
	endpoint := freeEndpoint(t)
	writeUnit(t, in, strings.Replace(documentedHub(in, endpoint), "RestartSec=30", "RestartSec=5", 1))
	m.services["callosum-hub-ada.service"] = "LoadState=loaded\nActiveState=active\nSubState=running\n"
	before := tree(t, filepath.Dir(in.ConfigDir))
	m.ran = nil
	_, installErr := in.InstallHub(t.Context(), "ada", endpoint)
	_, restartErr := in.RestartHub(t.Context(), "ada")
	_, uninstallErr := in.UninstallHub(t.Context(), "ada")
	for action, err := range map[string]error{"install": installErr, "restart": restartErr, "uninstall": uninstallErr} {
		if err == nil || !strings.Contains(err.Error(), manualUnit(in)) {
			t.Errorf("%s: %v", action, err)
		}
	}
	if len(m.ran) != 0 || !maps.Equal(tree(t, filepath.Dir(in.ConfigDir)), before) {
		t.Errorf("something changed; ran %v", m.ran)
	}
	h, err := in.HubStatus(t.Context(), "ada")
	if err != nil || h.State != managed.StateUnmanaged || !strings.Contains(h.Detail, "active") {
		t.Errorf("status: %+v, %v", h, err)
	}
	// Its hub still serves the same state directory, so it can be used.
	m.invite = func([]string) ([]byte, error) { return []byte("token\n"), nil }
	if got, err := in.InviteComputer(t.Context(), "ada", "mini"); err != nil || string(got) != "token\n" {
		t.Errorf("invite: %q, %v", got, err)
	}
}

func TestHubInstallRefusesConflictsAndChangesNothing(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, in *managed.Installation, m *machine) (user, listen string){
		"every interface": func(*testing.T, *managed.Installation, *machine) (string, string) { return "ada", "0.0.0.0:7777" },
		"host name":       func(*testing.T, *managed.Installation, *machine) (string, string) { return "ada", "mini:7777" },
		"privileged port": func(*testing.T, *managed.Installation, *machine) (string, string) { return "ada", "127.0.0.1:80" },
		"unknown user": func(t *testing.T, _ *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			return "ben", freeEndpoint(t)
		},
		"unfinished user": func(t *testing.T, in *managed.Installation, m *machine) (string, string) {
			t.Helper()
			m.fail = "useradd"
			if _, _, err := in.AddUser(t.Context(), "ben"); err == nil {
				t.Fatal("useradd did not fail")
			}
			m.fail = ""
			return "ben", freeEndpoint(t)
		},
		"port of a runtime": func(*testing.T, *managed.Installation, *machine) (string, string) {
			return "ada", "127.0.0.1:18443"
		},
		"port of a stopped hub": func(t *testing.T, in *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			endpoint := freeEndpoint(t)
			writeUnit(t, in, documentedHub(in, endpoint))
			add(t, in, "ben")
			return "ben", endpoint
		},
		"port in use": func(t *testing.T, _ *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			endpoint := freeEndpoint(t)
			listen(t, managed.User{Endpoint: endpoint})
			return "ada", endpoint
		},
		"foreground hub elsewhere": func(t *testing.T, _ *managed.Installation, m *machine) (string, string) {
			t.Helper()
			m.invite = func([]string) ([]byte, error) { return []byte("[]\n"), nil }
			return "ada", freeEndpoint(t)
		},
		"unit from a package": func(t *testing.T, _ *managed.Installation, m *machine) (string, string) {
			t.Helper()
			m.services["callosum-computer@ada.service"] = "LoadState=loaded\nActiveState=inactive\n"
			return "ada", freeEndpoint(t)
		},
		"two definitions": func(t *testing.T, in *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			endpoint := freeEndpoint(t)
			writeUnit(t, in, documentedHub(in, endpoint))
			if err := os.Link(manualUnit(in), hubUnit(in)); err != nil {
				t.Fatal(err)
			}
			return "ada", endpoint
		},
		"replaceable executable": func(t *testing.T, in *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			if err := os.Chmod(filepath.Join(filepath.Dir(in.Executable), "callosum-computer"), 0o777); err != nil { //nolint:gosec // The unsafe mode is what the test refuses.
				t.Fatal(err)
			}
			return "ada", freeEndpoint(t)
		},
		"linked definition": func(t *testing.T, in *managed.Installation, _ *machine) (string, string) {
			t.Helper()
			if err := os.Symlink("/dev/null", hubUnit(in)); err != nil {
				t.Fatal(err)
			}
			return "ada", freeEndpoint(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			in, m := withHubs(t)
			user, endpoint := prepare(t, in, m)
			before := tree(t, filepath.Dir(in.ConfigDir))
			m.ran = nil
			if h, err := in.InstallHub(t.Context(), user, endpoint); err == nil {
				t.Fatalf("installed %+v", h)
			}
			if slices.Contains(m.ran, "systemctl enable") || !maps.Equal(tree(t, filepath.Dir(in.ConfigDir)), before) {
				t.Errorf("the refusal changed something; ran %v", m.ran)
			}
		})
	}
}

func TestHubAndTheRuntimeOfASimilarlyNamedUserStaySeparate(t *testing.T) {
	in, m := withHubs(t)
	runtime := add(t, in, "hub-ada") // its service is callosum-hub-ada.service
	before := tree(t, filepath.Join(in.UnitDir, runtime.Service))
	h, err := in.InstallHub(t.Context(), "ada", freeEndpoint(t))
	if err != nil || h.State != managed.StateReady || h.Service == runtime.Service {
		t.Fatalf("install: %+v, %v", h, err)
	}
	if all, err := in.Hubs(t.Context()); err != nil || !slices.Equal(all, []managed.Hub{h}) {
		t.Errorf("list: %+v, %v", all, err)
	}
	if _, err := in.UninstallHub(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(tree(t, filepath.Join(in.UnitDir, runtime.Service)), before) || m.services[runtime.Service] == "" {
		t.Error("the runtime of hub-ada was affected")
	}
}

func TestHubInstallCanBeFinishedAfterAFailure(t *testing.T) {
	in, m := withHubs(t)
	endpoint := freeEndpoint(t)
	m.fail = "systemctl enable"
	if _, err := in.InstallHub(t.Context(), "ada", endpoint); err == nil {
		t.Fatal("the failure was not reported")
	}
	m.fail = ""
	serve := m.started
	m.started = func(service string) { m.services[service] = retrying } // such as an address that is not up
	if h, err := in.InstallHub(t.Context(), "ada", endpoint); err == nil || h.State != managed.StateRetrying {
		t.Fatalf("a hub that does not listen: %+v, %v", h, err)
	}
	m.started = serve
	if h, err := in.InstallHub(t.Context(), "ada", endpoint); err != nil || h.State != managed.StateReady {
		t.Fatalf("finish: %+v, %v", h, err)
	}
}

func TestHubInvitationIsRequestedAsTheServiceAccount(t *testing.T) {
	in, m := withHubs(t)
	var asked []string
	m.invite = func(args []string) ([]byte, error) {
		asked = args
		return []byte("token\n"), nil
	}
	for _, device := range []string{"", " ", "--state", "a\nb", "a b", "$(id)", strings.Repeat("a", 64)} {
		if got, err := in.InviteComputer(t.Context(), "ada", device); err == nil || got != nil || asked != nil {
			t.Errorf("device %q: %q, %v", device, got, err)
		}
	}
	if got, err := in.InviteComputer(t.Context(), "ada", "mini"); err != nil || string(got) != "token\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	home := filepath.Join(in.StateDir, "ada")
	want := []string{"-u", "callosum-ada", "--", "env", "HOME=" + home, "CALLOSUM_HOME=" + home + "/.callosum",
		filepath.Join(filepath.Dir(in.Executable), "callosum-computer"), "runtime", "pair", "--state", home + "/.callosum/computers", "--name", "mini"}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	m.invite = func([]string) ([]byte, error) { return []byte("secret"), errors.New("refused") }
	if got, err := in.InviteComputer(t.Context(), "ada", "mini"); err == nil || got != nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("refusal: %q, %v", got, err)
	}
}

func TestHubInventoryUsesOwnersAccount(t *testing.T) {
	in, m := withHubs(t)
	m.invite = func(args []string) ([]byte, error) {
		if args[0] != "-u" || args[1] != "callosum-ada" || !slices.Equal(args[len(args)-4:], []string{"runtime", "computers", "--state", filepath.Join(in.StateDir, "ada", ".callosum", "computers")}) {
			t.Fatalf("unexpected inventory command %q", args)
		}
		return []byte(`[{"name":"guest","connected":true,"unknown_field":"not echoed"}]`), nil
	}
	got, err := in.HubComputers(t.Context(), "ada")
	if err != nil || len(got) != 1 || got[0].Name != "guest" || !got[0].Connected {
		t.Fatalf("inventory: %+v %v", got, err)
	}
	m.invite = func([]string) ([]byte, error) { return []byte("not a list"), nil }
	if _, err := in.HubComputers(t.Context(), "ada"); err == nil {
		t.Fatal("malformed inventory presented as a disconnected guest")
	}
}
