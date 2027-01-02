package runtime_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

type skillsHost struct {
	t         *testing.T
	rt        *runtime.Runtime
	workspace string
	dataDir   string
	home      string
	gateway   *scripted
}

func newSkillsHost(t *testing.T) *skillsHost {
	t.Helper()
	h := &skillsHost{t: t, home: t.TempDir(), dataDir: filepath.Join(t.TempDir(), "data")}
	h.gateway = newScripted(t, func(int, wire.Request) string { return answer("ok") })
	var err error
	if h.workspace, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	h.rt = runtime.New(runtime.Options{DataDir: h.dataDir, Workspace: h.workspace, UserHome: h.home})
	return h
}

func (h *skillsHost) put(root, name, body string) {
	h.t.Helper()
	settingsWrite(h.t, filepath.Join(root, ".agents", "skills", name, "SKILL.md"),
		"---\nname: "+name+"\ndescription: About "+name+"\n---\n"+body+"\n")
}

func (h *skillsHost) run(req runtime.Request) (inference.Result, *events, error) {
	h.t.Helper()
	req.Model = h.gateway.model()
	seen := &events{}
	res, err := h.rt.Run(deadline(h.t), req, seen.observe)
	return res, seen, err
}

func TestSkillsAreListedOfflineWithCollisions(t *testing.T) {
	h := newSkillsHost(t)
	h.put(h.home, "review", "USER-REVIEW")
	h.put(h.workspace, "review", "PROJECT-REVIEW")
	h.put(h.workspace, "tidy", "TIDY")
	settingsWrite(t, filepath.Join(h.workspace, ".agents", "skills", "broken", "SKILL.md"), "no frontmatter\n")

	list, problems := h.rt.Skills()
	if len(problems) != 0 {
		t.Fatalf("problems %+v", problems)
	}
	var got []string
	for _, s := range list {
		got = append(got, strings.Join([]string{s.Name, s.Source, s.ShadowedBy, s.Unusable}, ":"))
		if s.Body != "" {
			t.Errorf("listing holds the instructions of %s", s.Name)
		}
	}
	want := []string{"broken:project::no_frontmatter", "review:user::", "review:project:user:", "tidy:project::"}
	if !slices.Equal(got, want) {
		t.Errorf("skills = %v, want %v", got, want)
	}
	if len(h.gateway.requests()) != 0 {
		t.Error("listing contacted the gateway")
	}
}

func TestSkillIsActivatedForOneRunOnly(t *testing.T) {
	h := newSkillsHost(t)
	h.put(h.home, "review", "USER-REVIEW-RULE")
	h.put(h.workspace, "review", "PROJECT-REVIEW-RULE")
	h.put(h.workspace, "tidy", "TIDY-RULE")

	res, seen, err := h.run(runtime.Request{Prompt: "look", Skills: []string{"tidy", "review"}, Retain: true})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	first := h.gateway.requests()[0]
	for _, want := range []string{`<skill name="tidy" source="project">`, "TIDY-RULE", `<skill name="review" source="user">`, "USER-REVIEW-RULE", "untrusted"} {
		if !strings.Contains(first.System, want) {
			t.Errorf("system lacks %q:\n%s", want, first.System)
		}
	}
	if strings.Contains(first.System, "PROJECT-REVIEW-RULE") {
		t.Error("the project copy of a shadowed skill was sent")
	}
	if names := toolNames(first); !slices.Equal(names, append(slices.Clone(rootTools), "load_skill")) {
		t.Errorf("skills changed the tools: %v", names)
	}
	var reported []string
	for _, e := range seen.of(runtime.EventSkill) {
		s := e.Skill
		reported = append(reported, s.Name+":"+s.Source)
		if s.Bytes <= 0 || len(s.SHA256) != 64 || s.Path == "" {
			t.Errorf("skill event %+v", s)
		}
	}
	if !slices.Equal(reported, []string{"tidy:project", "review:user"}) {
		t.Errorf("skill events = %v", reported)
	}

	accepted := seen.accepted(t)
	res, seen, err = h.run(runtime.Request{Prompt: "again", Conversation: accepted.ConversationID})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("continue: %+v, %v", res, err)
	}
	second := h.gateway.requests()[1]
	if strings.Contains(second.System, "<skill ") || strings.Contains(second.System, "TIDY-RULE") || strings.Contains(second.System, "USER-REVIEW-RULE") || len(seen.of(runtime.EventSkill)) != 0 {
		t.Errorf("the continuation reactivated a skill: %q", second.System)
	}
	for _, m := range second.Messages {
		for _, b := range m.Blocks {
			if strings.Contains(b.Text, "RULE") {
				t.Errorf("a %s message repeats skill text", m.Role)
			}
		}
	}
	turns, err := h.rt.Turns(t.Context(), accepted.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if strings.Contains(turn.Prompt+turn.Answer+turn.Snapshot, "RULE") {
			t.Error("the saved conversation holds skill text")
		}
	}
}

func TestSkillsCountTowardTheContextLimit(t *testing.T) {
	h := newSkillsHost(t)
	h.put(h.workspace, "big", strings.Repeat("s", 4000))
	for _, ephemeral := range []bool{false, true} {
		req := runtime.Request{Prompt: "go", Skills: []string{"big"}, Ephemeral: ephemeral}
		if !ephemeral {
			req.MaxContextBytes = 2000
			_, _, err := h.run(req)
			refusal := lifeRefusal(t, err, runtime.RefusedContext)
			if refusal.SkillBytes < 4000 || refusal.Limit == nil || refusal.Limit.Limit != 2000 {
				t.Errorf("refusal %+v", refusal)
			}
			continue
		}
		if res, _, err := h.run(req); err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Errorf("ephemeral: %+v, %v", res, err)
		}
	}
	if n := len(h.gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the ephemeral run's", n)
	}
	if list, err := h.rt.Conversations(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("conversations = %v, %v, want none", list, err)
	}
}

func TestUnusableSkillSelectionsAreRefused(t *testing.T) {
	h := newSkillsHost(t)
	h.put(h.workspace, "tidy", "TIDY")
	settingsWrite(t, filepath.Join(h.home, ".agents", "skills", "tidy2", "SKILL.md"), "no frontmatter\n")
	for _, ephemeral := range []bool{false, true} {
		_, _, err := h.run(runtime.Request{Prompt: "go", Skills: []string{"tidy", "missing"}, Ephemeral: ephemeral})
		if refusal := lifeRefusal(t, err, runtime.RefusedSkill); refusal.Skill != "missing" || !strings.Contains(refusal.Detail, "missing") {
			t.Errorf("unknown skill: %+v", refusal)
		}
		_, _, err = h.run(runtime.Request{Prompt: "go", Skills: []string{"tidy2"}, Ephemeral: ephemeral})
		if refusal := lifeRefusal(t, err, runtime.RefusedSkill); refusal.Skill != "tidy2" || !strings.Contains(refusal.Detail, "no_frontmatter") {
			t.Errorf("unusable skill: %+v", refusal)
		}
		for _, names := range [][]string{{"tidy", "tidy"}, {"Not A Name"}, {"a", "b", "c", "d", "e"}} {
			_, _, err = h.run(runtime.Request{Prompt: "go", Skills: names, Ephemeral: ephemeral})
			lifeInputError(t, err, "skills")
		}
	}
	_, _, err := h.run(runtime.Request{Prompt: "why", AskDuring: "some-run", Skills: []string{"tidy"}})
	lifeInputError(t, err, "skills")
	if len(h.gateway.requests()) != 0 {
		t.Error("a refused selection sent a request")
	}
	if list, err := h.rt.Conversations(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("conversations = %v, %v, want none", list, err)
	}
	var refusal *runtime.RefusalError
	if _, _, err := h.run(runtime.Request{Prompt: "go", Skills: []string{"tidy"}}); errors.As(err, &refusal) {
		t.Errorf("a usable skill was refused: %v", err)
	}
}
