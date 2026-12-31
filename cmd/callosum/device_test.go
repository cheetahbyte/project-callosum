//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// redeemDevice runs `callosum device redeem` with text on stdin, as another
// machine would: without the host's data directory.
func redeemDevice(t *testing.T, text string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$", "--", "device", "redeem") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = strings.NewReader(text)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return out.String(), diag.String(), code
}

func TestDeviceInvitationIsRedeemedOnceForAWorkingCredential(t *testing.T) {
	home := shortHome(t)
	socket := filepath.Join(home, "host", "h.sock")
	if err := os.Mkdir(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	ws, env := t.TempDir(), []string{"CALLOSUM_HOME=" + home}
	server := spawn(t, ws, env, "host", "serve", "--socket", socket, "--listen", "127.0.0.1:0")
	server.await(t, "host remote serving https://127.0.0.1:")

	// The socket names the host, so another directory can invite.
	invitation, inviteErr, code := runChild(t, t.TempDir(), env, "device", "invite", "--socket", socket, "laptop")
	if code != 0 || len(strings.Fields(invitation)) != 1 {
		t.Fatalf("invite exited %d with %d words: %s", code, len(strings.Fields(invitation)), inviteErr)
	}
	if len(invitation) > maxInvitation {
		t.Fatal("fixture invitation exceeds the stdin limit")
	}
	padded := invitation + strings.Repeat(" ", maxInvitation-len(invitation))
	overflowOut, overflowErr, code := redeemDevice(t, padded+"excess")
	if code != 1 || overflowOut != "" || !strings.Contains(overflowErr, "invitation from stdin is too large") {
		t.Fatalf("oversized invitation: exit %d, stderr %q", code, overflowErr)
	}
	out, redeemErr, code := redeemDevice(t, padded)
	if code != 0 {
		t.Fatalf("redeem exited %d: %s", code, redeemErr)
	}
	var enrollment remote.Enrollment
	if err := json.Unmarshal([]byte(out), &enrollment); err != nil || enrollment.Name != "laptop" {
		t.Fatalf("redeem did not write one credential for laptop: %v", err)
	}
	c, err := client.NewRemote("https://"+enrollment.Address, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), hostCallTimeout)
	defer cancel()
	if _, err := c.Host(ctx); err != nil {
		t.Fatalf("the credential does not work: %v", err)
	}

	replayOut, replayErr, code := redeemDevice(t, invitation)
	if code != 1 || replayOut != "" || !strings.Contains(replayErr, "already used") {
		t.Fatalf("replay exited %d: %q", code, replayErr)
	}
	stopped := stopHost(t, server)
	for _, output := range []string{inviteErr, redeemErr, replayErr, stopped} {
		if strings.Contains(output, enrollment.Token) || strings.Contains(output, strings.TrimSpace(invitation)) {
			t.Fatal("a secret leaked outside stdout")
		}
	}
}

func TestDeviceRedeemNeverEchoesBadInput(t *testing.T) {
	const sentinel = "callosum-invite.synthetic-sentinel"
	out, errOut, code := redeemDevice(t, sentinel)
	if code != 1 || out != "" || errOut == "" || strings.Contains(errOut, sentinel) {
		t.Fatalf("damaged invitation: exit %d, %q", code, errOut)
	}
	out, errOut, code = runChild(t, t.TempDir(), nil, "device", "redeem", sentinel)
	if code != 2 || out != "" || strings.Contains(errOut, sentinel) {
		t.Fatalf("invitation as an argument: exit %d", code)
	}
}
