//go:build darwin || linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestHostAssistantSkillRunsTheHostsCopy(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("Reviewed.") })
	home := t.TempDir()
	putDesktopSkill(t, home, "review", "---\nname: review\ndescription: Host review\n---\nHOST_SKILL_BODY\n")
	dir, env := t.TempDir(), append(hostEnv(p, shortHome(t)), "HOME="+home)
	created, diag, code := runChild(t, dir, env, "assistant", "create", "ada")
	if code != 0 {
		t.Fatalf("create: %s", diag)
	}
	ada := field(t, created, "assistant=")
	host := spawn(t, dir, env, "host", "serve", "--listen", "127.0.0.1:0")
	mac := pairMac(t, dir, env, host.await(t, "host remote serving https://"))
	defer stopHost(t, host)
	putDesktopSkill(t, mac.dir, "review", "---\nname: review\ndescription: Mac review\n---\nMAC_SKILL_BODY\n")
	putDesktopSkill(t, mac.dir, "maconly", "---\nname: maconly\ndescription: Mac only\n---\nMAC_SKILL_BODY\n")

	got, diag, code := mac.run(t, "skills")
	want, _, _ := runChild(t, dir, env, "read", "skills", "--user-only")
	if code != 0 || got != want || !strings.Contains(got, "Host review") {
		t.Fatalf("skills = %d %q %s; want %q", code, got, diag, want)
	}
	if out, chatDiag, chatCode := mac.run(t, "chat", "--skill", "review", ada, "Look"); chatCode != 0 || out != "Reviewed." {
		t.Fatalf("chat = %d %q %s", chatCode, out, chatDiag)
	}
	p.mu.Lock()
	sent, err := json.Marshal(p.reqs)
	p.mu.Unlock()
	if err != nil || !strings.Contains(string(sent), "HOST_SKILL_BODY") || strings.Contains(string(sent), "MAC_SKILL_BODY") {
		t.Fatalf("model requests = %s, %v; want the host's skill", sent, err)
	}
	if out, refused, status := mac.run(t, "chat", "--skill", "maconly", ada, "Look"); status != 1 || out != "" || !strings.Contains(refused, "maconly") || strings.Contains(refused, "run=") {
		t.Fatalf("skill only this Mac has = %d %q %s", status, out, refused)
	}
	if n := p.count(); n != 1 {
		t.Fatalf("model requests = %d, want 1", n)
	}
	for _, args := range [][]string{{"chat", "--skill", " ", ada, "m"}, {"chat", "--skill", "a", "--skill", "b", ada, "m"}, {"stop", "--skill", "review", ada}, {"skills", "x"}, {"project-turns", ada}} {
		if _, _, status := mac.run(t, args...); status != 2 {
			t.Errorf("%v exited %d, want 2", args, status)
		}
	}
}

func TestHostAssistantProjectTurnsReadTheHostsWork(t *testing.T) {
	reporting := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"start_work","args":{"project":"garden","instructions":"plant roses"}}],"stopReason":"tool_calls"}}`)
		case 2:
			s.answer("Planted.")
		case 3:
			close(reporting)
			s.answer("Reported.")
		default:
			s.answer("Noted.")
		}
	})
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	for _, args := range [][]string{{"project", "create", "garden"}, {"project", "agent", "add", "ada"}} {
		if _, diag, code := runChild(t, dir, env, args...); code != 0 {
			t.Fatalf("%v = %d %s", args, code, diag)
		}
	}
	mac := pairMac(t, dir, env, serving)
	if _, diag, code := mac.run(t, "chat", ada, "Plant the garden"); code != 0 {
		t.Fatalf("chat = %d %s", code, diag)
	}
	select {
	case <-reporting: // a report starts after the assignment ends
	case <-time.After(sessionWait):
		t.Fatal("assignment did not finish and report back")
	}
	shown, _, _ := mac.run(t, "chat-show", ada)
	var chat runtime.ConversationView
	if err := json.Unmarshal([]byte(shown), &chat); err != nil || len(chat.Turns) == 0 || len(chat.Turns[0].ProjectWork) != 1 {
		t.Fatalf("chat-show = %s, %v", shown, err)
	}
	work := chat.Turns[0].ProjectWork[0]
	got, diag, code := mac.run(t, "project-turns", ada, work.RunID)
	want, _, _ := runChild(t, dir, env, "read", "conversation", work.ConversationID)
	if code != 0 || got != want || !strings.Contains(got, `"answer":"Planted."`) {
		t.Fatalf("project-turns = %d %q %s; want %q", code, got, diag, want)
	}
	if out, _, status := mac.run(t, "project-turns", ada, chat.Turns[0].RunID); status != 1 || out != "" {
		t.Fatalf("a chat turn as project work = %d %q", status, out)
	}
}

// A host from before skills answers as the released one did.
func TestHostAssistantSkillFailsVisiblyOnAnOldHost(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the host was sent %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Path == "/v1/host" {
			_, _ = w.Write([]byte(`{"instance_id":"old","durable":true,"attachments":true}`)) // a failed write fails the command
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_request","message":"no such endpoint"}}`)) // a failed write fails the command
	}))
	defer srv.Close()
	pin, err := remote.Fingerprint(srv.TLS.Certificates[0])
	if err != nil {
		t.Fatal(err)
	}
	e := remote.Enrollment{Name: "mac", Token: "cal1.id.secret", Fingerprint: pin, Address: srv.Listener.Addr().String()}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mac := hostedMac{dir: dir, env: []string{"HOME=" + dir, "CALLOSUM_HOME=" + filepath.Join(dir, "data")}, credential: string(data)}
	for _, args := range [][]string{{"chat", "--skill", "review", "ada", "Look"}, {"skills"}, {"project-turns", "ada", "run"}} {
		out, diag, code := mac.run(t, args...)
		if code != 1 || out != "" || !strings.Contains(diag, "too old") {
			t.Errorf("%v = %d %q %q; want the old host reported", args, code, out, diag)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !os.IsNotExist(err) {
		t.Errorf("the command fell back to local data: %v", err)
	}
}
