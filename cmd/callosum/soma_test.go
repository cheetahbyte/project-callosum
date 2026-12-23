//go:build darwin || linux

package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// localMac is a computer whose own runtime connects to Soma.
type localMac struct {
	t    *testing.T
	home string
	dir  string
	env  []string
}

func newLocalMac(t *testing.T, env ...string) localMac {
	t.Helper()
	home := shortHome(t)
	return localMac{t: t, home: filepath.Join(home, "data"), dir: t.TempDir(), env: append([]string{"HOME=" + home, "CALLOSUM_HOME=" + filepath.Join(home, "data")}, env...)}
}

func (m localMac) noSecret(text string) {
	m.t.Helper()
	if strings.Contains(text, somatest.TokenPrefix) || strings.Contains(text, "device-secret") {
		m.t.Errorf("a secret was printed: %s", text)
	}
}

func (m localMac) run(args ...string) (stdout, stderr string, code int) {
	m.t.Helper()
	stdout, stderr, code = runPiped(m.t, m.dir, m.env, "", args...)
	m.noSecret(stdout + stderr)
	return stdout, stderr, code
}

// connecting starts `callosum soma ... connect` and returns its output up to
// the code, and the rest once finish let it end.
func (m localMac) connecting(args []string, finish func(cmd *exec.Cmd, shown string)) (rest string, code int) {
	m.t.Helper()
	cmd := exec.CommandContext(m.t.Context(), sessionBinary(m.t), args...) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = m.dir, m.env
	r, w, err := os.Pipe()
	if err != nil {
		m.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	_ = w.Close()
	if err != nil {
		m.t.Fatal(err)
	}
	out := bufio.NewReader(r)
	shown := ""
	for !strings.Contains(shown, "BCDF-") || !strings.HasSuffix(shown, "\n") || !strings.HasPrefix(shown, "{") && !strings.Contains(shown, "Waiting") {
		line, err := out.ReadString('\n')
		shown += line
		if err != nil {
			m.t.Fatalf("no code was shown: %s", shown)
		}
	}
	finish(cmd, shown)
	data, _ := io.ReadAll(out)
	_ = cmd.Wait()
	m.noSecret(shown + string(data))
	return string(data), cmd.ProcessState.ExitCode()
}

var shownCode = regexp.MustCompile(`BCDF-\d{4}`)

func TestSomaConnectsThisComputerWithoutAHost(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-model", ReasoningEffort: "high"})
	m := newLocalMac(t)
	if out, diag, code := m.run("soma", "status"); code != 0 || !strings.Contains(out, "Not connected") || diag != "" {
		t.Fatalf("status = %d %q %q", code, out, diag)
	}
	if _, err := os.Stat(m.home); !os.IsNotExist(err) {
		t.Errorf("looking at the status wrote files: %v", err)
	}
	rest, code := m.connecting([]string{"soma", "connect", soma.URL}, func(_ *exec.Cmd, shown string) {
		if !strings.Contains(shown, soma.URL+"/oauth/device?user_code=BCDF-") {
			t.Errorf("no approval page with the code: %s", shown)
		}
		soma.Approve(shownCode.FindString(shown), "ada")
	})
	if code != 0 || !strings.Contains(rest, "as ada") || !strings.Contains(rest, "ada-upstream/ada-model (your Soma account's default)") {
		t.Fatalf("connect = %d %s", code, rest)
	}
	startSessionHost(t, m.dir, m.env)
	if out, diag, code := m.run("Hi"); code != 0 || out != "Hello ada." || !strings.Contains(diag, "model_source=account effort=high effort_source=account") {
		t.Fatalf("prompt = %d %q %s", code, out, diag)
	}
	if out, _, code := m.run("soma", "models"); code != 0 || !strings.Contains(out, "ada-upstream ada-other efforts=off,low\n") {
		t.Errorf("models = %d %s", code, out)
	}
	if out, diag, code := m.run("soma", "use", "--effort", "low", "ada-upstream", "ada-other"); code != 0 || !strings.Contains(out, "ada-other (chosen for this computer)") {
		t.Errorf("use = %d %s %s", code, out, diag)
	}
	if out, _, code := m.run("config"); code != 0 || !strings.Contains(out, `model="ada-other" source=connection`) || !strings.Contains(out, "effort=low source=connection") {
		t.Errorf("config = %d %s", code, out)
	}
	if _, diag, code := m.run("soma", "use", "--effort", "high", "ada-upstream", "ada-other"); code != 1 || !strings.Contains(diag, "does not support") {
		t.Errorf("unsupported effort = %d %s", code, diag)
	}
	if out, _, code := m.run("soma", "use", "--account-default"); code != 0 || !strings.Contains(out, "ada-model (your Soma account's default)") {
		t.Errorf("use --account-default = %d %s", code, out)
	}
	if out, _, code := m.run("soma", "disconnect"); code != 0 || !strings.Contains(out, "Not connected") || soma.Live() != 0 {
		t.Errorf("disconnect = %d %s, live tokens = %d", code, out, soma.Live())
	}
}

// The desktop reads one status per line and interrupts the command to cancel.
func TestInterruptingSomaConnectCancelsIt(t *testing.T) {
	soma := somatest.New(t)
	m := newLocalMac(t)
	var code string
	rest, exit := m.connecting([]string{"soma", "--json", "connect", soma.URL}, func(cmd *exec.Cmd, shown string) {
		var s runtime.SomaStatus
		if err := json.Unmarshal([]byte(shown), &s); err != nil || s.SignIn == nil || s.SignIn.State != runtime.SignInPending {
			t.Errorf("first line = %s, %v", shown, err)
		}
		code = shownCode.FindString(shown)
		if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
			t.Error(err)
		}
	})
	line, _, _ := strings.Cut(rest, "\n")
	var s runtime.SomaStatus
	if err := json.Unmarshal([]byte(line), &s); err != nil || exit != 130 || s.SignIn.State != runtime.SignInCancelled || s.State != runtime.SomaMissing {
		t.Errorf("cancelled = %d %s, %v", exit, rest, err)
	}
	soma.Approve(code, "ada") // too late
	if _, err := os.Stat(filepath.Join(m.home, "soma.json")); !os.IsNotExist(err) || soma.Live() != 0 {
		t.Errorf("connection file: %v, live tokens = %d", err, soma.Live())
	}
}

func TestSomaKeepsAndReturnsToAManualConfiguration(t *testing.T) {
	soma, manual := somatest.New(t), somatest.New(t)
	m := newLocalMac(t, "SOMA_URL="+manual.URL, "SOMA_TOKEN="+manual.Grant("operator"), "SOMA_UPSTREAM=operator-upstream", "SOMA_MODEL=operator-model")
	if out, _, code := m.run("soma", "status"); code != 0 || !strings.Contains(out, "Configured by the environment") {
		t.Errorf("status = %d %s", code, out)
	}
	if _, code := m.connecting([]string{"soma", "connect", soma.URL}, func(_ *exec.Cmd, shown string) {
		soma.Refuse(shownCode.FindString(shown), "access_denied")
	}); code != 1 {
		t.Errorf("denied = %d", code)
	}
	startSessionHost(t, m.dir, m.env)
	if out, diag, code := m.run("Hi"); code != 0 || out != "Hello operator." {
		t.Errorf("after a denied sign-in = %d %q %s", code, out, diag)
	}
	if _, code := m.connecting([]string{"soma", "connect", soma.URL}, func(_ *exec.Cmd, shown string) {
		soma.Approve(shownCode.FindString(shown), "ada")
	}); code != 0 {
		t.Errorf("approved = %d", code)
	}
	if out, _, code := m.run("soma", "disconnect"); code != 0 || !strings.Contains(out, "Configured by the environment") {
		t.Errorf("disconnect = %d %s", code, out)
	}
	if out, diag, code := m.run("Hi"); code != 0 || out != "Hello operator." {
		t.Errorf("after disconnecting = %d %q %s", code, out, diag)
	}
	if manual.Live() != 1 || manual.Discarded() != 0 {
		t.Error("the operator's token was revoked")
	}
}

func TestSomaRefusesWrongUsage(t *testing.T) {
	m := newLocalMac(t)
	for _, args := range [][]string{{}, {"token"}, {"status", "x"}, {"connect", " "}, {"connect", "a", "b"}, {"cancel", "x"}, {"use", "u"}, {"use", "--effort", "", "u", "m"}, {"use", "--account-default", "u", "m"}, {"use", "--account-default", "--effort", "low"}} {
		if _, _, code := m.run(append([]string{"soma"}, args...)...); code != 2 {
			t.Errorf("%q exited %d, want 2", args, code)
		}
	}
	if _, diag, code := m.run("soma", "connect", "https://user:hunter2@soma.example"); code != 1 || strings.Contains(diag, "hunter2") {
		t.Errorf("an endpoint with a password = %d %s", code, diag)
	}
}
