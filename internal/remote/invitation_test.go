package remote_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// invite returns an invitation the way a host would compose it.
func (r *runtime) invite(t *testing.T, base, name string) remote.Invitation {
	t.Helper()
	secret, err := r.registry.Invite(name)
	if err != nil {
		t.Fatal(err)
	}
	return remote.Invitation{Address: strings.TrimPrefix(base, "https://"), Fingerprint: r.fingerprint, Secret: secret}
}

func TestInvitationEnrollsOneDeviceOnce(t *testing.T) {
	r := newRuntime(t)
	var accepted atomic.Int32
	base := r.serve(t, whoami(r.registry, &accepted))
	invitation := r.invite(t, base, "laptop")
	if list := r.registry.List(); len(list) != 0 {
		t.Fatalf("an unredeemed invitation enrolled a client: %+v", list)
	}

	enrollment, err := invitation.Redeem(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if enrollment.Name != "laptop" || enrollment.Address != invitation.Address || enrollment.Fingerprint != r.fingerprint {
		t.Fatalf("enrollment names %q at %q pinned to %q", enrollment.Name, enrollment.Address, enrollment.Fingerprint)
	}
	got := do(t, httpClient(t, enrollment), newRequest(t, http.MethodPost, base+"/command"))
	if got.status != http.StatusOK || got.body != "client:laptop" {
		t.Fatalf("enrolled device got %d %q", got.status, got.body)
	}

	if _, err := invitation.Redeem(t.Context()); !errors.Is(err, remote.ErrInvitationRefused) {
		t.Fatalf("replayed invitation: %v", err)
	}
	if list := r.registry.List(); len(list) != 1 {
		t.Fatalf("replay changed the clients: %+v", list)
	}
}

// redeemDirectly posts a redemption to handler without a network, so that it
// can run on a fake clock.
func redeemDirectly(t *testing.T, handler http.Handler, secret string) int {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/enroll", strings.NewReader(`{"secret":"`+secret+`"}`))
	handler.ServeHTTP(w, req)
	return w.Code
}

func TestInvitationExpiresAfterTenMinutes(t *testing.T) {
	r := newRuntime(t)
	synctest.Test(t, func(t *testing.T) {
		handler := r.registry.Handler(http.NotFoundHandler())
		late, err := r.registry.Invite("late")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		timely, err := r.registry.Invite("timely")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(9 * time.Minute)
		if code := redeemDirectly(t, handler, late); code != http.StatusForbidden {
			t.Errorf("invitation redeemed after ten minutes: HTTP %d", code)
		}
		if code := redeemDirectly(t, handler, timely); code != http.StatusCreated {
			t.Errorf("invitation refused after nine minutes: HTTP %d", code)
		}
	})
}

func TestInviteRefusesInvalidAndUsedNames(t *testing.T) {
	r := newRuntime(t)
	r.pair(t, "Laptop")
	if err := r.registry.Revoke("Laptop"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]error{
		"":         remote.ErrInvalidClientName,
		"my phone": remote.ErrInvalidClientName,
		"laptop":   remote.ErrClientNameUsed,
	} {
		if secret, err := r.registry.Invite(name); !errors.Is(err, want) || secret != "" {
			t.Errorf("Invite(%q): %v, want %v", name, err, want)
		}
	}
}

func TestInvitingANameAgainReplacesItsInvitation(t *testing.T) {
	r := newRuntime(t)
	base := r.serve(t, http.NotFoundHandler())
	lost, phone, fresh := r.invite(t, base, "laptop"), r.invite(t, base, "phone"), r.invite(t, base, "Laptop")
	if _, err := lost.Redeem(t.Context()); !errors.Is(err, remote.ErrInvitationRefused) {
		t.Fatalf("replaced invitation: %v", err)
	}
	for _, invitation := range []remote.Invitation{phone, fresh} {
		if _, err := invitation.Redeem(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInvitationSecretIsNotSentToAServerWithAnotherCertificate(t *testing.T) {
	r, other := newRuntime(t), newRuntime(t)
	var reached atomic.Int32
	base := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }), remote.ServerTLS(other.cert))
	_, err := r.invite(t, base, "laptop").Redeem(t.Context())
	if !errors.Is(err, remote.ErrPinMismatch) || errors.Is(err, remote.ErrEnrollmentUncertain) {
		t.Fatalf("redeemed against another certificate: %v", err)
	}
	if reached.Load() != 0 {
		t.Fatal("the other server received a request")
	}
}

func TestLostRedemptionResponseIsUncertain(t *testing.T) {
	r := newRuntime(t)
	handler := r.registry.Handler(http.NotFoundHandler())
	base := serve(t, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		handler.ServeHTTP(httptest.NewRecorder(), req)
		panic(http.ErrAbortHandler) // the response never leaves the runtime
	}), remote.ServerTLS(r.cert))
	invitation := r.invite(t, base, "laptop")
	_, err := invitation.Redeem(t.Context())
	if !errors.Is(err, remote.ErrEnrollmentUncertain) || strings.Contains(err.Error(), invitation.Secret) {
		t.Fatalf("lost response: %v", err)
	}
	if list := r.registry.List(); len(list) != 1 || list[0].Name != "laptop" {
		t.Fatalf("the enrolled client is not listed for revocation: %+v", list)
	}
}

func TestInvitationSurvivesAFailedStore(t *testing.T) {
	r := newRuntime(t)
	base := r.serve(t, http.NotFoundHandler())
	invitation := r.invite(t, base, "laptop")
	dir := filepath.Dir(r.path)
	if err := os.Rename(dir, dir+".gone"); err != nil {
		t.Fatal(err)
	}
	_, err := invitation.Redeem(t.Context())
	if err == nil || errors.Is(err, remote.ErrInvitationRefused) || errors.Is(err, remote.ErrEnrollmentUncertain) {
		t.Fatalf("redemption without a store: %v", err)
	}
	if err := os.Rename(dir+".gone", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := invitation.Redeem(t.Context()); err != nil {
		t.Fatalf("retry after the store recovered: %v", err)
	}
}

func TestConcurrentRedemptionsEnrollOneDevice(t *testing.T) {
	r := newRuntime(t)
	invitation := r.invite(t, r.serve(t, http.NotFoundHandler()), "laptop")
	errs := make(chan error)
	for range 8 {
		go func() {
			_, err := invitation.Redeem(t.Context())
			errs <- err
		}()
	}
	enrolled := 0
	for range 8 {
		if err := <-errs; err == nil {
			enrolled++
		} else if !errors.Is(err, remote.ErrInvitationRefused) {
			t.Error(err)
		}
	}
	if enrolled != 1 || len(r.registry.List()) != 1 {
		t.Fatalf("%d redemptions enrolled, clients: %+v", enrolled, r.registry.List())
	}
}

func TestInvitationTextRoundTripsAndRejectsDamage(t *testing.T) {
	want := remote.Invitation{Address: "host.example:8443", Fingerprint: "sha256:" + strings.Repeat("ab", 32), Secret: "synthetic-secret"}
	text := want.Encode()
	if strings.ContainsAny(text, " \n\"'") {
		t.Fatalf("invitation is not one word: %q", text)
	}
	if got, err := remote.ParseInvitation(text + "\n"); err != nil || got != want {
		t.Fatalf("parsed %+v, %v", got, err)
	}
	for name, damaged := range map[string]string{
		"empty":          "",
		"truncated":      text[:len(text)-9],
		"other text":     "cal1.some.token",
		"no fingerprint": remote.Invitation{Address: want.Address, Secret: want.Secret}.Encode(),
		"no secret":      remote.Invitation{Address: want.Address, Fingerprint: want.Fingerprint}.Encode(),
		"no port":        remote.Invitation{Address: "host.example", Fingerprint: want.Fingerprint, Secret: want.Secret}.Encode(),
		"address path":   remote.Invitation{Address: "user@host.example:8443/x", Fingerprint: want.Fingerprint, Secret: want.Secret}.Encode(),
	} {
		if _, err := remote.ParseInvitation(damaged); err == nil || strings.Contains(err.Error(), want.Secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPairingANameDirectlyEndsItsInvitation(t *testing.T) {
	r := newRuntime(t)
	invitation := r.invite(t, r.serve(t, http.NotFoundHandler()), "laptop")
	r.pair(t, "laptop")
	if _, err := invitation.Redeem(t.Context()); !errors.Is(err, remote.ErrInvitationRefused) {
		t.Fatalf("invitation for a paired name: %v", err)
	}
}

func TestInvitationSomaCommitment(t *testing.T) {
	const prefix = "callosum-invite."
	const legacy = `{"address":"host.example:8443","fingerprint":"sha256:abababababababababababababababababababababababababababababababab","secret":"synthetic-secret"}`
	encode := func(body string) string { return prefix + base64.RawURLEncoding.EncodeToString([]byte(body)) }
	i, err := remote.ParseInvitation(encode(legacy))
	if err != nil || i.SomaKey != "" || i.Encode() != encode(legacy) {
		t.Fatalf("legacy invitation did not round-trip unchanged: %v", err)
	}
	i.SomaKey = "sha256:" + strings.Repeat("12", 32)
	if got, err := remote.ParseInvitation(i.Encode()); err != nil || got != i {
		t.Fatalf("committed invitation did not round-trip: %v", err)
	}
	for _, key := range []string{`""`, `null`, `42`, `"sha256:bad"`} {
		if _, err := remote.ParseInvitation(encode(strings.TrimSuffix(legacy, "}") + `,"soma_key":` + key + "}")); err == nil {
			t.Errorf("accepted malformed commitment %s", key)
		}
	}
}
