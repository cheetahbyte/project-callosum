package computercli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func shortTempDir(t *testing.T) string {
	t.Helper()
	// macOS Unix sockets limit their full path to 103 bytes.
	dir, err := os.MkdirTemp("/tmp", "callosum-pair-") //nolint:usetesting // the default macOS temp root can exceed the socket path limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func call(t *testing.T, stdin string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var out, diag bytes.Buffer
	code := run(ctx, args, strings.NewReader(stdin), &out, &diag)
	return out.String(), diag.String(), code
}

func TestPairingIsSingleUseAndRevocable(t *testing.T) {
	host := shortTempDir(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ready, out := io.Pipe()
	done := make(chan int, 1)
	go func() {
		defer func() { _ = out.Close() }()
		done <- run(ctx, []string{"runtime", "serve", "--state", host, "--listen", "127.0.0.1:0"}, nil, out, io.Discard)
	}()
	defer func() {
		_ = ready.Close()
		cancel()
		if code := <-done; code != 0 {
			t.Errorf("owner exit %d", code)
		}
	}()
	line, err := bufio.NewReader(ready).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "listening 127.0.0.1:") {
		t.Fatalf("owner did not announce readiness: %q, %v", line, err)
	}
	token, diag, code := call(t, "", "runtime", "pair", "--state", host, "--name", "fixture")
	if code != 0 {
		t.Fatalf("issue token: exit %d: %s", code, diag)
	}
	credential, err := computer.ParsePairingToken(token)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCredential := func(text string) {
		t.Helper()
		if strings.Contains(text, credential.Secret) || strings.Contains(text, strings.TrimSpace(token)) {
			t.Fatal("credential in output other than the pairing token")
		}
	}
	assertNoCredential(diag)
	paired, diag, code := call(t, token, "computer", "pair", "--state", filepath.Join(t.TempDir(), "state"))
	assertNoCredential(paired + diag)
	id, ok := strings.CutPrefix(strings.TrimSpace(paired), "paired ")
	if code != 0 || !ok || id == "" {
		t.Fatalf("pair: %q, exit %d: %s", paired, code, diag)
	}
	replay, diag, code := call(t, token, "computer", "pair", "--state", filepath.Join(t.TempDir(), "state"))
	if code == 0 {
		t.Fatal("pairing token accepted twice")
	}
	assertNoCredential(replay + diag)
	listing, diag, code := call(t, "", "runtime", "computers", "--state", host)
	var computers []computer.ComputerInfo
	if err := json.Unmarshal([]byte(listing), &computers); err != nil || code != 0 || len(computers) != 1 || computers[0].ID != id || computers[0].Connected {
		t.Fatalf("inventory after pairing: %s; %d %s", listing, code, diag)
	}
	assertNoCredential(listing + diag)
	if _, diag, code = call(t, "", "runtime", "revoke", "--state", host, "--computer", id); code != 0 {
		t.Fatalf("revoke: exit %d: %s", code, diag)
	}
	listing, diag, code = call(t, "", "runtime", "computers", "--state", host)
	if code != 0 || strings.TrimSpace(listing) != "[]" {
		t.Fatalf("inventory after revoke: %s; %d %s", listing, code, diag)
	}
}

func TestPairRefusesNonPrivateStateBeforeCreatingIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // empty fixture deliberately made non-private
		t.Fatal(err)
	}
	const misplaced = "secret-fixture-not-a-token"
	out, diag, code := call(t, misplaced, "computer", "pair", "--state", dir)
	if code == 0 || !strings.Contains(diag, "owner") || strings.Contains(out+diag, misplaced) {
		t.Fatalf("unsafe state: exit %d: %s", code, diag)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("unsafe state was touched: %v, %v", files, err)
	}
}
