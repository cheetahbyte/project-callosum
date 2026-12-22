//go:build darwin || linux

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (m hostedMac) soma(t *testing.T, args ...string) (runtime.SomaStatus, string, int) {
	t.Helper()
	out, diag, code := runPiped(t, m.dir, m.env, m.credential, append([]string{"host", "soma", "--credential-file", "-"}, args...)...)
	for _, secret := range []string{"cal1.", somatest.TokenPrefix, "device-secret"} {
		if strings.Contains(out+diag, secret) {
			t.Errorf("%v printed a secret", args)
		}
	}
	var s runtime.SomaStatus
	if code == 0 {
		if err := json.Unmarshal([]byte(out), &s); err != nil {
			t.Fatalf("%v = %q: %v", args, out, err)
		}
	}
	return s, diag, code
}

// The commands the desktop runs connect a host that was started without any
// Soma settings, and its chat then works.
func TestHostSomaConnectsAPersonalHost(t *testing.T) {
	soma := somatest.New(t)
	dir := t.TempDir()
	env := []string{"HOME=" + dir, "CALLOSUM_HOME=" + shortHome(t)}
	created, diag, code := runChild(t, dir, env, "assistant", "create", "ada")
	if code != 0 {
		t.Fatalf("create: %s", diag)
	}
	host := spawn(t, dir, env, "host", "serve", "--listen", "127.0.0.1:0")
	mac := pairMac(t, dir, env, host.await(t, "host remote serving https://"))

	started, diag, code := mac.soma(t, "connect", soma.URL)
	if code != 0 || started.SignIn == nil || started.SignIn.State != runtime.SignInPending {
		t.Fatalf("connect = %+v %s", started, diag)
	}
	if s, _, status := mac.soma(t, "cancel", started.SignIn.ID); status != 0 || s.SignIn.State != runtime.SignInCancelled {
		t.Fatalf("cancel = %+v", s)
	}
	started, _, _ = mac.soma(t, "connect", soma.URL)
	soma.Approve(started.SignIn.UserCode, "ada")
	var s runtime.SomaStatus
	for limit := time.Now().Add(20 * time.Second); s.State != runtime.SomaReady && time.Now().Before(limit); time.Sleep(50 * time.Millisecond) {
		s, _, _ = mac.soma(t, "status")
	}
	if s.State != runtime.SomaReady || s.User != "ada" {
		t.Fatalf("status = %+v", s)
	}
	out, _, code := runPiped(t, mac.dir, mac.env, mac.credential, "host", "soma", "--credential-file", "-", "models")
	if code != 0 || !strings.Contains(out, `"upstream":"ada-upstream","id":"ada-model"`) {
		t.Fatalf("models = %d %s", code, out)
	}
	if s, diag, code = mac.soma(t, "use", "ada-upstream", "ada-model"); code != 0 || s.Model != "ada-model" {
		t.Fatalf("use = %+v %s", s, diag)
	}
	if s, diag, code = mac.soma(t, "use", "--account-default"); code != 0 || s.Model != "" {
		t.Fatalf("use --account-default = %+v %s", s, diag)
	}
	if s, diag, code = mac.soma(t, "use", "--effort", "low", "ada-upstream", "ada-model"); code != 0 || s.Effort != "low" {
		t.Fatalf("use --effort = %+v %s", s, diag)
	}
	if out, diag, code = mac.run(t, "chat", field(t, created, "assistant="), "Hi"); code != 0 || out != "Hello ada." {
		t.Fatalf("chat = %d %q %s", code, out, diag)
	}
	if out, _, code = runChild(t, dir, env, "config"); code != 0 || !strings.Contains(out, "token=set source=connection") || strings.Contains(out, somatest.TokenPrefix) {
		t.Errorf("config = %s", out)
	}
	if s, diag, code = mac.soma(t, "disconnect"); code != 0 || s.State != runtime.SomaMissing || soma.Live() != 0 {
		t.Errorf("disconnect = %+v %s, live tokens = %d", s, diag, soma.Live())
	}
	if log := stopHost(t, host); strings.Contains(log, somatest.TokenPrefix) || strings.Contains(log, started.SignIn.UserCode) {
		t.Errorf("the host logged the sign-in:\n%s", log)
	}
}

func TestHostSomaRefusesWrongUsage(t *testing.T) {
	dir := t.TempDir()
	env := []string{"HOME=" + dir, "CALLOSUM_HOME=" + filepath.Join(dir, "data")}
	for _, args := range [][]string{{"status"}, {"--credential-file", "-"}, {"--credential-file", "-", "status", "x"}, {"--credential-file", "-", "cancel"}, {"--credential-file", "-", "connect", " "}, {"--credential-file", "-", "use", "u"}, {"--credential-file", "-", "token"}} {
		if _, _, code := runPiped(t, dir, env, "", append([]string{"host", "soma"}, args...)...); code != 2 {
			t.Errorf("%v exited %d, want 2", args, code)
		}
	}
}
