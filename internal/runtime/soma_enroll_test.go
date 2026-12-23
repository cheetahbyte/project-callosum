package runtime_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// delegated is a personal runtime whose trusted embedder holds its keys and
// names the issuer.
type delegated struct {
	*personal
	keys *somatest.Keys
	del  *runtime.SomaDelegation
}

func newDelegated(t *testing.T, del *runtime.SomaDelegation, env map[string]string) *delegated {
	t.Helper()
	d := &delegated{personal: &personal{t: t, env: env}, del: del}
	if del != nil {
		d.keys, _ = del.Keys.(*somatest.Keys)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.workspace, d.dataDir = workspace, filepath.Join(t.TempDir(), "data")
	d.restart()
	t.Cleanup(func() { d.soma.Close() })
	return d
}

func (d *delegated) restart() {
	if d.soma != nil {
		d.soma.Close()
	}
	d.rt = runtime.New(runtime.Options{
		DataDir: d.dataDir, Workspace: d.workspace, Environment: func(key string) string { return d.env[key] },
		SomaDelegation: d.del,
		Seams: runtime.Seams{Sleep: func(ctx context.Context, _ time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Millisecond):
			}
		}},
	})
	d.soma = d.rt.OpenSomaConnector()
}

func trusted(soma *somatest.Direct) *runtime.SomaDelegation {
	return &runtime.SomaDelegation{Account: "alice", Issuer: soma.Issuer, Roots: soma.Roots, Keys: &somatest.Keys{}}
}

func (d *delegated) enroll() (string, runtime.SomaEnrollment) {
	d.t.Helper()
	commit, err := d.soma.Commitment(d.t.Context())
	if err != nil || !inference.CheckThumbprint(commit) {
		d.t.Fatalf("commitment = %q, %v", commit, err)
	}
	e, err := d.soma.Enroll(d.t.Context(), "mac", 0)
	if err != nil {
		d.t.Fatal(err)
	}
	return commit, e
}

// wantNoSecrets fails when the data directory or status holds a private key,
// a token or an approval ID.
func (d *delegated) wantNoSecrets(approvalID string) {
	d.t.Helper()
	status, _ := json.Marshal(d.soma.Status(d.t.Context()))
	if strings.Contains(string(status), approvalID) {
		d.t.Fatalf("status shows the approval ID: %s", status)
	}
	root, err := os.OpenRoot(d.dataDir)
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	files := root.FS()
	if walkErr := fs.WalkDir(files, ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, readErr := fs.ReadFile(files, path)
		if readErr != nil {
			return readErr
		}
		for _, secret := range []string{"PRIVATE KEY", approvalID, `"token"`, "device_code"} {
			if strings.Contains(string(data), secret) {
				d.t.Fatalf("%s holds %q", path, secret)
			}
		}
		return nil
	}); walkErr != nil {
		d.t.Fatal(walkErr)
	}
}

func (d *delegated) wantNoSavedConnection() {
	d.t.Helper()
	if _, err := os.Stat(d.file()); !os.IsNotExist(err) {
		d.t.Fatalf("a connection was saved: %v", err)
	}
}

var approvalPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestDelegatedEnrollmentReachesInferenceOverTLSWithoutABearer(t *testing.T) {
	soma := somatest.NewDirect(t, "alice", "bob")
	mac := soma.Authority("alice")
	// A manual token in the environment must never accompany the key: Soma
	// refuses requests that carry both.
	host := newDelegated(t, trusted(soma), map[string]string{"SOMA_TOKEN": "manual-token", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "m1"})

	commit, e := host.enroll()
	if e.Thumbprint != commit || !approvalPattern.MatchString(e.ApprovalID) || e.ID == "" || e.CredentialExpiresAt != 0 || time.Until(e.ExpiresAt) <= 0 {
		t.Fatalf("enrollment = %+v, committed %s", e, commit)
	}
	s := host.status()
	if s.SignIn == nil || s.SignIn.State != runtime.SignInPending || s.SignIn.Mode != runtime.SignInDelegated || s.SignIn.Thumbprint != commit || s.SignIn.UserCode != "" {
		t.Fatalf("pending status = %+v", s.SignIn)
	}
	host.wantNoSecrets(e.ApprovalID)

	// Neither a wrong key, expiry nor approval ID approves it. The approval
	// ID itself is what only the initiating client receives.
	if status := soma.Authority("bob").Approve(strings.Repeat("0", 64), commit, 0); status == http.StatusNoContent {
		t.Fatal("an unknown approval ID approved the registration")
	}
	if status := mac.Approve(e.ApprovalID, commit, time.Now().Add(time.Hour).Unix()); status == http.StatusNoContent {
		t.Fatal("an approval with another expiry succeeded")
	}
	if status := mac.Approve(e.ApprovalID, mac.Thumbprint, 0); status == http.StatusNoContent {
		t.Fatal("an approval for another key succeeded")
	}
	if status := mac.Approve(e.ApprovalID, commit, 0); status != http.StatusNoContent {
		t.Fatalf("approval: HTTP %d", status)
	}
	connected := host.settled(runtime.SignInConnected)
	if connected.State != runtime.SomaReady || connected.User != "alice" || connected.Key != commit || connected.Access != runtime.SomaAccessInference || connected.Source != runtime.SomaSourceConnection {
		t.Fatalf("connected = %+v", connected)
	}
	if status := mac.Approve(e.ApprovalID, commit, 0); status == http.StatusNoContent {
		t.Fatal("a replayed approval succeeded")
	}
	host.wantNoSecrets(e.ApprovalID)
	var saved map[string]any
	data, _ := os.ReadFile(host.file())
	if err := json.Unmarshal(data, &saved); err != nil || saved["version"] != 2.0 || saved["token"] != nil || saved["thumbprint"] != commit {
		t.Fatalf("saved connection = %s", data)
	}

	for range 2 {
		catalog := host.rt.ModelCatalog(t.Context())
		if catalog.Error != "" || !slices.ContainsFunc(catalog.Models, func(m runtime.CatalogModel) bool { return m.Upstream == "local" && m.ID == "m1" }) {
			t.Fatalf("catalog = %+v", catalog)
		}
		if res, err := host.ask(); err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != somatest.DirectReply {
			t.Fatalf("reply = %+v, %v", res, err)
		}
		host.restart() // a new process opens the same protected key
	}
	if soma.UpstreamRequests() != 2 {
		t.Fatalf("upstream requests = %d", soma.UpstreamRequests())
	}

	// Revocation applies to the next request.
	soma.Revoke("alice", registrationID(t, host))
	if s := host.status(); s.State != runtime.SomaRejected {
		t.Fatalf("after revocation = %+v", s)
	}
	if res, err := host.ask(); err != nil || res.Failure == nil || res.Failure.Category != inference.FailAuth {
		t.Fatalf("reply after revocation = %+v, %v", res, err)
	}
	if soma.UpstreamRequests() != 2 {
		t.Fatal("a revoked key reached the upstream")
	}
}

func registrationID(t *testing.T, d *delegated) string {
	t.Helper()
	var saved struct {
		ID string `json:"registration_id"`
	}
	data, _ := os.ReadFile(d.file())
	if json.Unmarshal(data, &saved) != nil || saved.ID == "" {
		t.Fatalf("no registration ID in %s", data)
	}
	return saved.ID
}

func TestDisconnectRevokesTheRegistrationAndDestroysItsKey(t *testing.T) {
	soma := somatest.NewDirect(t, "alice")
	mac := soma.Authority("alice")
	host := newDelegated(t, trusted(soma), nil)
	commit, e := host.enroll()
	if mac.Approve(e.ApprovalID, commit, 0) != http.StatusNoContent {
		t.Fatal("approval failed")
	}
	host.settled(runtime.SignInConnected)
	if msg := host.disconnect(); msg != "" {
		t.Fatalf("disconnect: %s", msg)
	}
	if host.keys.Count() != 0 {
		t.Fatalf("keys left after a confirmed revocation: %d", host.keys.Count())
	}
	host.wantNoSavedConnection()
	// The next commitment is a new key: a revoked one cannot register again.
	if next, err := host.soma.Commitment(t.Context()); err != nil || next == commit {
		t.Fatalf("next commitment = %q, %v", next, err)
	}
}

func TestCancelledDelegatedEnrollmentInstallsNothing(t *testing.T) {
	soma := somatest.NewDirect(t, "alice")
	mac := soma.Authority("alice")
	host := newDelegated(t, trusted(soma), nil)
	commit, e := host.enroll()
	host.soma.CancelOwned("mac")
	if s := host.status(); s.SignIn.State != runtime.SignInCancelled {
		t.Fatalf("after cancel = %+v", s.SignIn)
	}
	_ = mac.Approve(e.ApprovalID, commit, 0)
	time.Sleep(50 * time.Millisecond)
	host.wantNoSavedConnection()
	if s := host.status(); s.State != runtime.SomaMissing {
		t.Fatalf("status = %+v", s)
	}
}

func TestDelegatedEnrollmentFailsClosedWithoutTrustedSettings(t *testing.T) {
	soma := somatest.NewDirect(t, "alice")
	for name, del := range map[string]*runtime.SomaDelegation{
		"none":       nil,
		"no account": {Issuer: soma.Issuer, Roots: soma.Roots, Keys: &somatest.Keys{}},
		"no keys":    {Account: "alice", Issuer: soma.Issuer, Roots: soma.Roots},
		"no issuer":  {Account: "alice", Roots: soma.Roots, Keys: &somatest.Keys{}},
		"plain http": {Account: "alice", Issuer: soma.Browser, Keys: &somatest.Keys{}},
	} {
		t.Run(name, func(t *testing.T) {
			host := newDelegated(t, del, nil)
			if commit, err := host.soma.Commitment(t.Context()); commit != "" || err != nil {
				t.Fatalf("commitment = %q, %v", commit, err)
			}
			if _, err := host.soma.Enroll(t.Context(), "mac", 0); !errors.Is(err, runtime.ErrSomaEnrollmentUnavailable) {
				t.Fatalf("enroll = %v", err)
			}
		})
	}

	host := newDelegated(t, trusted(soma), nil)
	if _, err := host.soma.Enroll(t.Context(), "mac", 0); err == nil {
		t.Fatal("enrolled a key that no invitation committed")
	}
	if _, err := host.soma.Commitment(t.Context()); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		owner   string
		expires int64
	}{
		"socket":       {"", 0},
		"past":         {"mac", time.Now().Add(-time.Minute).Unix()},
		"beyond a day": {"mac", time.Now().Add(25 * time.Hour).Unix()},
	} {
		if _, err := host.soma.Enroll(t.Context(), tc.owner, tc.expires); err == nil {
			t.Fatalf("%s: enrollment started", name)
		}
	}
	if s := host.status(); s.SignIn != nil {
		t.Fatalf("a refused enrollment left %+v", s.SignIn)
	}
}

func TestUntrustedOrOldServersOfferNoDelegatedEnrollment(t *testing.T) {
	old := httptest.NewUnstartedServer(http.NotFoundHandler())
	old.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	old.StartTLS()
	t.Cleanup(old.Close)
	soma := somatest.NewDirect(t, "alice")

	oldHost := newDelegated(t, &runtime.SomaDelegation{Account: "alice", Issuer: old.URL, Roots: rootsOf(old), Keys: &somatest.Keys{}}, nil)
	if _, err := oldHost.soma.Commitment(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := oldHost.soma.Enroll(t.Context(), "mac", 0); !errors.Is(err, runtime.ErrSomaEnrollmentUnavailable) {
		t.Fatalf("old server: %v", err)
	}

	// Without the issuer's certificate among the trusted roots, nothing is sent.
	unverified := newDelegated(t, &runtime.SomaDelegation{Account: "alice", Issuer: soma.Issuer, Keys: &somatest.Keys{}}, nil)
	if _, err := unverified.soma.Commitment(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := unverified.soma.Enroll(t.Context(), "mac", 0); err == nil || errors.Is(err, runtime.ErrSomaEnrollmentUnavailable) {
		t.Fatalf("unverified issuer: %v", err)
	}
}

func TestKeyedConnectionNeedsItsTrustedIssuerAndKey(t *testing.T) {
	soma := somatest.NewDirect(t, "alice")
	mac := soma.Authority("alice")
	del := trusted(soma)
	host := newDelegated(t, del, map[string]string{"SOMA_TOKEN": "manual-token", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "m1"})
	commit, e := host.enroll()
	if mac.Approve(e.ApprovalID, commit, 0) != http.StatusNoContent {
		t.Fatal("approval failed")
	}
	host.settled(runtime.SignInConnected)

	// The embedder no longer provides delegation: the manual token does
	// not stand in for the key.
	host.del = nil
	host.restart()
	if s := host.status(); s.State != runtime.SomaUnavailable {
		t.Fatalf("without delegation = %+v", s)
	}
	if _, err := host.ask(); err == nil {
		t.Fatal("ran without the registered key")
	}
	if soma.UpstreamRequests() != 0 {
		t.Fatal("a request reached the upstream")
	}

	// A connection file that combines a token with a key is refused.
	host.del = del
	host.restart()
	host.rewrite(func(m map[string]any) { m["token"] = "manual-token" })
	if s := host.status(); s.State != runtime.SomaUnavailable {
		t.Fatalf("token beside a key = %+v", s)
	}
}

func rootsOf(s *httptest.Server) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	return pool
}

func TestEnrollmentRefusesAnotherSomaAccount(t *testing.T) {
	soma := somatest.NewDirect(t, "alice", "bob")
	bob := soma.Authority("bob")
	host := newDelegated(t, trusted(soma), nil)
	key, err := host.soma.Commitment(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := host.soma.Enroll(t.Context(), "mac", 0)
	if err != nil {
		t.Fatal(err)
	}
	if bob.Approve(attempt.ApprovalID, key, 0) != http.StatusNoContent {
		t.Fatal("expected approval by Bob")
	}
	host.settled(runtime.SignInFailed)
	host.wantNoSavedConnection()
	if host.keys.Count() != 0 {
		t.Fatal("unexpected registration was not revoked and discarded")
	}
}
