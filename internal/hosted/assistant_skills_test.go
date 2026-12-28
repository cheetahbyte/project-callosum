//go:build darwin || linux

package hosted_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	hostwire "github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func putSkill(t *testing.T, root, name, text string) {
	t.Helper()
	dir := filepath.Join(root, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// serveWithHome is servePersonal for a host whose user has skills in home.
// The returned function reports what the model was sent, in order.
func (e *durableEnv) serveWithHome(home string) (*personalHost, func() []string) {
	e.t.Helper()
	var mu sync.Mutex
	var sent []string
	rt := runtime.New(runtime.Options{
		DataDir: e.dataDir, Workspace: e.workspace, UserHome: home,
		Environment: func(key string) string {
			return map[string]string{"SOMA_URL": e.f.srv.URL, "SOMA_TOKEN": somaToken, "SOMA_UPSTREAM": "scripted", "SOMA_MODEL": "test-model"}[key]
		},
		Seams: runtime.Seams{},
	})
	e.f.request = func(r wire.Request) {
		text, err := json.Marshal(r)
		if err != nil {
			e.t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, string(text))
	}
	th := serveHost(e.t, e.path, hosted.Options{Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	return &personalHost{testHost: th, rt: rt, base: "https://" + th.host.RemoteAddr()}, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}
}

func TestSkillOfTheHostIsListedAndActivatedForOneTurn(t *testing.T) {
	ctx := testCtx(t)
	home := t.TempDir()
	putSkill(t, home, "review", "---\nname: review\ndescription: Host review\n---\nHOST_SKILL_BODY\n")
	putSkill(t, home, "tidy", "---\nname: tidy\ndescription: Host tidy\n---\nTIDY_BODY\n")
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Done.")
	})
	// The host's checkout is not part of a main chat.
	putSkill(t, e.workspace, "release", "---\nname: release\ndescription: Checkout only\n---\nCHECKOUT_BODY\n")
	h, sent := e.serveWithHome(home)
	ada := createHosted(ctx, t, h.rt, "ada")
	device := e.pairDevice(ctx, "mac")
	mac := remoteClient(t, h.base, device)

	list, err := mac.Skills(ctx)
	if err != nil || len(list.Skills) != 2 || list.Skills[0] != (runtime.SkillItem{Name: "review", Source: "user", Description: "Host review"}) || list.Skills[1].Name != "tidy" {
		t.Fatalf("skills = %s, %v", dump(list), err)
	}

	message := hostwire.AssistantChatRequest{RequestID: "one", Prompt: "Look", Skill: "review"}
	started, err := mac.SendAssistantChat(ctx, ada.ID, message)
	if err != nil {
		t.Fatal(err)
	}
	endHostedTurn(ctx, t, mac, started.Run.RunID, "Done.")
	plain := say(ctx, t, mac, ada.ID, "two", "Again")
	endHostedTurn(ctx, t, mac, plain.RunID, "Done.")
	if got := sent(); len(got) != 2 || !strings.Contains(got[0], "HOST_SKILL_BODY") || strings.Contains(got[1], "HOST_SKILL_BODY") {
		t.Fatalf("model requests = %q; want the skill in the first only", got)
	}

	resend := func(when string, c *client.Client) {
		t.Helper()
		again, sendErr := c.SendAssistantChat(ctx, ada.ID, message)
		if sendErr != nil || !again.Duplicate || again.Run.RunID != started.Run.RunID {
			t.Fatalf("%s: resend = %s, %v; want the same turn", when, dump(again), sendErr)
		}
	}
	resend("retained", mac)
	for _, skill := range []string{"", "tidy"} {
		changed := message
		changed.Skill = skill
		_, err = mac.SendAssistantChat(ctx, ada.ID, changed)
		wantCode(t, "same ID with skill "+skill, err, hostwire.CodeRequestConflict)
	}
	if err = h.stop(); err != nil {
		t.Fatal(err)
	}
	h, _ = e.serveWithHome(home)
	resend("after restart", remoteClient(t, h.base, device))
	e.wantModelRequests(2)
}

func TestSkillTravelsWithAttachments(t *testing.T) {
	ctx := testCtx(t)
	home, file := t.TempDir(), filepath.Join(t.TempDir(), "notes.txt")
	putSkill(t, home, "review", "---\nname: review\ndescription: Host review\n---\nHOST_SKILL_BODY\n")
	if err := os.WriteFile(file, []byte("ATTACHED_TEXT"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := attachment.Read([]string{file})
	if err != nil {
		t.Fatal(err)
	}
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Seen.")
	})
	h, sent := e.serveWithHome(home)
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	started, err := mac.SendAssistantChat(ctx, ada.ID, hostwire.AssistantChatRequest{RequestID: "one", Prompt: "Look", Skill: "review"}, files...)
	if err != nil {
		t.Fatal(err)
	}
	endHostedTurn(ctx, t, mac, started.Run.RunID, "Seen.")
	if got := sent(); len(got) != 1 || !strings.Contains(got[0], "HOST_SKILL_BODY") || !strings.Contains(got[0], "notes.txt") {
		t.Fatalf("model requests = %q; want the skill and the file", got)
	}
}

func TestSkillTheHostCannotUseStartsNothing(t *testing.T) {
	ctx := testCtx(t)
	home := t.TempDir()
	putSkill(t, home, "broken", "no frontmatter")
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("a refused skill reached the model") })
	putSkill(t, e.workspace, "release", "---\nname: release\ndescription: Checkout only\n---\nCHECKOUT_BODY\n")
	h, _ := e.serveWithHome(home)
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	for _, skill := range []string{"missing", "broken", "release", "../review"} {
		_, err := mac.SendAssistantChat(ctx, ada.ID, hostwire.AssistantChatRequest{RequestID: "x", Prompt: "Hi", Skill: skill})
		wantCode(t, skill, err, hostwire.CodeInvalidRequest)
		if err == nil || !strings.Contains(err.Error(), "skill") || !strings.Contains(err.Error(), skill) || strings.Contains(err.Error(), home) {
			t.Errorf("%s refused with %v; want the skill named without a host path", skill, err)
		}
	}
	// Runs in the host's own workspace still take no skill from a paired client.
	_, err := mac.Start(ctx, hostwire.StartRequest{RequestID: "y", Prompt: "Hi", Skill: "broken"})
	wantCode(t, "workspace run", err, hostwire.CodeInvalidRequest)
	if view := readChat(ctx, t, mac, ada.ID); len(view.Turns) != 0 {
		t.Fatalf("chat = %s", dump(view))
	}
}

func TestProjectTurnsAreReadOnlyThroughTheOwningAssistant(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("w", "start_work", `{"project":"garden","instructions":"plant roses"}`)
		case 1:
			s.answer("Started.")
		case 2:
			if s.wait(gate) {
				s.answer("Planted.")
			}
		case 3:
			s.answer("The garden is planted.")
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	h := e.servePersonal()
	project, err := h.rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	ada, bob := addHostedAgent(ctx, t, h.rt, project.ID, "ada"), addHostedAgent(ctx, t, h.rt, project.ID, "bob")
	device := e.pairDevice(ctx, "mac")
	mac := remoteClient(t, h.base, device)
	source := say(ctx, t, mac, ada.ID, "plant", "Plant the garden")
	for range 3 {
		receive(ctx, t, e.f.dispatched) // the last is the project work
	}
	started := readChat(ctx, t, mac, ada.ID).Turns[0].ProjectWork
	if len(started) != 1 {
		t.Fatalf("project work = %s", dump(started))
	}
	work := started[0]
	view, err := mac.AssistantProjectTurns(ctx, ada.ID, work.RunID)
	if err != nil || view.ID != work.ConversationID || len(view.Turns) != 1 || view.Turns[0].Outcome != runtime.OutcomeUnfinished {
		t.Fatalf("turns of running work = %s, %v", dump(view), err)
	}
	endHostedTurn(ctx, t, mac, source.RunID, "Started.")
	release(ctx, t, gate)
	receive(ctx, t, e.f.dispatched) // the report starts after the assignment ends

	_, err = mac.AssistantProjectTurns(ctx, bob.ID, work.RunID)
	wantCode(t, "another assistant's work", err, hostwire.CodeUnknownRun)
	_, err = mac.AssistantProjectTurns(ctx, ada.ID, source.RunID)
	wantCode(t, "a run that is no project work", err, hostwire.CodeUnknownRun)
	_, err = mac.AssistantProjectTurns(ctx, ada.ID, work.RunID[:8])
	wantCode(t, "a run ID prefix", err, hostwire.CodeUnknownRun)
	_, err = mac.AssistantProjectTurns(ctx, strings.Repeat("0", 32), work.RunID)
	wantCode(t, "unknown assistant", err, hostwire.CodeUnknownAssistant)

	// The host serves another directory after a restart; the work stays readable.
	if err = h.stop(); err != nil {
		t.Fatal(err)
	}
	if e.workspace, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	h = e.servePersonal()
	view, err = remoteClient(t, h.base, device).AssistantProjectTurns(ctx, ada.ID, work.RunID)
	if err != nil || len(view.Turns) != 1 || view.Turns[0].RunID != work.RunID || view.Turns[0].Prompt != "plant roses" ||
		view.Turns[0].Answer != "Planted." || view.Turns[0].Outcome != "completed" {
		t.Fatalf("saved work = %s, %v", dump(view), err)
	}
	e.wantModelRequests(4)
}
