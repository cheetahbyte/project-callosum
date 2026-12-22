//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// hostedMac is a paired client of a personal host, with a data directory
// and working directory of its own. Its credential travels on stdin only.
type hostedMac struct {
	dir        string
	env        []string
	credential string
}

func pairMac(t *testing.T, hostDir string, hostEnv []string, serving string) hostedMac {
	t.Helper()
	out, diag, code := runChild(t, hostDir, hostEnv, "host", "pair", "mac")
	if code != 0 {
		t.Fatalf("pair: %d %s", code, diag)
	}
	var e remote.Enrollment
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatal("pair did not print an enrollment")
	}
	_, rest, _ := strings.Cut(serving, "https://")
	e.Address, _, _ = strings.Cut(rest, " ")
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	return hostedMac{dir: home, env: []string{"HOME=" + home, "CALLOSUM_HOME=" + filepath.Join(home, "data")}, credential: string(data)}
}

func (m hostedMac) args(args ...string) []string {
	return append([]string{"host", "assistant", "--credential-file", "-"}, args...)
}

func (m hostedMac) run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stdout, stderr, code = runPiped(t, m.dir, m.env, m.credential, m.args(args...)...)
	if strings.Contains(stdout+stderr, "cal1.") {
		t.Error("the credential was printed")
	}
	return stdout, stderr, code
}

func (m hostedMac) spawn(t *testing.T, args ...string) *child {
	t.Helper()
	file := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(file, []byte(m.credential), 0o600); err != nil {
		t.Fatal(err)
	}
	full := m.args(args...)
	full[3] = file
	return spawn(t, m.dir, m.env, full...)
}

func servePersonalHost(t *testing.T, p *provider) (dir string, env []string, host *child, serving, assistant string) {
	t.Helper()
	dir, env = t.TempDir(), hostEnv(p, shortHome(t))
	created, diag, code := runChild(t, dir, env, "assistant", "create", "ada")
	if code != 0 {
		t.Fatalf("create: %s", diag)
	}
	host = spawn(t, dir, env, "host", "serve", "--listen", "127.0.0.1:0")
	serving = host.await(t, "host remote serving https://")
	return dir, env, host, serving, field(t, created, "assistant=")
}

func TestHostAssistantMatchesTheLocalCommands(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("Hello.") })
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	mac := pairMac(t, dir, env, serving)

	same := func(remoteArgs, localArgs []string) string {
		t.Helper()
		got, diag, code := mac.run(t, remoteArgs...)
		want, localDiag, localCode := runChild(t, dir, env, localArgs...)
		if code != 0 || localCode != 0 || got != want {
			t.Fatalf("%v = %d %q %s\nlocal = %d %q %s", remoteArgs, code, got, diag, localCode, want, localDiag)
		}
		return got
	}
	same([]string{"list"}, []string{"read", "assistants"})
	same([]string{"chat-show", ada}, []string{"assistant", "chat-show", ada})

	out, diag, code := mac.run(t, "chat", "--upstream", "alternate", "--model", "other-model", "--effort", "high", ada, "Hi")
	if code != 0 || out != "Hello." {
		t.Fatalf("chat = %d %q %s", code, out, diag)
	}
	run := field(t, diag, "run=")
	lines := strings.Split(strings.TrimSpace(diag), "\n")
	if !strings.HasPrefix(lines[0], "conversation=") || !strings.HasPrefix(lines[len(lines)-1], "run="+run+" outcome=completed ") {
		t.Fatalf("progress = %s, want the accepted turn first and its outcome last", diag)
	}
	p.next(0)
	p.mu.Lock()
	sent := p.reqs[0]
	p.mu.Unlock()
	if sent.Model != "other-model" || sent.Thinking != "high" {
		t.Fatalf("turn used model %q, effort %q", sent.Model, sent.Thinking)
	}
	if saved := same([]string{"chat-show", ada}, []string{"assistant", "chat-show", ada}); !strings.Contains(saved, `"answer":"Hello."`) {
		t.Fatalf("saved chat = %s", saved)
	}
	wantNoSecrets(t, p, out, diag)
}

func TestKilledHostAssistantClientLeavesTheReplyToTheHost(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{"killed": syscall.SIGKILL, "interrupted": syscall.SIGINT} {
		t.Run(name, func(t *testing.T) {
			gate := make(chan struct{})
			p := newProvider(t, func(n int, s *liveStream) {
				if n > 0 {
					t.Errorf("unexpected model request %d", n)
				}
				select {
				case <-gate:
					s.answer("Still here.")
				case <-s.r.Context().Done():
				}
			})
			dir, env, host, serving, ada := servePersonalHost(t, p)
			defer stopHost(t, host)
			mac := pairMac(t, dir, env, serving)

			chat := mac.spawn(t, "chat", "--request-id", "one", ada, "Are you there?")
			run := field(t, chat.await(t, "conversation="), "run=")
			p.next(0)
			if err := chat.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_, diag, code := chat.wait(t)
			// 130 and an outcome line would both claim the turn was cancelled.
			if code == 0 || code == 130 || strings.Contains(diag, "outcome=") {
				t.Fatalf("detached client = %d %s", code, diag)
			}

			again := mac.spawn(t, "chat", "--request-id", "one", ada, "Are you there?")
			if got := field(t, again.await(t, "conversation="), "run="); got != run {
				t.Fatalf("resend followed run %s, want %s", got, run)
			}
			close(gate)
			if out, diag, code := again.wait(t); code != 0 || out != "Still here." {
				t.Fatalf("resend = %d %q %s", code, out, diag)
			}
			if out, _, code := mac.run(t, "chat", "--request-id", "one", ada, "Are you there?"); code != 0 || out != "Still here." {
				t.Fatalf("resend after the end = %d %q", code, out)
			}
		})
	}
}

func TestHostAssistantStopCancelsTheTurn(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.block() })
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	mac := pairMac(t, dir, env, serving)
	chat := mac.spawn(t, "chat", ada, "Work")
	run := field(t, chat.await(t, "conversation="), "run=")
	p.next(0)
	if out, diag, code := mac.run(t, "stop", ada); code != 0 || out != "" || !strings.Contains(diag, "run="+run+" status=") {
		t.Fatalf("stop = %d %q %s", code, out, diag)
	}
	if _, diag, code := chat.wait(t); code != 130 || !strings.Contains(diag, "run="+run+" outcome=cancelled") {
		t.Fatalf("stopped chat = %d %s", code, diag)
	}
	if _, diag, code := mac.run(t, "stop", ada); code != 0 || !strings.Contains(diag, "no turn") {
		t.Fatalf("second stop = %d %s", code, diag)
	}
}

func TestHostAssistantRefusesBadCredentialsWithoutEchoingThem(t *testing.T) {
	const secret = "cal1.id.credential-sentinel" //nolint:gosec // G101: a made-up token to search the output for.
	dir := t.TempDir()
	open := filepath.Join(dir, "open")
	writeFile(t, open, `{"name":"mac","token":"`+secret+`"}`)
	if err := os.Chmod(open, 0o644); err != nil { //nolint:gosec // The test needs a file others can read.
		t.Fatal(err)
	}
	env := []string{"HOME=" + dir}
	for name, tc := range map[string]struct {
		file, stdin, want string
	}{
		"not JSON":        {"-", secret, "credential"},
		"no address":      {"-", `{"name":"mac","token":"` + secret + `","fingerprint":"sha256:00"}`, "address"},
		"empty":           {"-", "", "credential"},
		"readable by all": {open, "", "chmod 600"},
	} {
		out, diag, code := runPiped(t, dir, env, tc.stdin, "host", "assistant", "--credential-file", tc.file, "list")
		if code != 1 || !strings.Contains(diag, tc.want) || strings.Contains(out+diag, "sentinel") {
			t.Errorf("%s = %d %q %q", name, code, out, diag)
		}
	}
	for _, args := range [][]string{{"list"}, {"--credential-file", "-"}, {"--credential-file", "-", "list", "x"}, {"--credential-file", "-", "chat", "id"}, {"--credential-file", "-", "stop"}, {"--credential-file", "-", "attachment", "id", "run"}, {"--credential-file", "-", "attachment", "id", "run", "-1"}, {"--credential-file", "-", "attachment", "id", "run", "x"}, {"--credential-file", "-", "chat", "--attach", " ", "id", "m"}, {"--credential-file", "-", "stop", "--attach", "/a", "id"}} {
		if _, _, code := runPiped(t, dir, env, "", append([]string{"host", "assistant"}, args...)...); code != 2 {
			t.Errorf("%v exited %d, want 2", args, code)
		}
	}
}

func TestHostAssistantSendsAndReturnsAttachments(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("Seen.") })
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	mac := pairMac(t, dir, env, serving)
	binary := "\x89PNG\r\n\x1a\n\x00\xff\r\n--raw"
	shot, notes := filepath.Join(mac.dir, "my shot.png"), filepath.Join(mac.dir, "notes.txt")
	writeFile(t, shot, binary)
	writeFile(t, notes, "milk")

	// As the Mac app invokes it, with the credential on stdin.
	const requestID = "6F9619FF-8B86-D011-B42D-00C04FC964FF"
	send := []string{"chat", "--request-id", requestID, "--attach", shot, "--attach", notes, ada, "Look"}
	out, diag, code := mac.run(t, send...)
	if code != 0 || out != "Seen." {
		t.Fatalf("chat = %d %q %s", code, out, diag)
	}
	run := field(t, diag, "run=")
	if out, diag, code = mac.run(t, send...); code != 0 || out != "Seen." || field(t, diag, "run=") != run {
		t.Fatalf("resend = %d %q %s; want run %s again", code, out, diag, run)
	}
	writeFile(t, notes, "tea")
	if _, diag, code = mac.run(t, send...); code != 1 || strings.Contains(diag, "run=") {
		t.Fatalf("resend with a changed file = %d %s", code, diag)
	}
	for _, path := range []string{shot, notes} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, diag, code = mac.run(t, send...); code != 1 || !strings.Contains(diag, `cannot attach "my shot.png"`) || strings.Contains(diag, mac.dir) {
		t.Fatalf("missing file = %d %s", code, diag)
	}

	shown, _, code := mac.run(t, "chat-show", ada)
	if code != 0 || strings.Count(shown, `"run_id":"`+run) != 1 || !strings.Contains(shown, `{"name":"my shot.png","mime":"image/png","size":17,"path":"","image":true}`) {
		t.Fatalf("chat-show = %d %s", code, shown)
	}
	for index, want := range map[string]string{"0": binary, "1": "milk"} {
		if out, diag, code = mac.run(t, "attachment", ada, run, index); code != 0 || out != want || diag != "" {
			t.Errorf("attachment %s = %d %q %q", index, code, out, diag)
		}
	}
	empty, big := filepath.Join(mac.dir, "empty.txt"), filepath.Join(mac.dir, "big.bin")
	writeFile(t, empty, "")
	writeFile(t, big, strings.Repeat("x", 20<<20+1))
	writeFile(t, notes, "milk")
	for name, tc := range map[string]struct{ assistant, file, want string }{
		"empty file":                  {ada, empty, "the file is empty"},
		"oversized file":              {ada, big, "larger than 20 MB"},
		"directory":                   {ada, mac.dir, "not a regular file"},
		"upload the host turned down": {strings.Repeat("0", 32), notes, "no active assistant"},
	} {
		out, diag, code = mac.run(t, "chat", "--request-id", "refused", "--attach", tc.file, tc.assistant, "Look")
		if code != 1 || out != "" || !strings.Contains(diag, tc.want) || strings.Contains(diag, "run=") {
			t.Errorf("%s = %d %q %s; want a refusal with %q", name, code, out, diag, tc.want)
		}
	}
	if after, _, showCode := mac.run(t, "chat-show", ada); showCode != 0 || after != shown {
		t.Errorf("refused messages changed the chat: %s", after)
	}
	if out, diag, code = mac.run(t, "attachment", ada, run, "2"); code != 1 || out != "" || diag == "" {
		t.Errorf("no such attachment = %d %q %q", code, out, diag)
	}
}
