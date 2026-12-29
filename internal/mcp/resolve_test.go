//go:build unix

package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func executable(t *testing.T, path, script string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // G306: the fake has to run
		t.Fatal(err)
	}
	return path
}

func fakeShell(t *testing.T, script string) {
	t.Helper()
	path := executable(t, filepath.Join(t.TempDir(), "shell"), script)
	before := userShell
	userShell = func(context.Context) string { return path }
	t.Cleanup(func() { userShell = before })
}

func fakeHome(t *testing.T) string {
	t.Helper()
	home, before := t.TempDir(), userHome
	userHome = func() string { return home }
	t.Cleanup(func() { userHome = before })
	return home
}

func resolving(t *testing.T, content string) (string, []string, error) {
	t.Helper()
	def, err := check([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return def.resolve(t.Context())
}

func TestProgramNamesAreFoundThroughTheLoginShell(t *testing.T) {
	fakeHome(t)
	first, second := t.TempDir(), t.TempDir()
	uvx := executable(t, filepath.Join(second, "uvx"), "")
	own := executable(t, filepath.Join(first, "my own tool"), "")
	executable(t, filepath.Join(second, "my own tool"), "")
	if err := os.WriteFile(filepath.Join(first, "uvx"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CALLOSUM_TEST_SECRET", "process-private")
	fakeShell(t, `[ "$1 $2 $3" = "-l -i -c" ] || exit 9
[ -z "$CALLOSUM_TEST_SECRET" ] || exit 8
echo welcome; printf 'no newline'
export SHELL_ONLY=shell-private
export PATH="relative:`+first+`::`+second+`:/usr/bin:/bin"
eval "$4"
sleep 30 &`)
	start := time.Now()
	for program, want := range map[string]string{"uvx": uvx, "my own tool": own} {
		got, env, err := resolving(t, `{"name":"n","command":["`+program+`"],"env":{"A":"b"}}`)
		path := "PATH=" + strings.Join([]string{first, second, "/usr/bin", "/bin"}, ":")
		if err != nil || got != want || !slices.Equal(env, []string{"A=b", path}) {
			t.Errorf("%s: %q %q %v", program, got, env, err)
		}
	}
	if time.Since(start) > 4*time.Second {
		t.Error("waited for what the shell left running")
	}
	if _, _, err := resolving(t, `{"name":"n","command":["absent"]}`); err == nil || err.Error() != "its program was not found" {
		t.Errorf("absent: %v", err)
	}
}

func TestInstalledShellsReportThePATHTheirStartupFilesSet(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"bash": {".bash_profile": `echo welcome; export PATH="$HOME/tools:$PATH"`},
		"zsh":  {".zprofile": `echo welcome`, ".zshrc": `export PATH="$HOME/tools:$PATH"`},
		"fish": {".config/fish/config.fish": "echo welcome\nif status is-interactive\n  set -gx PATH $HOME/tools $PATH\nend"},
	} {
		t.Run(name, func(t *testing.T) {
			shell, err := exec.LookPath(name)
			if err != nil {
				t.Skip("not installed")
			}
			home := fakeHome(t)
			t.Setenv("ZDOTDIR", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".data"))
			for file, content := range files {
				path := filepath.Join(home, file)
				if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := userShell
			userShell = func(context.Context) string { return shell }
			t.Cleanup(func() { userShell = before })
			want := executable(t, filepath.Join(home, "tools", "startup-tool"), "")
			got, _, err := resolving(t, `{"name":"n","command":["startup-tool"]}`)
			if err != nil || got != want {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
}

func TestDefinitionPATHWinsOverTheLoginShell(t *testing.T) {
	dir := t.TempDir()
	want := executable(t, filepath.Join(dir, "tool"), "")
	fakeShell(t, `exit 7`)
	got, env, err := resolving(t, `{"name":"n","command":["tool"],"env":{"PATH":"rel:`+dir+`"}}`)
	if err != nil || got != want || !slices.Equal(env, []string{"PATH=rel:" + dir}) {
		t.Fatalf("%q %q %v", got, env, err)
	}
}

func TestHomeCommandsAndAbsoluteCommands(t *testing.T) {
	home := fakeHome(t)
	script := executable(t, filepath.Join(home, "bin", "my script"), "")
	dir := t.TempDir()
	fakeShell(t, `export PATH="`+dir+`"; eval "$4"`)
	got, env, err := resolving(t, `{"name":"n","command":["~/bin/my script","~/kept"],"env":{"V":"~/kept"}}`)
	if err != nil || got != script || !slices.Equal(env, []string{"PATH=" + dir, "V=~/kept"}) {
		t.Fatalf("%q %q %v", got, env, err)
	}
	if _, _, err = resolving(t, `{"name":"n","command":["~/bin/absent"]}`); !errors.Is(err, errProgramNotFound) {
		t.Fatal(err)
	}
	fakeShell(t, `: > "`+filepath.Join(home, "ran")+`"`)
	got, env, err = resolving(t, `{"name":"n","command":["/usr/bin/true"]}`)
	if err != nil || got != "/usr/bin/true" || !slices.Equal(env, []string{"PATH=" + serverPATH}) {
		t.Fatalf("%q %q %v", got, env, err)
	}
	if _, err = os.Stat(filepath.Join(home, "ran")); err == nil {
		t.Fatal("an absolute command asked the shell")
	}
}

func TestFailingAndHangingShellsFallBackToTheFixedPATH(t *testing.T) {
	fakeHome(t)
	before := shellTimeout
	shellTimeout = 500 * time.Millisecond
	t.Cleanup(func() { shellTimeout = before })
	children := filepath.Join(t.TempDir(), "child")
	for name, script := range map[string]string{
		"fails":  `exit 1`,
		"noisy":  `yes noise`,
		"silent": `export PATH=/nowhere`,
		"hangs":  `sleep 60 & echo $! > "` + children + `"; wait`,
	} {
		fakeShell(t, script)
		got, env, err := resolving(t, `{"name":"n","command":["true"]}`)
		if err != nil || got != "/usr/bin/true" && got != "/bin/true" || !slices.Equal(env, []string{"PATH=" + serverPATH}) {
			t.Errorf("%s: %q %q %v", name, got, env, err)
		}
	}
	raw, err := os.ReadFile(children) //nolint:gosec // G304: a file under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell's child survived")
		}
	}
}

func TestCancellingEndsTheShellLookup(t *testing.T) {
	fakeHome(t)
	fakeShell(t, `sleep 60`)
	def, err := check([]byte(`{"name":"n","command":["true"]}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, _, err = def.resolve(ctx); err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

func TestANamedProgramRunsAsAServer(t *testing.T) {
	fakeHome(t)
	dir := t.TempDir()
	executable(t, filepath.Join(dir, "notes-server"), `exec "`+os.Args[0]+`"`)
	fakeShell(t, `export PATH="`+dir+`:/usr/bin:/bin"; eval "$4"`)
	def, _ := fake(t, "default")
	def.Command = []string{"notes-server"}
	r := handle(t, open(t, def), ToolCall, `{"tool":"environment"}`)
	if r.Status != StatusOK || !strings.Contains(r.Content, "PATH="+dir+":/usr/bin:/bin") || strings.Contains(r.Content, "HOME=") {
		t.Fatalf("%+v", r)
	}
}
