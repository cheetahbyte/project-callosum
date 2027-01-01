package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestParseLaunch(t *testing.T) {
	for _, c := range []struct {
		args []string
		want launch
	}{
		{nil, launch{}},
		{[]string{"--callosum"}, launch{}},
		{[]string{"-c"}, launch{resume: "last"}},
		{[]string{"--callosum", "-c"}, launch{resume: "last"}},
		{[]string{"--resume", "abc"}, launch{resume: "abc"}},
		{[]string{"--model", "demo/org/m"}, launch{model: "demo/org/m"}},
		{[]string{"--effort", "high"}, launch{effort: "high"}},
		{[]string{"--callosum", "-c", "--model", "demo/m", "--effort", "high"}, launch{resume: "last", model: "demo/m", effort: "high"}},
	} {
		got, err := parseLaunch(c.args, io.Discard)
		if err != nil || got != c.want {
			t.Errorf("%q = %+v, %v; want %+v", c.args, got, err, c.want)
		}
	}
}

func TestParseLaunchRejectsConflicts(t *testing.T) {
	for want, args := range map[string][]string{
		`unexpected argument "prompt"`:        {"prompt"},
		`unexpected argument "extra"`:         {"--callosum", "extra"},
		"-c and --resume exclude each other":  {"-c", "--resume", "abc"},
		`unknown thinking level "extreme"`:    {"--effort", "extreme"},
		"flag provided but not defined: -new": {"--new"},
	} {
		var out strings.Builder
		if l, err := parseLaunch(args, &out); err == nil || l != (launch{}) {
			t.Errorf("%q = %+v, %v; want an error", args, l, err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q printed %q, want %q", args, out.String(), want)
		}
	}
}

func TestParseLaunchExplainsEveryLegacyFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--direct"}, {"--separate-host"}, {"--headless"}, {"--stdio"}, {"--ro"}, {"--ro=false"}, {"--grace", "5m"},
		{"--callosum", "--direct"}, {"-c", "--separate-host"}, {"--headless", "--stdio", "--model", "demo/m"},
	} {
		var out strings.Builder
		if l, err := parseLaunch(args, &out); err == nil || l != (launch{}) {
			t.Errorf("%q = %+v, %v; want an error", args, l, err)
		}
		if !strings.Contains(out.String(), "legacy Axon binary") {
			t.Errorf("%q is not explained: %q", args, out.String())
		}
	}
}

func captureOutput(t *testing.T, run func() int) (code int, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	oldOut, oldErr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	files := make([]*os.File, 2)
	for i := range files {
		f, err := os.Create(filepath.Join(dir, []string{"out", "err"}[i]))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		files[i] = f
	}
	os.Stdout, os.Stderr = files[0], files[1]
	code = run()
	var text [2]string
	for i, f := range files {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		text[i] = string(b)
	}
	return code, text[0], text[1]
}

func isolateHomes(t *testing.T) (bin, ran string) {
	t.Helper()
	for _, name := range []string{"AXON_HOME", "HOME", "CALLOSUM_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	bin, ran = t.TempDir(), filepath.Join(t.TempDir(), "ran")
	t.Setenv("PATH", bin)
	script := "#!/bin/sh\necho \"$0 $*\" >> '" + ran + "'\n"
	for _, name := range []string{"callosum", "axon", "glia", "go", "git", "ssh"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o500); err != nil {
			t.Fatal(err)
		}
	}
	return bin, ran
}

func expectNothingRan(t *testing.T, ran string) {
	t.Helper()
	if b, err := os.ReadFile(ran); !os.IsNotExist(err) {
		t.Errorf("ran %q (%v)", b, err)
	}
	for _, name := range []string{"AXON_HOME", "HOME", "CALLOSUM_HOME"} {
		entries, err := os.ReadDir(os.Getenv(name))
		if err != nil || len(entries) != 0 {
			t.Errorf("%s holds %v (%v), want nothing", name, entries, err)
		}
	}
}

func TestLegacyCommandsExplainThemselvesAndRunNothing(t *testing.T) {
	_, ran := isolateHomes(t)
	for name, want := range map[string]string{
		"ask": "`callosum`", "attach": "legacy Axon binary", "guest": "legacy Axon binary", "host": "legacy Axon binary",
		"rpc": "legacy Axon binary", "login": "callosum soma connect", "update": "the way you installed it",
	} {
		for _, args := range [][]string{{name}, {name, "--help"}, {name, "stdio", "--model", "demo/m"}} {
			code, stdout, stderr := captureOutput(t, func() int { return dispatch(args) })
			if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "axon: "+name+" ") || !strings.Contains(stderr, want) {
				t.Errorf("%q = %d, stdout %q, stderr %q; want 2 and %q", args, code, stdout, stderr, want)
			}
		}
	}
	expectNothingRan(t, ran)
}

func TestVersionPrintsTheBuild(t *testing.T) {
	code, stdout, stderr := captureOutput(t, func() int { return dispatch([]string{"version"}) })
	if code != 0 || stdout != "axon "+buildLabel()+"\n" || stderr != "" {
		t.Fatalf("version = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestDispatchExitCodes(t *testing.T) {
	_, ran := isolateHomes(t)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--help"}, 0, "usage: axon [-c | --resume <id>]"},
		{[]string{"nope"}, 2, `unknown command "nope"`},
		{[]string{"--headless"}, 2, "legacy Axon binary"},
		{[]string{"-c", "--resume", "abc"}, 2, "exclude each other"},
	} {
		code, _, stderr := captureOutput(t, func() int { return dispatch(c.args) })
		if code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("%q = %d, stderr %q; want %d and %q", c.args, code, stderr, c.code, c.want)
		}
	}
	expectNothingRan(t, ran)
}

func TestInteractiveStartNeedsATerminal(t *testing.T) {
	_, ran := isolateHomes(t)
	code, stdout, stderr := captureOutput(t, func() int { return dispatch(nil) })
	if code != 1 || stdout != "" || !strings.Contains(stderr, "needs a terminal") {
		t.Fatalf("axon without a terminal = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	expectNothingRan(t, ran)
}

func TestRequestQuitDuringARunQuitsAtOnce(t *testing.T) {
	a := attachUI{screen: tui.NewScreen(nil), width: 80, running: true}
	a.requestQuit()
	if !a.quitting || !a.userQuit {
		t.Fatalf("quitting %v, by the user %v; want an immediate quit", a.quitting, a.userQuit)
	}
}
