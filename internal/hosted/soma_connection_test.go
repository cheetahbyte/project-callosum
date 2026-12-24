//go:build darwin || linux

package hosted_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// serveUnconfigured serves a personal runtime with no Soma settings at all.
func (e *durableEnv) serveUnconfigured() *personalHost {
	e.t.Helper()
	rt := runtime.New(runtime.Options{DataDir: e.dataDir, Workspace: e.workspace, Seams: runtime.Seams{Sleep: func(ctx context.Context, _ time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Millisecond):
		}
	}}})
	th := serveHost(e.t, e.path, hosted.Options{Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	return &personalHost{testHost: th, rt: rt, base: "https://" + th.host.RemoteAddr()}
}

func unusedSoma(t *testing.T) *durableEnv {
	t.Helper()
	return newDurableEnv(t, func(int, *somaSession) { t.Error("another Soma server was used") })
}

func signIn(ctx context.Context, t *testing.T, c *client.Client, endpoint string) runtime.SomaSignIn {
	t.Helper()
	s, err := c.SignInSoma(ctx, endpoint)
	if err != nil || s.SignIn == nil || s.SignIn.State != runtime.SignInPending || s.SignIn.UserCode == "" {
		t.Fatalf("sign-in = %s, %v", dump(s), err)
	}
	return *s.SignIn
}

func signInEnded(ctx context.Context, t *testing.T, c *client.Client, want runtime.SomaSignInState) runtime.SomaStatus {
	t.Helper()
	for {
		s, err := c.Soma(ctx)
		if err != nil || strings.Contains(dump(s), somatest.TokenPrefix) || strings.Contains(dump(s), "device-secret") {
			t.Fatalf("status = %s, %v", dump(s), err)
		}
		if s.SignIn == nil || s.SignIn.State != runtime.SignInPending {
			if s.SignIn == nil || s.SignIn.State != want {
				t.Fatalf("status = %s, want %s", dump(s), want)
			}
			return s
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestPairedDevicesConnectTheirOwnRuntimeToSoma(t *testing.T) {
	ctx := testCtx(t)
	soma := somatest.New(t)
	type person struct {
		env  *durableEnv
		host *personalHost
		mac  *client.Client
		chat string
	}
	people := map[string]*person{}
	for _, name := range []string{"ada", "ben"} {
		p := &person{env: unusedSoma(t)}
		p.host = p.env.serveUnconfigured()
		device := p.env.pairDevice(ctx, "mac")
		first := remoteClient(t, p.host.base, device)
		code := signIn(ctx, t, first, soma.URL).UserCode
		first.CloseIdleConnections() // the Mac sleeps while its user approves
		soma.Approve(code, name)
		p.mac = remoteClient(t, p.host.base, device)
		if s := signInEnded(ctx, t, p.mac, runtime.SignInConnected); s.State != runtime.SomaReady || s.User != name {
			t.Fatalf("%s = %s", name, dump(s))
		}
		catalog, err := p.mac.Models(ctx)
		if err != nil || len(catalog.Models) != 2 || catalog.Models[0].Upstream != name+"-upstream" {
			t.Fatalf("%s's models = %s, %v", name, dump(catalog), err)
		}
		if s, err := p.mac.ChooseSomaModel(ctx, name+"-upstream", name+"-model", ""); err != nil || s.Model != name+"-model" {
			t.Fatalf("choose = %s, %v", dump(s), err)
		}
		if err := p.host.stop(); err != nil {
			t.Fatal(err)
		}
		p.host = p.env.serveUnconfigured()
		p.mac = remoteClient(t, p.host.base, device)
		p.chat = createHosted(ctx, t, p.host.rt, "helper").ID
		endHostedTurn(ctx, t, p.mac, say(ctx, t, p.mac, p.chat, "one", "Hi").RunID, "Hello "+name+".")
		people[name] = p
	}

	ada, ben := people["ada"], people["ben"]
	soma.Revoke("ada")
	if s, err := ada.mac.Soma(ctx); err != nil || s.State != runtime.SomaRejected {
		t.Fatalf("revoked = %s, %v", dump(s), err)
	}
	failed := follow(ctx, t, ada.mac, say(ctx, t, ada.mac, ada.chat, "two", "Hi").RunID, client.Latest())
	if _, err := failed.end(ctx); err != nil {
		t.Fatal(err)
	}
	if r := failed.view.Result; r == nil || r.Failure == nil || r.Failure.Category != "auth" || strings.Contains(dump(failed.view), somatest.TokenPrefix) {
		t.Fatalf("revoked turn = %s", dump(failed.view))
	}
	endHostedTurn(ctx, t, ben.mac, say(ctx, t, ben.mac, ben.chat, "two", "Hi").RunID, "Hello ben.")
	soma.Approve(signIn(ctx, t, ada.mac, "").UserCode, "ada")
	signInEnded(ctx, t, ada.mac, runtime.SignInConnected)
	endHostedTurn(ctx, t, ada.mac, say(ctx, t, ada.mac, ada.chat, "three", "Hi").RunID, "Hello ada.")
}

func TestHostsFollowOneAccountAndDisconnectAlone(t *testing.T) {
	ctx := testCtx(t)
	soma := somatest.New(t)
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-model", ReasoningEffort: "high"})
	var macs [2]*client.Client
	var chats [2]string
	for i := range macs {
		e := unusedSoma(t)
		h := e.serveUnconfigured()
		macs[i] = remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
		s := signIn(ctx, t, macs[i], soma.URL)
		if s.VerificationURLComplete == "" {
			t.Errorf("no approval page with the code: %s", dump(s))
		}
		soma.Approve(s.UserCode, "ada")
		if s := signInEnded(ctx, t, macs[i], runtime.SignInConnected); s.Model != "ada-model" || s.ModelSource != "account" || s.Access != runtime.SomaAccessInference {
			t.Fatalf("host %d = %s", i, dump(s))
		}
		chats[i] = createHosted(ctx, t, h.rt, "helper").ID
	}
	first, second := macs[0], macs[1]
	if s, err := first.ChooseSomaModel(ctx, "ada-upstream", "ada-other", "low"); err != nil || s.Model != "ada-other" || s.Effort != "low" || s.ModelSource != "connection" {
		t.Fatalf("choose = %s, %v", dump(s), err)
	}
	if s, err := second.Soma(ctx); err != nil || s.Model != "ada-model" {
		t.Errorf("the other host = %s, %v", dump(s), err)
	}
	endHostedTurn(ctx, t, first, say(ctx, t, first, chats[0], "one", "Hi").RunID, "Hello ada.")
	if turns := soma.Turns(); turns[len(turns)-1] != (somatest.Turn{User: "ada", Upstream: "ada-upstream", Model: "ada-other", Effort: "low"}) {
		t.Errorf("turns = %+v", turns)
	}
	_, err := first.ChooseSomaModel(ctx, "ada-upstream", "", "")
	wantCode(t, "half a target", err, wire.CodeInvalidRequest)
	if s, err := first.ChooseSomaModel(ctx, "", "", ""); err != nil || s.Model != "ada-model" || s.ModelSource != "account" {
		t.Errorf("following the account again = %s, %v", dump(s), err)
	}

	soma.RefuseRevocation()
	if s, err := first.DisconnectSoma(ctx); err != nil || s.State != runtime.SomaMissing || !strings.Contains(s.Message, "revoke it in Soma") {
		t.Errorf("disconnect = %s, %v", dump(s), err)
	}
	endHostedTurn(ctx, t, second, say(ctx, t, second, chats[1], "one", "Hi").RunID, "Hello ada.")
}

func TestSomaSignInEndsWithACancelOrTheDevicesRevocation(t *testing.T) {
	ctx := testCtx(t)
	soma := somatest.New(t)
	e := unusedSoma(t)
	h := e.serveUnconfigured()
	mac, lost := remoteClient(t, h.base, e.pairDevice(ctx, "mac")), remoteClient(t, h.base, e.pairDevice(ctx, "lost"))

	pending := signIn(ctx, t, mac, soma.URL)
	if s, err := mac.CancelSomaSignIn(ctx, pending.ID); err != nil || s.SignIn.State != runtime.SignInCancelled || s.State != runtime.SomaMissing {
		t.Fatalf("cancel = %s, %v", dump(s), err)
	}
	soma.Approve(pending.UserCode, "ada") // too late

	// Whoever holds a lost device must not finish connecting their account.
	taken := signIn(ctx, t, lost, soma.URL)
	if err := client.New(e.path).RevokeClient(ctx, "lost"); err != nil {
		t.Fatal(err)
	}
	soma.Approve(taken.UserCode, "thief")
	if s := signInEnded(ctx, t, mac, runtime.SignInCancelled); s.State != runtime.SomaMissing {
		t.Fatalf("after revocation = %s", dump(s))
	}
	_, err := lost.SignInSoma(ctx, soma.URL)
	wantCode(t, "revoked device", err, wire.CodeRevoked)
	_, err = mac.SignInSoma(ctx, "http://soma.example")
	wantCode(t, "plain http", err, wire.CodeInvalidRequest)
	_, err = mac.ChooseSomaModel(ctx, "ada-upstream", "ada-model", "")
	wantCode(t, "model without a connection", err, wire.CodeInvalidRequest)
	// A request sent before the end may still bring a token. The host revokes
	// it, and stopping waits for that.
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(e.dataDir, "soma.json")); !os.IsNotExist(err) || soma.Live() != 0 {
		t.Errorf("connection file: %v, live tokens %d", err, soma.Live())
	}
}

func TestStoppingTheHostEndsAnOpenSomaSignIn(t *testing.T) {
	ctx := testCtx(t)
	soma := somatest.New(t)
	e := unusedSoma(t)
	h := e.serveUnconfigured()
	signIn(ctx, t, client.New(e.path), soma.URL)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	e.serveUnconfigured()
	if s, err := client.New(e.path).Soma(ctx); err != nil || s.SignIn != nil || s.State != runtime.SomaMissing {
		t.Fatalf("after restart = %s, %v", dump(s), err)
	}
}

func TestInMemoryHostHasNoSomaConnection(t *testing.T) {
	ctx := testCtx(t)
	path, _, _ := setup(t, hosted.Options{}, []string{"unused"})
	_, err := client.New(path).Soma(ctx)
	wantCode(t, "status", err, wire.CodeInvalidRequest)
	_, err = client.New(path).SignInSoma(ctx, "https://soma.example")
	wantCode(t, "sign-in", err, wire.CodeInvalidRequest)
}
