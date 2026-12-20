package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// These tests cover the command's part in settings and skills: its flags,
// listings and wording. The decisions are tested on the runtime itself in
// internal/runtime.

// settingsFixture is a gateway that answers "ok", a workspace, a data
// directory and a home, with the environment of a child that uses them.
type settingsFixture struct {
	t              *testing.T
	p              *scripted
	dir, data, hom string
	env            []string
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	f := &settingsFixture{t: t, dir: t.TempDir(), data: t.TempDir(), hom: t.TempDir()}
	f.p = newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	f.env = []string{"SOMA_URL=" + f.p.srv.URL, "SOMA_TOKEN=fixture-token-value", "SOMA_UPSTREAM=fixture", "CALLOSUM_HOME=" + f.data, "HOME=" + f.hom}
	return f
}

// put writes content to the file at the path parts below root.
func (f *settingsFixture) put(content, root string, parts ...string) {
	f.t.Helper()
	name := filepath.Join(append([]string{root}, parts...)...)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		f.t.Fatal(err)
	}
	writeFile(f.t, name, content)
}

func (f *settingsFixture) skill(root, name, body string) {
	f.t.Helper()
	f.put("---\nname: "+name+"\ndescription: About "+name+"\n---\n"+body+"\n", root, ".agents", "skills", name, "SKILL.md")
}

func (f *settingsFixture) run(args ...string) (out, diag string, code int) {
	f.t.Helper()
	return runChild(f.t, f.dir, f.env, args...)
}

// last is the latest model request.
func (f *settingsFixture) last() wire.Request {
	f.t.Helper()
	reqs := f.p.requests()
	if len(reqs) == 0 {
		f.t.Fatal("no model request")
	}
	return reqs[len(reqs)-1]
}

func TestConfigShowsSourcesWithoutTheToken(t *testing.T) {
	f := newSettingsFixture(t)
	f.put("model = \"user-model\"\neffort = \"low\"\n", f.data, "config.toml")
	f.put("effort = \"medium\"\n", f.dir, ".callosum", "config.toml")
	out, diag, code := f.run("--model", "flag-model", "config")
	if code != 0 || diag != "" {
		t.Fatalf("status %d: %s", code, diag)
	}
	wantParts(t, out, `endpoint="`+f.p.srv.URL+`" source=env`, `upstream="fixture" source=env`, `model="flag-model" source=request`,
		"effort=medium source=project", "token=set source=env", "status=loaded")
	if strings.Contains(out, "fixture-token-value") {
		t.Errorf("the listing shows the token:\n%s", out)
	}
	if out, _, _ = f.run("config"); !strings.Contains(out, `model="user-model" source=user`) {
		t.Errorf("without --model:\n%s", out)
	}
	if len(f.p.requests()) != 0 {
		t.Error("config contacted the gateway")
	}

	// A project file that names where data goes is refused, value unseen.
	f.put("endpoint = \"https://hidden-value.example\"\n", f.dir, ".callosum", "config.toml")
	for _, args := range [][]string{{"config"}, {"prompt"}, {"--ephemeral", "prompt"}} {
		_, diag, code = f.run(args...)
		if code != 2 || !strings.Contains(diag, "config.toml") || strings.Contains(diag, "hidden-value") {
			t.Errorf("%v with an invalid project file: status %d: %s", args, code, diag)
		}
	}
	if len(f.p.requests()) != 0 {
		t.Error("a refused settings file reached the gateway")
	}
}

func TestModelAndEffortFlagsReachTheProvider(t *testing.T) {
	f := newSettingsFixture(t)
	f.put("model = \"test-model\"\n", f.data, "config.toml")
	_, diag, code := f.run("--effort", "high", "prompt")
	if code != 0 || f.last().Model != "test-model" || f.last().Thinking != "high" {
		t.Fatalf("status %d, sent %q %q: %s", code, f.last().Model, f.last().Thinking, diag)
	}
	wantParts(t, diag, `settings endpoint_source=env upstream="fixture" upstream_source=env model="test-model" model_source=user effort=high effort_source=request`)
	conv := field(t, diag, "conversation=")

	if _, diag, code = f.run("--ephemeral", "--model", "other-model", "prompt"); code != 0 || f.last().Model != "other-model" || f.last().Thinking != "" {
		t.Fatalf("ephemeral: status %d, sent %q %q: %s", code, f.last().Model, f.last().Thinking, diag)
	}
	sent := len(f.p.requests())
	_, diag, code = f.run("--model", "low-model", "--effort", "high", "prompt")
	if code != 1 || !strings.Contains(diag, "it supports: off, low") || !strings.Contains(diag, "--effort default") || !strings.Contains(diag, "nothing was sent") {
		t.Errorf("unsupported effort: status %d: %s", code, diag)
	}
	if len(f.p.requests()) != sent {
		t.Error("an unsupported effort sent a request")
	}

	// A handoff that names a model starts the new conversation on it.
	_, diag, code = f.run("--model", "other-model", "handoff", conv, "carry on")
	if code != 0 || f.last().Model != "other-model" || !strings.Contains(diag, `model_switch from="test-model"`) {
		t.Errorf("handoff: status %d: %s", code, diag)
	}
	if _, diag, code = f.run("resume", conv, "more"); code != 0 || f.last().Model != "test-model" || !strings.Contains(diag, "model_source=conversation") {
		t.Errorf("the source moved: status %d, model %q: %s", code, f.last().Model, diag)
	}
}

func TestSkillsListingAndSkillFlag(t *testing.T) {
	f := newSettingsFixture(t)
	f.env = append(f.env, "SOMA_MODEL=test-model")
	f.skill(f.hom, "review", "USER-REVIEW-RULE")
	f.skill(f.dir, "review", "PROJECT-REVIEW-RULE")
	f.skill(f.dir, "tidy", "TIDY-RULE")
	out, diag, code := runChild(t, f.dir, []string{"HOME=" + f.hom, "CALLOSUM_HOME=" + f.data}, "skills")
	if code != 0 || diag != "" {
		t.Fatalf("status %d: %s", code, diag)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("listing:\n%s", out)
	}
	wantParts(t, lines[0], "skill=review source=user path=~/.agents/skills/review/SKILL.md", `description="About review"`)
	wantParts(t, lines[1], "skill=review source=project", "shadowed_by=user")
	wantParts(t, lines[2], "skill=tidy source=project path=.agents/skills/tidy/SKILL.md", "invocation=explicit")
	if strings.Contains(out, "RULE") {
		t.Errorf("the listing shows instructions:\n%s", out)
	}

	_, diag, code = f.run("--skill", "review", "--skill", "tidy", "prompt")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	wantParts(t, diag, "skill=loaded name=review source=user", "skill=loaded name=tidy source=project", "trust=untrusted")
	if sys := f.last().System; !strings.Contains(sys, "USER-REVIEW-RULE") || !strings.Contains(sys, "TIDY-RULE") || strings.Contains(sys, "PROJECT-REVIEW-RULE") || strings.Contains(diag, "RULE") {
		t.Errorf("system prompt:\n%s\ndiagnostics:\n%s", sys, diag)
	}
	conv := field(t, diag, "conversation=")
	if _, diag, code = f.run("resume", conv, "again"); code != 0 || strings.Contains(f.last().System, "RULE") || strings.Contains(diag, "skill=") {
		t.Errorf("the continuation reactivated a skill: status %d: %s", code, diag)
	}

	sent := len(f.p.requests())
	if _, diag, code = f.run("--skill", "missing", "prompt"); code != 1 || !strings.Contains(diag, "missing") || !strings.Contains(diag, "callosum skills") || !strings.Contains(diag, "nothing was sent") {
		t.Errorf("unknown skill: status %d: %s", code, diag)
	}
	if len(f.p.requests()) != sent {
		t.Error("an unknown skill sent a request")
	}
}

func TestSettingsFlagsAreRefusedWhereTheyDoNotApply(t *testing.T) {
	f := newSettingsFixture(t)
	for _, args := range [][]string{
		{"--skill", "tidy", "skills"}, {"--skill", "tidy", "history", "x"}, {"--skill", "tidy", "ask", "run", "why"}, {"--skill", "tidy", "config"},
		{"--model", "m", "skills"}, {"--model", "m", "resume"}, {"--effort", "low", "steer", "run", "x"}, {"--model", "", "prompt"}, {"--effort", " ", "prompt"},
		{"--timeout", "1m", "config"}, {"config", "extra"}, {"skills", "extra"},
	} {
		if _, diag, code := f.run(args...); code != 2 || !strings.Contains(diag, "Usage:") {
			t.Errorf("%q: status %d: %s", args, code, diag)
		}
	}
	if _, diag, code := f.run("--effort", "extreme", "config"); code != 2 || !strings.Contains(diag, "--effort") {
		t.Errorf("unknown effort: status %d: %s", code, diag)
	}
}

// A whole session in the test process changes model and effort and sends
// a skill, through the session's transport and the runtime.
func TestSessionSettingsAndSkillCommands(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("ok") })
	tr, dir := transportFor(t, p)
	tr.home = t.TempDir()
	f := &settingsFixture{t: t}
	f.skill(dir, "tidy", "TIDY-RULE")
	lines := []string{"one", "/model other-model", "two", "/effort high", "/skill tidy three", "four", "/skill missing five", "/effort extreme", "/skills", "/model"}
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, In: strings.NewReader(strings.Join(lines, "\n") + "\n"), Out: &out, Err: &diag, Workspace: dir}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	var got []string
	for _, r := range p.reqs {
		skill := ""
		if strings.Contains(r.System, "TIDY-RULE") {
			skill = "tidy"
		}
		text := r.Messages[len(r.Messages)-1].Text()
		got = append(got, strings.Join([]string{text[max(0, len(text)-5):], r.Model, r.Thinking, skill}, "|"))
	}
	handoff := p.reqs[1].Messages
	p.mu.Unlock()
	want := []string{"one|test-model||", "oktwo|other-model||", "three|other-model|high|tidy", "four|other-model|high|"}
	if !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
	if len(handoff) != 1 || !strings.Contains(handoff[0].Text(), "handoff record") || !strings.Contains(handoff[0].Text(), "user: one") {
		t.Errorf("the handoff did not carry the record: %+v", handoff)
	}
	d := diag.String()
	for _, part := range []string{`model switched from "test-model"`, "missing", "the settings were not changed", "conversation "} {
		if !strings.Contains(d, part) {
			t.Errorf("diagnostics lack %q:\n%s", part, d)
		}
	}
	for _, part := range []string{"skill=tidy source=project", `model="other-model" source=request`, "effort=high source=request", "token=set"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("stdout lacks %q:\n%s", part, out.String())
		}
	}
	if strings.Contains(d+out.String(), "fixture-token") || strings.Contains(d+out.String(), "RULE") {
		t.Error("the session shows a credential or skill text")
	}
}
