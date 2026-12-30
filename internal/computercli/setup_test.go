//go:build darwin || linux

package computercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// setupFixture is a temporary home, a stand-in manager and an invitation from
// a hub in another process.
func setupFixture(t *testing.T) (token string, installed *[]background.Job) {
	t.Helper()
	dir := shortTempDir(t)
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	installed = new([]background.Job)
	previous := updateBackground
	t.Cleanup(func() { updateBackground = previous })
	updateBackground = func(ctx context.Context, _ string, plan func(background.Current) (background.Job, error), commit func(context.Context) error) (background.Status, error) {
		job, err := plan(background.Current{})
		if err == nil {
			err = commit(ctx)
		}
		if err != nil {
			return background.Status{}, err
		}
		*installed = append(*installed, job)
		return background.Status{Installed: true, Running: true, Label: "fixture"}, nil
	}
	return invite(t, filepath.Join(dir, "hub")), installed
}

func invite(t *testing.T, state string) string {
	t.Helper()
	owner := child(t, "runtime", "serve", "--state", state, "--listen", "127.0.0.1:0")
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	startChild(t, owner)
	if _, err := io.ReadFull(out, make([]byte, len("listening"))); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(combined(t, "", "runtime", "pair", "--state", state, "--name", "mini"))
}

func withoutToken(t *testing.T, text, token string) {
	t.Helper()
	parsed, err := computer.ParsePairingToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, token) || strings.Contains(text, parsed.Secret) {
		t.Error("the invitation leaked")
	}
}

func TestSetupStdinPrintsOnlyStatus(t *testing.T) {
	token, installed := setupFixture(t)
	out, diag, code := call(t, "\n"+token+"\r\n\n", "setup", "--stdin")
	var status map[string]any
	if code != 0 || diag != "" || json.Unmarshal([]byte(out), &status) != nil || len(status) != 3 || status["running"] != true || status["installed"] != true || status["label"] != "fixture" {
		t.Fatalf("exit %d: %q %q", code, out, diag)
	}
	withoutToken(t, out, token)
	if len(*installed) != 1 {
		t.Fatal("not installed")
	}
}

func TestSetupStdinFailsSafely(t *testing.T) {
	token, installed := setupFixture(t)
	for _, input := range []string{"", "\n", token + "\nsecret-canary\n", strings.Repeat("x", maxSetupInput+1)} {
		out, diag, code := call(t, input, "setup", "--stdin")
		if code != 1 || out != "" || diag == "" || strings.Contains(diag, "secret-canary") {
			t.Errorf("exit %d: %q %.200q", code, out, diag)
		}
		withoutToken(t, diag, token)
	}
	out, diag, code := call(t, "", "setup", token) // misplaced
	if code != 2 {
		t.Errorf("exit %d", code)
	}
	withoutToken(t, out+diag, token)
	if len(*installed) != 0 {
		t.Error("installed")
	}
}

func TestSetupRequiresExplicitStdin(t *testing.T) {
	token, installed := setupFixture(t)
	out, diag, code := call(t, token+"\n", "setup")
	if code == 0 || !strings.Contains(diag, "--stdin") || len(*installed) != 0 {
		t.Fatal("setup without --stdin must refuse before pairing")
	}
	withoutToken(t, out+diag, token)
}

func TestSetupInterruptedWhileWaiting(t *testing.T) {
	setupFixture(t)
	in, keep := io.Pipe()
	defer func() { _ = keep.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var diag bytes.Buffer
	if code := run(ctx, []string{"setup", "--stdin"}, in, io.Discard, &diag); code != 1 || !strings.Contains(diag.String(), "interrupted") {
		t.Errorf("exit %d: %s", code, &diag)
	}
}

func TestSetupReportsManagerFailure(t *testing.T) {
	token, _ := setupFixture(t)
	inner := updateBackground
	updateBackground = func(ctx context.Context, role string, plan func(background.Current) (background.Job, error), commit func(context.Context) error) (background.Status, error) {
		if s, err := inner(ctx, role, plan, commit); err != nil {
			return s, err
		}
		return background.Status{Installed: true}, errors.New("manager refused")
	}
	out, diag, code := call(t, token, "setup", "--stdin")
	if code != 1 || out != "" || !strings.Contains(diag, "pairing succeeded") || !strings.Contains(diag, "manager refused") {
		t.Fatalf("exit %d: %q %q", code, out, diag)
	}
	withoutToken(t, diag, token)
}
