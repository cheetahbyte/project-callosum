package runtime_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestSomaSignInGetsATokenLimitedToInference(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	pending := p.begin(soma.URL)
	if pending.VerificationURLComplete != soma.URL+"/oauth/device?user_code="+pending.UserCode {
		t.Errorf("approval page with the code = %q", pending.VerificationURLComplete)
	}
	soma.Approve(pending.UserCode, "ada")
	if s := p.settled(runtime.SignInConnected); s.State != runtime.SomaReady || s.Access != runtime.SomaAccessInference {
		t.Fatalf("connected = %+v", s)
	}
	if u := p.rt.ProviderUsage(t.Context()); !strings.Contains(u.Error, "limited to inference") {
		t.Errorf("usage with a limited token = %+v", u)
	}
	// Reading usage is not allowed, but says nothing about the connection.
	if s := p.status(); s.State != runtime.SomaReady {
		t.Errorf("status = %+v", s)
	}
}

// A code the user types on the ordinary page works wherever the shortcut
// cannot be trusted.
func TestSomaApprovalLinkIsUsedOnlyOnTheServersOwnPage(t *testing.T) {
	for name, page := range map[string]string{
		"another host": "https://evil.example/oauth/device?user_code=BCDF-0001",
		"another page": "SELF/dashboard?user_code=BCDF-0001",
		"another code": "SELF/oauth/device?user_code=EVIL-0001",
		"more than it": "SELF/oauth/device?user_code=BCDF-0001&next=https://evil.example",
		"not a URL":    "://",
	} {
		t.Run(name, func(t *testing.T) {
			soma := somatest.New(t)
			soma.CompletePage(strings.Replace(page, "SELF", soma.URL, 1))
			p := newPersonal(t, nil)
			s := p.begin(soma.URL)
			if s.State != runtime.SignInPending || s.VerificationURLComplete != "" || s.VerificationURL != soma.URL+"/oauth/device" {
				t.Fatalf("sign-in = %+v", s)
			}
			soma.Approve(s.UserCode, "ada")
			p.settled(runtime.SignInConnected)
		})
	}
}

func TestSomaTokenWithFullAccessIsRevokedAndNeverSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse bool
		words  string
		live   int
	}{
		"revoked":       {false, "limited to inference", 0},
		"cannot revoke": {true, "revoke it in Soma", 2},
	} {
		t.Run(name, func(t *testing.T) {
			soma := somatest.New(t)
			p := newPersonal(t, nil)
			p.connect(soma, soma.URL, "ada")
			p.choose("ada-upstream", "ada-model")

			soma.Unscoped()
			if tc.refuse {
				soma.RefuseRevocation()
			}
			s := p.begin("")
			if s.VerificationURLComplete != "" || s.VerificationURL == "" {
				t.Errorf("an older Soma's sign-in = %+v", s)
			}
			soma.Approve(s.UserCode, "ada")
			got := p.settled(runtime.SignInFailed)
			if !strings.Contains(got.SignIn.Message, tc.words) || got.State != runtime.SomaReady || got.Access != runtime.SomaAccessInference {
				t.Errorf("status = %+v, sign-in = %+v", got, got.SignIn)
			}
			if want := max(tc.live, 1); soma.Live() != want {
				t.Errorf("live tokens = %d, want %d", soma.Live(), want)
			}
			// The connection made before still works.
			if res, err := p.ask(); err != nil || res.Text != "Hello ada." {
				t.Errorf("reply = %+v, %v", res, err)
			}
		})
	}
}

func TestSomaTokenWithFullAccessSavesNothingOnAFreshRuntime(t *testing.T) {
	soma := somatest.New(t)
	soma.Unscoped()
	p := newPersonal(t, nil)
	soma.Approve(p.begin(soma.URL).UserCode, "ada")
	if s := p.settled(runtime.SignInFailed); s.State != runtime.SomaMissing || soma.Live() != 0 {
		t.Errorf("status = %+v, live tokens = %d", s, soma.Live())
	}
	p.wantNoConnection()
}

// The grant of a sign-in that was replaced meanwhile is stale: only the
// newer sign-in may connect the runtime.
func TestAReplacedSignInsLateTokenIsDiscarded(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	first := p.begin(soma.URL)
	second := make(chan runtime.SomaSignIn, 1)
	soma.OnIssue(func() {
		soma.OnIssue(nil)
		if _, err := p.soma.SignIn(soma.URL, "mac"); err != nil {
			t.Error(err)
		}
		second <- *p.soma.Status(t.Context()).SignIn
	})
	soma.Approve(first.UserCode, "mallory")
	if next := <-second; next.ID == first.ID {
		t.Fatal("the sign-in was not replaced")
	}
	for limit := time.Now().Add(10 * time.Second); soma.Discarded() == 0 && time.Now().Before(limit); {
		time.Sleep(2 * time.Millisecond)
	}
	if soma.Live() != 0 || soma.Discarded() != 1 {
		t.Errorf("live tokens = %d, discarded = %d", soma.Live(), soma.Discarded())
	}
	p.wantNoConnection()
}

// Closing right after the approval must not leave a token nobody holds.
func TestStoppingWhileSomaIssuesTheTokenDiscardsIt(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	s := p.begin(soma.URL)
	closing := make(chan struct{})
	soma.OnIssue(func() {
		go func() { p.soma.Close(); close(closing) }()
		for p.soma.Status(t.Context()).SignIn.State == runtime.SignInPending {
			time.Sleep(time.Millisecond)
		}
	})
	soma.Approve(s.UserCode, "ada")
	receiveSoon(t, closing)
	if soma.Live() != 0 {
		t.Errorf("live tokens = %d", soma.Live())
	}
	p.wantNoConnection()
}

// Connections from before scopes keep working and say what they can do.
func TestAConnectionFromBeforeScopesKeepsWorking(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	p.choose("ada-upstream", "ada-model")
	p.rewrite(func(saved map[string]any) {
		delete(saved, "scope")
		delete(saved, "token_id")
	})
	p.restart()
	if s := p.status(); s.State != runtime.SomaReady || s.Access != runtime.SomaAccessFull {
		t.Errorf("status = %+v", s)
	}
	if res, err := p.ask(); err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Errorf("reply = %+v, %v", res, err)
	}
}
