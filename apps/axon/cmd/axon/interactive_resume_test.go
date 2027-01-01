package main

import (
	"encoding/base64"
	"os"
	"slices"
	"testing"
)

func TestTakeResumeToken(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv(resumeTokenEnv, "dummy-token-replace-me")
	if got := takeResumeToken(); got != "dummy-token-replace-me" {
		t.Fatalf("got %q", got)
	}
	if _, ok := os.LookupEnv(resumeTokenEnv); ok {
		t.Fatal("token left in the environment")
	}
	t.Setenv(resumeTokenEnv, "short")
	if got := takeResumeToken(); got != "" {
		t.Fatalf("invalid token kept: %q", got)
	}
	if _, ok := os.LookupEnv(resumeTokenEnv); ok {
		t.Fatal("invalid token left in the environment")
	}
}

func TestWithResumeToken(t *testing.T) {
	env := []string{"A=1"}
	if got := withResumeToken(env, ""); !slices.Equal(got, env) {
		t.Fatalf("got %q", got)
	}
	if got := withResumeToken(env, "tok"); !slices.Equal(got, []string{"A=1", "OSC7577_TOKEN=tok"}) {
		t.Fatalf("got %q", got)
	}
}

func TestResumeArgv(t *testing.T) {
	if got := resumeArgv("/bin/axon", "/h/.axon", "", ""); !slices.Equal(got, []string{"env", "AXON_HOME=/h/.axon", "/bin/axon"}) {
		t.Fatalf("new session: %q", got)
	}
	if got := resumeArgv("/bin/axon", "/h/.axon", "", "abc"); !slices.Equal(got, []string{"env", "AXON_HOME=/h/.axon", "/bin/axon", "--resume", "abc"}) {
		t.Fatalf("saved session: %q", got)
	}
	if got := resumeArgv("/bin/axon", "/h/.axon", "/h/data", "abc"); !slices.Equal(got, []string{"env", "AXON_HOME=/h/.axon", "CALLOSUM_HOME=/h/data", "/bin/axon", "--resume", "abc"}) {
		t.Fatalf("with a data directory: %q", got)
	}
	for _, exe := range []string{"", "/a=b/axon"} {
		if got := resumeArgv(exe, "/h", "", ""); got != nil {
			t.Errorf("exe %q: %q", exe, got)
		}
	}
}

func TestQuitClearsResume(t *testing.T) {
	cases := []struct {
		name string
		u    *attachUI
		want bool
	}{
		{"user quit", &attachUI{userQuit: true}, true},
		{"signal quit", &attachUI{userQuit: true, signalQuit: true}, false},
		{"other", &attachUI{}, false},
		{"restart", &attachUI{userQuit: true, restartHosted: &hostedRestartPlan{}}, false},
	}
	for _, c := range cases {
		if got := c.u.quitClearsResume(); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestResumeReportNamesTheCallosumHome(t *testing.T) {
	const token = "dummy-token-replace-me"
	old := resumeToken
	resumeToken = token
	t.Cleanup(func() { resumeToken = old })
	isolateHomes(t)
	out, term := openTestTerminal(t)
	term.SetResumeToken(token)
	a := hostedShortcutUI()
	a.term, a.state.SessionID, a.state.Cwd = term, "conv", t.TempDir()
	a.reportResume(true)
	for _, arg := range []string{"CALLOSUM_HOME=" + os.Getenv("CALLOSUM_HOME"), "--resume", "conv"} {
		out.expect(t, base64.StdEncoding.EncodeToString([]byte(arg)))
	}
}
