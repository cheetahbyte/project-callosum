//go:build darwin || linux

package hosted

import (
	"context"
	"errors"
	"io"

	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const otherSomaKey = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func enrollmentHost(t *testing.T, delegation *runtime.SomaDelegation) *harness {
	t.Helper()
	opts := accessOptions(t)
	opts.Run = nil
	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	opts.Runtime = runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir(), SomaDelegation: delegation, Environment: func(string) string { return "" }, Seams: runtime.Seams{Sleep: func(ctx context.Context, _ time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Millisecond):
		}
	}}})
	return serveHarness(t, listenHost(t, opts), unixClient(opts.SocketPath))
}

func redeemSomaInvite(ctx context.Context, t *testing.T, h *harness, name string) (remote.Invitation, remote.Enrollment) {
	t.Helper()
	local := client.New(h.path)
	defer local.CloseIdleConnections()
	invited, err := local.InviteClient(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := remote.ParseInvitation(invited.Invitation)
	if err != nil {
		t.Fatal(err)
	}
	paired, err := invitation.Redeem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return invitation, paired
}

func TestPairedClientEnrollsSomaFromInvitation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	soma := somatest.NewDirect(t, "ada")
	authority := soma.Authority("ada")
	h := enrollmentHost(t, &runtime.SomaDelegation{Account: "ada", Issuer: soma.Issuer, Roots: soma.Roots, Keys: &somatest.Keys{}})
	invitation, paired := redeemSomaInvite(ctx, t, h, "mac")
	second, observer := redeemSomaInvite(ctx, t, h, "phone")
	if invitation.SomaKey == "" || second.SomaKey != invitation.SomaKey {
		t.Fatal("invitations must carry the same committed key")
	}
	if r := h.do(http.MethodPost, "/v1/soma/enroll", []byte(`{"credential_expires_at":0}`)); r.status != http.StatusForbidden {
		t.Fatalf("socket enrollment: HTTP %d", r.status)
	}
	mac := accessClient(t, "https://"+paired.Address, paired)
	expires := time.Now().Add(time.Hour).Unix()
	result, err := mac.EnrollSoma(ctx, invitation.SomaKey, expires)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID == "" || result.Thumbprint != invitation.SomaKey || !result.ExpiresAt.After(time.Now()) || result.CredentialExpiresAt != expires {
		t.Fatal("enrollment does not match invitation or requested expiry")
	}
	assertSomaStatusPrivate(ctx, t, paired, result.ApprovalID)
	assertSomaStatusPrivate(ctx, t, observer, result.ApprovalID)
	if code := authority.Approve(result.ApprovalID, result.Thumbprint, expires); code != http.StatusNoContent {
		t.Fatalf("approval: HTTP %d", code)
	}
	for {
		status, statusErr := mac.Soma(ctx)
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		if status.SignIn != nil && status.SignIn.State == runtime.SignInConnected && status.State == runtime.SomaReady && status.User == "ada" {
			break
		}
		if status.SignIn == nil || status.SignIn.State != runtime.SignInPending {
			t.Fatalf("unexpected Soma status: %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}
	assertSomaStatusPrivate(ctx, t, paired, result.ApprovalID)
	catalog, err := mac.Models(ctx)
	if err != nil || !slices.ContainsFunc(catalog.Models, func(m runtime.CatalogModel) bool { return m.Upstream == "local" && m.ID == "m1" }) {
		t.Fatalf("catalog = %+v, %v", catalog, err)
	}
}

func TestSomaEnrollmentUnavailableWithoutDelegation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	h := enrollmentHost(t, nil)
	invitation, paired := redeemSomaInvite(ctx, t, h, "mac")
	if invitation.SomaKey != "" {
		t.Fatal("invitation unexpectedly committed a Soma key")
	}
	mac := accessClient(t, "https://"+paired.Address, paired)
	if _, err := mac.EnrollSoma(ctx, otherSomaKey, 0); !errors.Is(err, client.ErrSomaEnrollmentUnavailable) {
		t.Fatalf("enroll = %v", err)
	}
}

func assertSomaStatusPrivate(ctx context.Context, t *testing.T, paired remote.Enrollment, approvalID string) {
	t.Helper()
	c, err := paired.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+paired.Address+"/v1/soma", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status: HTTP %d, %v", resp.StatusCode, err)
	}
	if strings.Contains(string(body), `"approval_id"`) || strings.Contains(string(body), approvalID) {
		t.Fatal("status exposed the approval ID")
	}
}

func TestSomaEnrollmentCancelsMismatchedKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	soma := somatest.NewDirect(t, "ada")
	h := enrollmentHost(t, &runtime.SomaDelegation{Account: "ada", Issuer: soma.Issuer, Roots: soma.Roots, Keys: &somatest.Keys{}})
	_, paired := redeemSomaInvite(ctx, t, h, "mac")
	mac := accessClient(t, "https://"+paired.Address, paired)
	if result, err := mac.EnrollSoma(ctx, otherSomaKey, 0); !errors.Is(err, client.ErrSomaKeyMismatch) || result != (runtime.SomaEnrollment{}) {
		t.Fatalf("enroll returned approval data or wrong error: %v", err)
	}
	s, err := mac.Soma(ctx)
	if err != nil || s.SignIn == nil || s.SignIn.State != runtime.SignInCancelled {
		t.Fatalf("status = %+v, %v", s, err)
	}
}

func TestSomaEnrollmentFallbackWithOldPeers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	path := filepath.Join(shortDir(t), "legacy.sock")
	var calls atomic.Int32
	legacy := &http.Server{ReadHeaderTimeout: waitLimit, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	})}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- legacy.Serve(ln) }()
	t.Cleanup(func() {
		_ = legacy.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	c := client.New(path)
	defer c.CloseIdleConnections()
	for _, key := range []string{"", "malformed"} {
		if _, err := c.EnrollSoma(ctx, key, 0); !errors.Is(err, client.ErrSomaEnrollmentUnverified) {
			t.Fatalf("unverified enrollment: %v", err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("enrollment without a valid commitment contacted the host")
	}
	if _, err := c.EnrollSoma(ctx, otherSomaKey, 0); !errors.Is(err, client.ErrSomaEnrollmentUnavailable) {
		t.Fatalf("legacy host: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("verified enrollment did not reach the old host once")
	}
}
