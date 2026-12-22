//go:build darwin || linux

package main

import (
	"strings"
	"testing"
)

// Exercise the exact stdin boundary used by the desktop against two independent
// processes. Even the device names coincide: revocation belongs to one host.
func TestPersonalHostPairingIsolation(t *testing.T) {
	client := t.TempDir()
	local := []string{"HOME=" + client, "CALLOSUM_HOME=" + shortHome(t)}
	type installation struct {
		dir        string
		env        []string
		credential string
		host       *child
	}
	start := func(name string) installation {
		t.Helper()
		dir := t.TempDir()
		env := []string{"HOME=" + dir, "CALLOSUM_HOME=" + shortHome(t)}
		if _, diag, code := runChild(t, dir, env, "assistant", "create", name); code != 0 {
			t.Fatalf("create: %s", diag)
		}
		host := spawn(t, dir, env, "host", "serve", "--listen", "127.0.0.1:0")
		host.await(t, "host remote serving https://127.0.0.1:")
		invitation, _, code := runChild(t, dir, env, "device", "invite", "mac")
		if code != 0 || strings.TrimSpace(invitation) == "" {
			t.Fatalf("issue invitation: status %d", code)
		}
		credential, _, code := runPiped(t, client, local, invitation, "device", "redeem")
		if code != 0 || strings.TrimSpace(credential) == "" {
			t.Fatalf("redeem invitation: status %d", code)
		}
		return installation{dir, env, credential, host}
	}
	a := start("alpine")
	defer stopHost(t, a.host)
	b := start("lagoon")
	defer stopHost(t, b.host)
	list := func(h installation, want, other string) {
		t.Helper()
		out, _, code := runPiped(t, client, local, h.credential, "host", "assistant", "--credential-file", "-", "list")
		if code != 0 || !strings.Contains(out, want) || strings.Contains(out, other) {
			t.Fatalf("wrong assistant list for %s (status %d)", want, code)
		}
	}
	list(a, "alpine", "lagoon")
	list(b, "lagoon", "alpine")
	create := func(h installation, name string) int {
		input := `{"credential":` + h.credential + `,"request":{"action":"create","name":"` + name + `"}}`
		_, _, code := runPiped(t, client, local, input, "host", "assistant", "--credential-file", "-", "manage")
		return code
	}
	if code := create(a, "ridge"); code != 0 {
		t.Fatalf("create on first host: status %d", code)
	}
	list(a, "ridge", "lagoon")
	list(b, "lagoon", "ridge")
	if _, _, code := runChild(t, a.dir, a.env, "host", "revoke", "mac"); code != 0 {
		t.Fatal("revoke first device")
	}
	if out, _, code := runPiped(t, client, local, a.credential, "host", "assistant", "--credential-file", "-", "list"); code == 0 || strings.Contains(out, "alpine") {
		t.Fatal("revoked device retained access")
	}
	if create(a, "summit") == 0 || create(b, "summit") != 0 {
		t.Fatal("revocation must disable management on the revoked host only")
	}
	list(b, "summit", "alpine")
	out, _, code := runChild(t, client, local, "read", "assistants")
	if code != 0 || strings.Contains(out, "ridge") || strings.Contains(out, "summit") {
		t.Fatal("paired management must leave local assistants unchanged")
	}
}
