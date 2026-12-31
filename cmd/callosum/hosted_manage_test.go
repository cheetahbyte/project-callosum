//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// manage pipes the credential and one request to `manage`, as the Mac does.
func (m hostedMac) manage(t *testing.T, request string) (stdout, stderr string, code int) {
	t.Helper()
	stdout, stderr, code = runPiped(t, m.dir, m.env, `{"credential":`+m.credential+`,"request":`+request+`}`, m.args("manage")...)
	if strings.Contains(stdout+stderr, "cal1.") {
		t.Error("the credential was printed")
	}
	return stdout, stderr, code
}

func TestHostAssistantManageMatchesTheLocalCommands(t *testing.T) {
	p := newProvider(t, func(n int, _ *liveStream) { t.Errorf("management made model request %d", n) })
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	mac := pairMac(t, dir, env, serving)
	done := func(request string) string {
		t.Helper()
		out, diag, code := mac.manage(t, request)
		if code != 0 || diag != "" {
			t.Fatalf("%s = %d %q %s", request, code, out, diag)
		}
		return out
	}
	same := func(request string, local ...string) string {
		t.Helper()
		got := done(request)
		want, diag, code := runChild(t, dir, env, local...)
		if code != 0 || got != want {
			t.Fatalf("%s = %s\nlocal = %d %s %s", request, got, code, want, diag)
		}
		return got
	}
	if _, diag, code := runChild(t, dir, env, "project", "create", "garden"); code != 0 {
		t.Fatal(diag)
	}
	var projects struct{ Projects []struct{ ID string } }
	if err := json.Unmarshal([]byte(same(`{"action":"projects"}`, "read", "projects")), &projects); err != nil || len(projects.Projects) != 1 {
		t.Fatalf("projects = %+v, %v", projects, err)
	}
	id := `"id":"` + ada + `"`
	done(`{"action":"remember",` + id + `,"text":"Prefers <tea> & milk"}`)
	done(`{"action":"avatar",` + id + `,"avatar":{"shape":"mug","material":"soft","color":"#3b82f6"}}`)
	done(`{"action":"add-project",` + id + `,"project_id":"` + projects.Projects[0].ID + `"}`)
	done(`{"action":"assign",` + id + `,"objective":"Water the plants"}`)
	detail := same(`{"action":"detail",`+id+`}`, "read", "assistant", "ada")
	for _, want := range []string{"Water the plants", "garden", "milk", `"shape":"mug"`} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail lacks %q: %s", want, detail)
		}
	}

	var profile struct{ Revision string }
	if err := json.Unmarshal([]byte(same(`{"action":"profile",`+id+`}`, "assistant", "profile", ada)), &profile); err != nil {
		t.Fatal(err)
	}
	set := `{"action":"set-profile",` + id + `,"instructions":"Be <brief>.","skills":[],"revision":"` + profile.Revision + `"}`
	same(set, "assistant", "profile", ada)
	if out, diag, code := mac.manage(t, set); code != 1 || out != "" || !strings.Contains(diag, "changed since it was loaded") {
		t.Fatalf("stale save = %d %q %s", code, out, diag)
	}

	path, log := fakeDefinition(t)
	definition, err := os.ReadFile(path) //nolint:gosec // G304: the fixture fakeDefinition wrote.
	if err != nil {
		t.Fatal(err)
	}
	same(`{"action":"add-integration","definition":`+string(definition)+`}`, "integration", "list")
	same(`{"action":"assign-integration",`+id+`,"server":"fake"}`, "integration", "list")
	if _, err = os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("an action other than a test started the server")
	}
	same(`{"action":"test-integration","server":"fake"}`, "integration", "test", "fake")

	var bob struct{ Assistant struct{ ID string } }
	if err = json.Unmarshal([]byte(done(`{"action":"create","name":"bob"}`)), &bob); err != nil {
		t.Fatal(err)
	}
	done(`{"action":"remove","id":"` + bob.Assistant.ID + `"}`)
	if out, diag, code := mac.manage(t, `{"action":"detail","id":"`+bob.Assistant.ID+`"}`); code != 1 || out != "" || !strings.Contains(diag, "no active assistant") {
		t.Fatalf("removed assistant = %d %q %s", code, out, diag)
	}
	if files, _ := filepath.Glob(filepath.Join(mac.dir, "data", "*")); len(files) != 0 {
		t.Errorf("managing the host wrote local state: %v", files)
	}
	if _, diag, code := runChild(t, dir, env, "host", "revoke", "mac"); code != 0 {
		t.Fatal(diag)
	}
	if out, diag, code := mac.manage(t, `{"action":"detail",`+id+`}`); code != 1 || out != "" || !strings.Contains(diag, "pair it again") {
		t.Fatalf("revoked = %d %q %s", code, out, diag)
	}
}

func TestHostAssistantManageRefusesBadInputWithoutEchoingIt(t *testing.T) {
	dir := t.TempDir()
	env := []string{"HOME=" + dir}
	const credential = `{"name":"mac","token":"sentinel","fingerprint":"sha256:00","address":"127.0.0.1:1"}` //nolint:gosec // G101: a made-up token to search the output for.
	for name, tc := range map[string]struct {
		stdin string
		code  int
	}{
		"empty":          {"", 2},
		"not JSON":       {"sentinel", 2},
		"no request":     {`{"credential":` + credential + `}`, 2},
		"unknown field":  {`{"credential":` + credential + `,"request":{"action":"assign","workspace":"/sentinel"}}`, 2},
		"trailing data":  {`{"credential":` + credential + `,"request":{"action":"projects"}} {"sentinel":1}`, 2},
		"no credential":  {`{"request":{"action":"projects"}}`, 1},
		"oversized":      {`{"credential":` + credential + `,"request":{"action":"remember","text":"` + strings.Repeat("sentinel", 1<<18) + `"}}`, 2},
		"bad credential": {`{"credential":{"token":"sentinel"},"request":{"action":"projects"}}`, 1},
	} {
		out, diag, code := runPiped(t, dir, env, tc.stdin, "host", "assistant", "--credential-file", "-", "manage")
		if code != tc.code || out != "" || diag == "" || strings.Contains(diag, "sentinel") {
			t.Errorf("%s = %d %q %q, want %d", name, code, out, diag, tc.code)
		}
	}
	for _, args := range [][]string{{"--credential-file", filepath.Join(dir, "file"), "manage"}, {"--credential-file", "-", "manage", "detail"}} {
		if _, _, code := runPiped(t, dir, env, "", append([]string{"host", "assistant"}, args...)...); code != 2 {
			t.Errorf("%v exited %d, want 2", args, code)
		}
	}
	if out, _, code := runPiped(t, dir, env, "", "host", "assistant", "--credential-file", "-", "manage", "--help"); code != 0 || !strings.Contains(out, "add-integration") {
		t.Errorf("help = %d %q", code, out)
	}
}

func TestHostAssistantManageReportsHostsThatDoNotAnswer(t *testing.T) {
	var answer http.HandlerFunc
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(w, r) }))
	defer srv.Close()
	fingerprint, err := remote.Fingerprint(srv.TLS.Certificates[0])
	if err != nil {
		t.Fatal(err)
	}
	try := func(request string) string {
		t.Helper()
		credential, err := json.Marshal(remote.Enrollment{Name: "mac", Token: "cal1.id.secret", Fingerprint: fingerprint, Address: srv.Listener.Addr().String()})
		if err != nil {
			t.Fatal(err)
		}
		var out, diag bytes.Buffer
		in := strings.NewReader(`{"credential":` + string(credential) + `,"request":` + request + `}`)
		if code := hostCommandInput([]string{"assistant", "--credential-file", "-", "manage"}, in, &out, &diag); code != 1 || out.Len() != 0 {
			t.Fatalf("%s = %d %q", request, code, out.String())
		}
		return diag.String()
	}
	const change, read = `{"action":"create","name":"ada"}`, `{"action":"projects"}`
	answer = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":"no such endpoint"}}`)
	}
	if diag := try(change); !strings.Contains(diag, "too old") {
		t.Errorf("old host: %s", diag)
	}
	answer = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	if diag := try(change); !strings.Contains(diag, "may have been made") {
		t.Errorf("lost answer to a change: %s", diag)
	}
	if diag := try(read); !strings.Contains(diag, "cannot reach the host") {
		t.Errorf("lost answer to a read: %s", diag)
	}
	srv.Close()
	if diag := try(change); !strings.Contains(diag, "cannot reach the host") {
		t.Errorf("host not running: %s", diag)
	}
}
