package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// personal is one person's runtime with a data directory of its own. Its
// environment defaults are env.
type personal struct {
	t         *testing.T
	rt        *runtime.Runtime
	soma      *runtime.SomaConnector
	dataDir   string
	workspace string
	env       map[string]string
}

func newPersonal(t *testing.T, env map[string]string) *personal {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &personal{t: t, dataDir: filepath.Join(t.TempDir(), "data"), workspace: workspace, env: env}
	p.restart()
	t.Cleanup(func() { p.soma.Close() })
	return p
}

// restart replaces the runtime and its connector, as a new process would.
func (p *personal) restart() {
	if p.soma != nil {
		p.soma.Close()
	}
	p.rt = runtime.New(runtime.Options{
		DataDir: p.dataDir, Workspace: p.workspace, Environment: func(key string) string { return p.env[key] },
		Seams: runtime.Seams{Sleep: func(ctx context.Context, _ time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Millisecond):
			}
		}},
	})
	p.soma = p.rt.OpenSomaConnector()
}

func (p *personal) begin(endpoint string) runtime.SomaSignIn {
	p.t.Helper()
	ready, err := p.soma.SignIn(endpoint, "mac")
	if err != nil {
		p.t.Fatal(err)
	}
	receiveSoon(p.t, ready)
	return *p.status().SignIn
}

func (p *personal) status() runtime.SomaStatus {
	p.t.Helper()
	s := p.soma.Status(p.t.Context())
	if data, _ := json.Marshal(s); strings.Contains(string(data), somatest.TokenPrefix) || strings.Contains(string(data), "device-secret") || strings.Contains(string(data), "private") {
		p.t.Fatalf("status leaked a secret or server text: %s", data)
	}
	return s
}

func (p *personal) settled(want runtime.SomaSignInState) runtime.SomaStatus {
	p.t.Helper()
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(2 * time.Millisecond) {
		s := p.status()
		if s.SignIn.State == runtime.SignInPending {
			continue
		}
		if s.SignIn.State != want {
			p.t.Fatalf("sign-in = %+v, want %s", s.SignIn, want)
		}
		return s
	}
	p.t.Fatal("the sign-in never ended")
	return runtime.SomaStatus{}
}

func (p *personal) connect(soma *somatest.Server, endpoint, user string) runtime.SomaStatus {
	p.t.Helper()
	soma.Approve(p.begin(endpoint).UserCode, user)
	return p.settled(runtime.SignInConnected)
}

func (p *personal) choose(upstream, model string) {
	p.t.Helper()
	save, err := p.soma.ChooseModel(p.t.Context(), upstream, model, "")
	if err == nil {
		err = save()
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *personal) ask() (inference.Result, error) {
	return p.rt.Run(deadline(p.t), runtime.Request{Prompt: "Hi"}, nil)
}

func (p *personal) file() string { return filepath.Join(p.dataDir, "soma.json") }

func (p *personal) disconnect() string {
	p.t.Helper()
	revoke, err := p.soma.Disconnect()
	if err != nil {
		p.t.Fatal(err)
	}
	return revoke(p.t.Context())
}

// files names every file of the data directory with its time of change.
func (p *personal) files() string {
	p.t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(p.dataDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			_, _ = fmt.Fprintln(&b, path, info.Size(), info.ModTime())
		}
		return err
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return b.String()
}

// rewrite edits the saved connection, as another version would have left it.
func (p *personal) rewrite(edit func(map[string]any)) {
	p.t.Helper()
	data, err := os.ReadFile(p.file())
	saved := map[string]any{}
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	edit(saved)
	if data, _ = json.Marshal(saved); err == nil {
		err = os.WriteFile(p.file(), data, 0o600)
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *personal) wantNoConnection() {
	p.t.Helper()
	entries, err := os.ReadDir(p.dataDir)
	if err != nil && !os.IsNotExist(err) {
		p.t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "soma") {
			p.t.Errorf("%s was saved", e.Name())
		}
	}
}

func receiveSoon(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
	}
}

func TestSomaSignInKeepsEachPersonsAccountAcrossRestartAndRevocation(t *testing.T) {
	soma := somatest.New(t)
	ada, ben := newPersonal(t, nil), newPersonal(t, nil)
	if s := ada.status(); s.State != runtime.SomaMissing || s.Source != runtime.SomaSourceNone || s.SignIn != nil {
		t.Fatalf("before sign-in = %+v", s)
	}
	pending := ada.begin(soma.URL)
	if pending.State != runtime.SignInPending || pending.UserCode == "" || pending.VerificationURL != soma.URL+"/oauth/device" || pending.ExpiresAt == nil || pending.ExpiresAt.Location() != time.UTC {
		t.Fatalf("sign-in = %+v", pending)
	}
	ada.wantNoConnection()
	soma.Approve(pending.UserCode, "ada")
	if s := ada.settled(runtime.SignInConnected); s.State != runtime.SomaReady || s.Source != runtime.SomaSourceConnection || s.User != "ada" || s.Endpoint != soma.URL {
		t.Fatalf("connected = %+v", s)
	}
	ben.connect(soma, soma.URL, "ben")

	for name, p := range map[string]*personal{"ada": ada, "ben": ben} {
		p.restart()
		info, err := os.Lstat(p.file())
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("connection file = %v, %v", info, err)
		}
		catalog := p.rt.ModelCatalog(t.Context())
		if catalog.Error != "" || len(catalog.Upstreams) != 1 || catalog.Upstreams[0] != name+"-upstream" {
			t.Fatalf("%s's catalog = %+v", name, catalog)
		}
		p.choose(name+"-upstream", name+"-model")
		if res, err := p.ask(); err != nil || res.Text != "Hello "+name+"." {
			t.Fatalf("%s's reply = %+v, %v", name, res, err)
		}
	}

	soma.Revoke("ada")
	if s := ada.status(); s.State != runtime.SomaRejected || s.Source != runtime.SomaSourceConnection {
		t.Fatalf("revoked = %+v", s)
	}
	if res, err := ada.ask(); err != nil || res.Failure == nil || res.Failure.Category != inference.FailAuth || !strings.Contains(res.Failure.Message, "connect Soma again") {
		t.Fatalf("revoked reply = %+v, %v", res, err)
	}
	if res, err := ben.ask(); err != nil || res.Text != "Hello ben." {
		t.Fatalf("ben's reply = %+v, %v", res, err)
	}
	// Reconnecting at the endpoint in use keeps the chosen model.
	if s := ada.connect(soma, "", "ada"); s.State != runtime.SomaReady || s.Model != "ada-model" {
		t.Fatalf("reconnected = %+v", s)
	}
	if res, err := ada.ask(); err != nil || res.Text != "Hello ada." {
		t.Fatalf("reply after reconnecting = %+v, %v", res, err)
	}
}

func TestSomaSignInThatIsNotApprovedSavesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(*somatest.Server, *personal, runtime.SomaSignIn)
		want runtime.SomaSignInState
	}{
		"cancelled": {func(_ *somatest.Server, p *personal, s runtime.SomaSignIn) { p.soma.Cancel(s.ID) }, runtime.SignInCancelled},
		"revoked device": {func(_ *somatest.Server, p *personal, _ runtime.SomaSignIn) {
			p.soma.CancelOwned("phone") // somebody else's revocation changes nothing
			p.soma.CancelOwned("mac")
		}, runtime.SignInCancelled},
		"denied": {func(soma *somatest.Server, _ *personal, s runtime.SomaSignIn) {
			soma.Refuse(s.UserCode, "access_denied")
		}, runtime.SignInDenied},
		"expired": {func(soma *somatest.Server, _ *personal, s runtime.SomaSignIn) {
			soma.Refuse(s.UserCode, "expired_token")
		}, runtime.SignInExpired},
		"refused": {func(soma *somatest.Server, _ *personal, s runtime.SomaSignIn) {
			soma.Refuse(s.UserCode, "invalid_grant")
		}, runtime.SignInFailed},
		"host stopped": {func(_ *somatest.Server, p *personal, _ runtime.SomaSignIn) { p.soma.Close() }, runtime.SignInFailed},
	} {
		t.Run(name, func(t *testing.T) {
			soma := somatest.New(t)
			p := newPersonal(t, nil)
			tc.end(soma, p, p.begin(soma.URL))
			if s := p.settled(tc.want); s.State != runtime.SomaMissing || s.SignIn.UserCode != "" || s.SignIn.VerificationURL != "" {
				t.Errorf("status = %+v", s)
			}
			p.wantNoConnection()
			if soma.Live() != 0 {
				t.Error("a token was issued")
			}
		})
	}
}

// The token can arrive after the user cancelled: it is neither saved nor
// left valid.
func TestCancellingWhileSomaIssuesTheTokenDiscardsIt(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	s := p.begin(soma.URL)
	issued := make(chan struct{})
	soma.OnIssue(func() {
		p.soma.Cancel(s.ID)
		close(issued)
	})
	soma.Approve(s.UserCode, "ada")
	receiveSoon(t, issued)
	p.settled(runtime.SignInCancelled)
	for limit := time.Now().Add(10 * time.Second); soma.Discarded() == 0 && time.Now().Before(limit); {
		time.Sleep(2 * time.Millisecond)
	}
	if soma.Live() != 0 || soma.Discarded() != 1 {
		t.Errorf("live tokens = %d, discarded = %d", soma.Live(), soma.Discarded())
	}
	p.wantNoConnection()
}

func TestANewSignInReplacesTheOpenOne(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	first := p.begin(soma.URL)
	second := p.begin(soma.URL)
	if first.ID == second.ID || first.UserCode == second.UserCode {
		t.Fatalf("sign-ins %+v and %+v", first, second)
	}
	p.soma.Cancel(first.ID) // a late cancel of the first leaves the second open
	soma.Approve(second.UserCode, "ada")
	p.settled(runtime.SignInConnected)
}

func TestSomaEndpointsThatCannotSignInAreRefused(t *testing.T) {
	p := newPersonal(t, nil)
	for _, endpoint := range []string{"", "soma.example", "http://soma.example", "https://user:pw@soma.example", "https://soma.example/?token=x"} {
		if _, err := p.soma.SignIn(endpoint, ""); err == nil || strings.Contains(err.Error(), "pw") {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
	elsewhere := somatest.New(t)
	elsewhere.ApprovalPage("https://evil.example/oauth/device")
	if s := p.begin(elsewhere.URL); s.State != runtime.SignInFailed || s.VerificationURL != "" || !strings.Contains(s.Message, "outside its own address") {
		t.Errorf("foreign approval page = %+v", s)
	}
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer target.Close()
	redirecting := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer redirecting.Close()
	if s := p.begin(redirecting.URL); s.State != runtime.SignInFailed || redirected {
		t.Errorf("redirecting endpoint = %+v, followed = %t", s, redirected)
	}
	unsupported := httptest.NewServer(http.NotFoundHandler())
	defer unsupported.Close()
	if s := p.begin(unsupported.URL); s.State != runtime.SignInFailed || !strings.Contains(s.Message, "does not offer device sign-in") {
		t.Errorf("unsupported server = %+v", s)
	}
	p.wantNoConnection()
}

func TestManualSomaConfigurationStaysUntilASignInIsApproved(t *testing.T) {
	manual := newScripted(t, func(int, wire.Request) string { return answer("manual") })
	soma := somatest.New(t)
	p := newPersonal(t, map[string]string{"SOMA_URL": manual.srv.URL, "SOMA_TOKEN": "operator-token", "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "test-model"})
	reply := func(want string) {
		t.Helper()
		if res, err := p.ask(); err != nil || res.Text != want {
			t.Fatalf("reply = %+v, %v; want %q", res, err, want)
		}
	}
	reply("manual")
	s := p.begin(soma.URL)
	reply("manual")
	p.soma.Cancel(s.ID)
	reply("manual")
	if _, err := p.soma.ChooseModel(t.Context(), "fixture", "test-model", ""); err == nil {
		t.Error("a manual configuration's model was changed")
	}

	p.connect(soma, soma.URL, "ada")
	p.choose("ada-upstream", "ada-model")
	reply("Hello ada.")
	shown, err := p.rt.Settings(inference.Config{})
	if err != nil || shown.Endpoint.Source != "connection" || shown.Model.Source != "connection" || !shown.TokenSet {
		t.Errorf("settings = %+v, %v", shown, err)
	}

	// Neither a revoked nor a damaged connection falls back to the operator's token.
	soma.Revoke("ada")
	if res, err := p.ask(); err != nil || res.Outcome != inference.OutcomeFailed {
		t.Errorf("revoked = %+v, %v", res, err)
	}
	before := len(manual.requests())
	for name, damage := range map[string]func() error{
		"readable by others": func() error { return os.Chmod(p.file(), 0o644) }, //nolint:gosec // The test needs an unsafe file.
		"not JSON":           func() error { return os.WriteFile(p.file(), []byte("private"), 0o600) },
	} {
		if err := damage(); err != nil {
			t.Fatal(err)
		}
		if res, err := p.ask(); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
		if s := p.status(); s.State != runtime.SomaUnavailable {
			t.Errorf("%s: status = %+v", name, s)
		}
	}
	if len(manual.requests()) != before {
		t.Error("the operator's configuration was used in place of the connection")
	}
	if s := p.connect(soma, soma.URL, "ada"); s.State != runtime.SomaReady {
		t.Errorf("reconnecting over a damaged connection = %+v", s)
	}
}

func TestChosenSomaModelAppliesToAnExistingAssistantChat(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	a, err := p.rt.CreateAssistant(t.Context(), "helper")
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"ada-model", "ada-other"} {
		p.choose("ada-upstream", model)
		if res, err := p.rt.AssistantChat(deadline(t), a.ID, "Hi", runtime.AgentRunOptions{}); err != nil || res.Text != "Hello ada." {
			t.Fatalf("%s: %+v, %v", model, res, err)
		}
		turns := soma.Turns()
		if got := turns[len(turns)-1]; got != (somatest.Turn{User: "ada", Upstream: "ada-upstream", Model: model}) {
			t.Errorf("turn used %+v, want %s", got, model)
		}
	}
	if _, err := p.soma.ChooseModel(t.Context(), "ben-upstream", "ben-model", ""); err == nil {
		t.Error("a model Soma does not list was accepted")
	}
	// The slash is spelling, not another server: saved chats stay usable.
	if s := p.connect(soma, soma.URL+"/", "ada"); s.Endpoint != soma.URL || s.Model != "ada-other" {
		t.Errorf("reconnected = %+v", s)
	}
	// Another server gets neither the old token nor the old model.
	other := somatest.New(t)
	if s := p.connect(other, other.URL, "zoe"); s.User != "zoe" || s.Upstream != "" || s.Model != "" {
		t.Errorf("another server = %+v", s)
	}
}
