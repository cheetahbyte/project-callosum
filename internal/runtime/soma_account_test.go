package runtime_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var adaPrefers = somatest.Preferences{Upstream: "ada-upstream", Model: "ada-model", ReasoningEffort: "high"}

func lastTurn(t *testing.T, soma *somatest.Server) somatest.Turn {
	t.Helper()
	turns := soma.Turns()
	if len(turns) == 0 {
		t.Fatal("no turn reached Soma")
	}
	return turns[len(turns)-1]
}

func TestRuntimesShareTheirAccountsDefaultUntilOneIsOverridden(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", adaPrefers)
	mac, host := newPersonal(t, nil), newPersonal(t, nil)
	for _, p := range []*personal{mac, host} {
		if s := p.connect(soma, soma.URL, "ada"); s.Model != "ada-model" || s.Effort != "high" || s.ModelSource != "account" || s.EffortSource != "account" {
			t.Fatalf("connected = %+v", s)
		}
	}
	turn := func(p *personal, model, effort string) {
		t.Helper()
		if res, err := p.ask(); err != nil || res.Text != "Hello ada." {
			t.Fatalf("reply = %+v, %v", res, err)
		}
		if got, want := lastTurn(t, soma), (somatest.Turn{User: "ada", Upstream: "ada-upstream", Model: model, Effort: effort}); got != want {
			t.Errorf("turn = %+v, want %+v", got, want)
		}
	}
	turn(mac, "ada-model", "high")

	save, err := host.soma.ChooseModel(t.Context(), "ada-upstream", "ada-other", "low")
	if err == nil {
		err = save()
	}
	if err != nil {
		t.Fatal(err)
	}
	// A change in Soma reaches the next new conversation, without a restart
	// or a look at the status, but not the runtime with its own choice.
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-other"})
	turn(mac, "ada-other", "")
	soma.Prefer("ada", adaPrefers)
	turn(mac, "ada-model", "high")
	turn(host, "ada-other", "low")
	host.restart()
	if s := host.status(); s.ModelSource != "connection" || s.Effort != "low" || s.Account == nil || s.Account.Model != "ada-model" {
		t.Errorf("overridden = %+v, account = %+v", s, s.Account)
	}

	if save, err = host.soma.ChooseModel(t.Context(), "", "", ""); err == nil {
		err = save()
	}
	if err != nil {
		t.Fatal(err)
	}
	turn(host, "ada-model", "high")
	if _, err := host.soma.ChooseModel(t.Context(), "ada-upstream", "ada-other", "high"); err == nil {
		t.Error("an effort the model does not support was accepted")
	}
}

func TestLastKnownAccountDefaultServesWhileSomaDoesNotProvideIt(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", adaPrefers)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	p.restart()
	for _, status := range []int{http.StatusInternalServerError, http.StatusNotFound} {
		soma.FailPreferences(status)
		if s := p.status(); s.State != runtime.SomaReady || s.Model != "ada-model" {
			t.Errorf("%d: status = %+v", status, s)
		}
		if res, err := p.ask(); err != nil || res.Text != "Hello ada." {
			t.Errorf("%d: reply = %+v, %v", status, res, err)
		}
	}
	if r := p.rt.ReadReadiness(); !r.Configured || r.Model != "ada-model" {
		t.Errorf("offline readiness = %+v", r)
	}
}

func TestUnusableAccountDefaultsAreIgnored(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	for _, bad := range []somatest.Preferences{
		{Upstream: "ada-upstream"}, {Model: "ada-model"}, {Upstream: "a\nb", Model: "m"}, {ReasoningEffort: "extreme"},
	} {
		soma.Prefer("ada", bad)
		if s := p.connect(soma, soma.URL, "ada"); s.State != runtime.SomaReady || s.Upstream != "" || s.Model != "" || s.Effort != runtime.EffortDefault {
			t.Errorf("%+v: status = %+v", bad, s)
		}
	}
	if _, err := p.ask(); err == nil || !strings.Contains(err.Error(), "Soma account") {
		t.Errorf("a run without a model = %v", err)
	}
}

func TestAnotherAccountInheritsNeitherChoiceNorDefault(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", adaPrefers)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	p.choose("ada-upstream", "ada-other")
	soma.FailPreferences(http.StatusInternalServerError)
	if s := p.connect(soma, "", "ben"); s.User != "ben" || s.Upstream != "" || s.Model != "" || *s.Account != (runtime.SomaAccount{}) {
		t.Errorf("another account = %+v, prefers %+v", s, s.Account)
	}
}

func TestAccountDefaultReachesAnExistingMainChat(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", adaPrefers)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	a, err := p.rt.CreateAssistant(t.Context(), "helper")
	if err != nil {
		t.Fatal(err)
	}
	say := func(model inference.Config, want somatest.Turn) {
		t.Helper()
		if _, err := p.rt.AssistantChat(deadline(t), a.ID, "Hi", runtime.AgentRunOptions{Model: model}); err != nil {
			t.Fatal(err)
		}
		want.User, want.Upstream = "ada", "ada-upstream"
		if got := lastTurn(t, soma); got != want {
			t.Errorf("turn = %+v, want %+v", got, want)
		}
	}
	say(inference.Config{}, somatest.Turn{Model: "ada-model", Effort: "high"})
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-other", ReasoningEffort: "low"})
	say(inference.Config{}, somatest.Turn{Model: "ada-other", Effort: "low"})
	// What a message names wins, also over the effort.
	say(inference.Config{Upstream: "ada-upstream", Model: "ada-model", Effort: "medium"}, somatest.Turn{Model: "ada-model", Effort: "medium"})
	say(inference.Config{Effort: "off"}, somatest.Turn{Model: "ada-other", Effort: "off"})
}

// A changed preference picks models for new conversations. It neither moves
// saved ones nor keeps them from being handed off.
func TestAccountDefaultLeavesSavedConversationsAlone(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-other", ReasoningEffort: "low"})
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	var conversation string
	if _, err := p.rt.Run(deadline(t), runtime.Request{Prompt: "Hi"}, func(e runtime.Event) {
		if e.Kind == runtime.EventAccepted {
			conversation = e.Accepted.ConversationID
		}
	}); err != nil {
		t.Fatal(err)
	}
	soma.Prefer("ada", somatest.Preferences{Upstream: "elsewhere", Model: "new", ReasoningEffort: "xhigh"})
	p.status()
	for name, req := range map[string]runtime.Request{
		"continue": {Prompt: "more", Conversation: conversation}, "handoff": {Prompt: "next", HandoffOf: conversation},
	} {
		if res, err := p.rt.Run(deadline(t), req, nil); err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Errorf("%s = %+v, %v", name, res, err)
		} else if got := lastTurn(t, soma); got.Upstream != "ada-upstream" || got.Model != "ada-other" {
			t.Errorf("%s used %+v", name, got)
		}
	}
}

func TestEphemeralRunFollowsTheAccountWithoutWriting(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	soma.Prefer("ada", adaPrefers)
	before := p.files()
	if _, err := p.rt.Run(deadline(t), runtime.Request{Prompt: "Hi", Ephemeral: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := lastTurn(t, soma); got.Model != "ada-model" || got.Effort != "high" {
		t.Errorf("turn = %+v", got)
	}
	if after := p.files(); after != before {
		t.Errorf("files %s, before %s", after, before)
	}
}

func TestDisconnectingRevokesOnlyThisRuntimesToken(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", adaPrefers)
	mac, host := newPersonal(t, nil), newPersonal(t, nil)
	mac.connect(soma, soma.URL, "ada")
	host.connect(soma, soma.URL, "ada")
	pending := mac.begin("")

	if message := mac.disconnect(); message != "" {
		t.Errorf("message = %q", message)
	}
	if s := mac.status(); s.State != runtime.SomaMissing || s.Model != "" || s.SignIn.State != runtime.SignInCancelled || soma.Live() != 1 {
		t.Errorf("status = %+v, live tokens = %d", s, soma.Live())
	}
	soma.Approve(pending.UserCode, "ada") // too late
	mac.wantNoConnection()
	if message := mac.disconnect(); message != "" {
		t.Errorf("disconnecting again = %q", message)
	}
	if res, err := host.ask(); err != nil || res.Text != "Hello ada." {
		t.Errorf("the other runtime = %+v, %v", res, err)
	}
}

func TestDisconnectingWithoutSomasConfirmationSaysWhatToDo(t *testing.T) {
	soma := somatest.New(t)
	for name, prepare := range map[string]func(*personal){
		"Soma refuses":       func(*personal) { soma.RefuseRevocation() },
		"damaged connection": func(p *personal) { p.rewrite(func(c map[string]any) { delete(c, "token") }) },
	} {
		p := newPersonal(t, nil)
		p.connect(soma, soma.URL, "ada")
		prepare(p)
		if message := p.disconnect(); !strings.Contains(message, "revoke it in Soma") {
			t.Errorf("%s: message = %q", name, message)
		}
		p.wantNoConnection()
	}
}

// A connection from before token IDs were kept can still be revoked.
func TestDisconnectingAnOlderConnectionRevokesItsToken(t *testing.T) {
	soma := somatest.New(t)
	p := newPersonal(t, nil)
	p.connect(soma, soma.URL, "ada")
	p.rewrite(func(c map[string]any) { delete(c, "token_id"); delete(c, "scope") })
	if message := p.disconnect(); message != "" || soma.Live() != 0 {
		t.Errorf("message = %q, live tokens = %d", message, soma.Live())
	}
}
