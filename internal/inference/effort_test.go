package inference

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestEffortIsSentWithEveryRequestOfARun(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", callBlock("c1", "list", `{"path":"."}`)),
		reply("done", soma.StopEnd, nil),
	))
	cfg := f.config()
	cfg.Effort = "high"
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := runAgent(ctx, cfg, "look", nil, (&handler{}).call)
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("outcome %v, err %v", res.Outcome, err)
	}
	if len(f.bodies) != 2 || f.bodies[0].Request.Thinking != "high" || f.bodies[1].Request.Thinking != "high" {
		t.Errorf("tool run sent %d requests without thinking=high in each", len(f.bodies))
	}

	text := newFixture(t, scripted(reply("hi", soma.StopEnd, nil)))
	cfg = text.config()
	cfg.Effort = "off"
	if _, err := Run(ctx, cfg, "hello", nil); err != nil {
		t.Fatal(err)
	}
	if text.bodies[0].Request.Thinking != "off" {
		t.Errorf("text run sent thinking %q", text.bodies[0].Request.Thinking)
	}
}

func TestNoEffortSendsNoneAndAsksSomaNothingElse(t *testing.T) {
	f := newFixture(t, scripted(reply("hi", soma.StopEnd, nil)))
	ctx, _ := deadlineCtx(t, 10*time.Second)
	if err := CheckEffort(ctx, f.config()); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, f.config(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	if f.bodies[0].Request.Thinking != "" || len(f.requests) != 1 {
		t.Errorf("thinking %q, requests %v", f.bodies[0].Request.Thinking, f.requests)
	}
}

func TestUnknownEffortIsRejectedBeforeARun(t *testing.T) {
	f := newFixture(t, scripted(reply("hi", soma.StopEnd, nil)))
	cfg := f.config()
	cfg.Effort = "extreme"
	ctx, _ := deadlineCtx(t, 10*time.Second)
	_, err := Run(ctx, cfg, "hello", nil)
	if ie, ok := errors.AsType[*InputError](err); !ok || ie.Field != "effort" {
		t.Fatalf("err = %v, want an effort InputError", err)
	}
	if err := CheckEffort(ctx, cfg); err == nil {
		t.Error("CheckEffort accepted an unknown effort")
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestCheckEffortAgainstTheCatalog(t *testing.T) {
	no := false
	catalog := []config.ModelInfo{
		{ID: "any-level"},
		{ID: "listed", Thinking: []string{"low", "high"}},
		{ID: "no-reasoning", Reasoning: &no},
		{ID: "mapped", Effort: map[string]string{"low": "", "high": "max"}},
	}
	for _, tc := range []struct {
		model, effort string
		want          string // "" when supported, else text the refusal holds
	}{
		{"any-level", "xhigh", ""},
		{"any-level", "off", ""},
		{"listed", "high", ""},
		{"listed", "medium", "low, high"},
		{"listed", "off", "low, high"},
		{"no-reasoning", "off", ""},
		{"no-reasoning", "low", "does not reason"},
		{"mapped", "high", ""},
		{"mapped", "low", "sends no reasoning effort"},
		{"absent", "low", "does not list model"},
	} {
		t.Run(tc.model+"/"+tc.effort, func(t *testing.T) {
			f := newFixture(t, nil)
			f.info = &wire.Info{Models: catalog}
			cfg := f.config()
			cfg.Model, cfg.Effort = tc.model, tc.effort
			ctx, _ := deadlineCtx(t, 10*time.Second)
			err := CheckEffort(ctx, cfg)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else if ie, ok := errors.AsType[*InputError](err); !ok || ie.Field != "effort" || !strings.Contains(ie.Message, tc.want) {
				t.Fatalf("err = %v, want an effort refusal with %q", err, tc.want)
			}
			if f.infoUpstream != "scripted" {
				t.Errorf("catalog asked for upstream %q", f.infoUpstream)
			}
			if _, posts, _ := f.counts(); posts != 0 {
				t.Errorf("%d inference requests were sent", posts)
			}
		})
	}
}

func TestCheckEffortFailsClosedWhenTheCatalogIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(f *fixture, cfg *Config)
		want string
	}{
		{"no catalog endpoint", func(*fixture, *Config) {}, "could not be verified"},
		{"rejected credential", func(_ *fixture, cfg *Config) { cfg.Token = "wrong-token-value" }, "check the Soma token"},
		{"malformed catalog", func(f *fixture, _ *Config) { f.infoRaw = `{"models": "secret-catalog-text` }, "could not be verified"},
		{"redirect", func(f *fixture, _ *Config) { f.infoRedirect = "http://127.0.0.1:1/elsewhere" }, "could not be verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil)
			cfg := f.config()
			cfg.Effort = "high"
			tc.prep(f, &cfg)
			ctx, _ := deadlineCtx(t, 10*time.Second)
			err := CheckEffort(ctx, cfg)
			ie, ok := errors.AsType[*InputError](err)
			if !ok || ie.Field != "effort" || !strings.Contains(ie.Message, tc.want) {
				t.Fatalf("err = %v, want an effort refusal with %q", err, tc.want)
			}
			for _, private := range []string{"wrong-token-value", "secret-catalog-text", "elsewhere"} {
				if strings.Contains(ie.Message, private) {
					t.Errorf("message leaked %q: %s", private, ie.Message)
				}
			}
		})
	}
}

func TestCheckEffortSendsTheCredentialOnlyAsABearerHeader(t *testing.T) {
	f := newFixture(t, nil)
	f.info = &wire.Info{Models: []config.ModelInfo{{ID: "test-model"}}}
	cfg := f.config()
	cfg.Effort = "low"
	ctx, _ := deadlineCtx(t, 10*time.Second)
	if err := CheckEffort(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if f.infoHeader.Get("Authorization") != "Bearer "+fixtureToken || f.infoHeader.Get(wire.HeaderProtocol) != "2" || f.infoMethod != http.MethodGet {
		t.Errorf("catalog request %s %v", f.infoMethod, f.infoHeader)
	}
}
