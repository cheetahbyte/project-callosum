//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/remote"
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

const sampleSomaKey = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestHostSomaEnrollWrongUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"invalid"}, {sampleSomaKey, "tomorrow"}, {sampleSomaKey, "-1"}, {sampleSomaKey, "1", "extra"}} {
		var out, diag bytes.Buffer
		code := hostCommandInput(append([]string{"soma", "--credential-file", "-", "enroll"}, args...), strings.NewReader(""), &out, &diag)
		if code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "enroll KEY") {
			t.Errorf("enroll %v: exit %d, want usage error", args, code)
		}
	}
}

func TestHostServeSomaFlags(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		code    int
		message string
	}{
		{[]string{"--soma-issuer", "https://soma.example"}, 2, "--soma-account"},
		{[]string{"--soma-account", "ada"}, 2, "--soma-issuer"},
		{[]string{"--soma-issuer", "http://127.0.0.1", "--soma-account", "ada"}, 2, "https URL"},
		{[]string{"--soma-issuer", "https://soma.example", "--soma-account", " "}, 2, "protected Soma key custody"},
		{[]string{"--soma-issuer", "https://soma.example", "--soma-account", "ada"}, 1, "protected Soma key custody is unavailable"},
	} {
		var out, diag bytes.Buffer
		if code := hostCommand(append([]string{"serve"}, tc.args...), &out, &diag); code != tc.code || !strings.Contains(diag.String(), tc.message) || out.Len() != 0 {
			t.Errorf("serve %v: exit %d, diagnostic %q", tc.args, code, diag.String())
		}
	}
}

func redeemFromSomaHost(t *testing.T, delegation *runtime.SomaDelegation, env func(string) string) (string, string, bool) {
	t.Helper()
	home := shortHome(t)
	socket := filepath.Join(home, "host", "s.sock")
	rt := runtime.New(runtime.Options{DataDir: home, Workspace: t.TempDir(), Environment: env, SomaDelegation: delegation})
	h, err := hosted.Listen(hosted.Options{SocketPath: socket, DataDir: home, Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	if err != nil {
		t.Fatal(err)
	}
	serving, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.Serve(serving) }()
	t.Cleanup(func() {
		stop()
		if serveErr := <-done; serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			t.Error(serveErr)
		}
	})
	local := client.New(socket)
	defer local.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), hostCallTimeout)
	defer cancel()
	invited, err := local.InviteClient(ctx, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := remote.ParseInvitation(invited.Invitation)
	if err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	if code := redeemInvitation(strings.NewReader(invited.Invitation), &out, &diag); code != 0 {
		t.Fatalf("redeem exited %d: %s", code, &diag)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
		t.Fatal("redeem did not write JSON")
	}
	raw, present := fields["soma_key"]
	if present {
		var key string
		if err := json.Unmarshal(raw, &key); err != nil || key != invitation.SomaKey || key == "" {
			t.Fatal("redeem did not write the committed key")
		}
	}
	return out.String(), invitation.SomaKey, present
}

func TestHostSomaEnrollUnavailableAndRedeemOmitsKey(t *testing.T) {
	var requests atomic.Int64
	soma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer soma.Close()
	credential, key, present := redeemFromSomaHost(t, nil, func(name string) string {
		if name == "SOMA_URL" {
			return soma.URL
		}
		return ""
	})
	if present || key != "" {
		t.Fatal("redeem unexpectedly committed a key")
	}
	var out, diag bytes.Buffer
	code := hostCommandInput([]string{"soma", "--credential-file", "-", "enroll", sampleSomaKey}, strings.NewReader(credential), &out, &diag)
	if code != 3 || out.Len() != 0 || !strings.Contains(diag.String(), "not available") || requests.Load() != 0 {
		t.Fatalf("enroll: exit %d, %d Soma requests; want exit 3 and no Soma requests", code, requests.Load())
	}
}

func TestHostSomaEnrollPrintsPublicFieldsWithRedeemedKey(t *testing.T) {
	soma := somatest.NewDirect(t, "ada")
	credential, key, present := redeemFromSomaHost(t, &runtime.SomaDelegation{Issuer: soma.Issuer, Account: "ada", Roots: soma.Roots, Keys: &somatest.Keys{}}, func(string) string { return "" })
	if !present {
		t.Fatal("redeem omitted the invitation's Soma key")
	}
	var out, diag bytes.Buffer
	if code := hostCommandInput([]string{"soma", "--credential-file", "-", "enroll", sampleSomaKey}, strings.NewReader(credential), &out, &diag); code != 4 || out.Len() != 0 {
		t.Fatalf("mismatched enrollment exited %d; want 4 and no output", code)
	}
	diag.Reset()
	expiry := time.Now().Add(time.Hour).Unix()
	if code := hostCommandInput([]string{"soma", "--credential-file", "-", "enroll", key, strconv.FormatInt(expiry, 10)}, strings.NewReader(credential), &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("enroll exited %d or wrote a diagnostic", code)
	}
	var fields map[string]json.RawMessage
	var enrollment runtime.SomaEnrollment
	if json.Unmarshal(out.Bytes(), &fields) != nil || json.Unmarshal(out.Bytes(), &enrollment) != nil || len(fields) != 5 {
		t.Fatal("enrollment did not return exactly the public fields")
	}
	for _, name := range []string{"id", "approval_id", "thumbprint", "expires_at", "credential_expires_at"} {
		if _, ok := fields[name]; !ok {
			t.Fatalf("enrollment omitted %s", name)
		}
	}
	if enrollment.ID == "" || len(enrollment.ApprovalID) != 64 || enrollment.Thumbprint != key || !enrollment.ExpiresAt.After(time.Now()) || enrollment.CredentialExpiresAt != expiry {
		t.Fatal("unexpected public enrollment data")
	}
}
