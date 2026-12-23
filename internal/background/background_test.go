//go:build darwin || linux

package background

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The stand-ins keep a job as files in $dir: "path" is the definition it was
// loaded from, "pid" its process. "fail" names a subcommand that fails.
const prologue = `#!/bin/sh
dir='{dir}'
echo "$*" >> "$dir/calls"
env > "$dir/env"
fails() {
  if [ -f "$dir/fail" ] && [ "$(cat "$dir/fail")" = "$1" ]; then echo "stand-in refuses $1" >&2; exit 5; fi
}
run() { if [ -f "$dir/crash" ]; then rm -f "$dir/pid"; else echo 4242 > "$dir/pid"; fi; }
`

const fakeLaunchctl = prologue + `fails "$1"
case $1 in
print)
  if [ -f "$dir/leaving" ]; then
    echo "	pid = 4242"; echo "	path = $(cat "$dir/path")"
    rm "$dir/leaving" "$dir/path" "$dir/pid"; exit 0
  fi
  [ -f "$dir/path" ] || { echo "Could not find service" >&2; exit 113; }
  echo "$2 = {"
  echo "	path = $(cat "$dir/path")"
  echo "	arguments = {"
  echo "		pid = 1"
  echo "	}"
  [ ! -f "$dir/pid" ] || echo "	pid = $(cat "$dir/pid")"
  echo "}" ;;
enable) ;;
bootstrap)
  [ ! -f "$dir/path" ] || { echo "Bootstrap failed: 5: Input/output error" >&2; exit 5; }
  echo "$3" > "$dir/path"; cp "$3" "$dir/loaded"; run ;;
kickstart) run ;;
bootout)
  [ -f "$dir/path" ] || exit 113
  if [ -f "$dir/slow" ]; then mv "$dir/slow" "$dir/leaving"; exit 36; fi
  rm -f "$dir/path" "$dir/pid" ;;
*) exit 64 ;;
esac
`

const fakeSystemctl = prologue + `[ "$1" = --user ] || exit 64
shift
fails "$1"
unit="$dir/home/.config/systemd/user"
case $1 in
show)
  if [ -f "$dir/path" ]; then
    echo LoadState=loaded; echo "FragmentPath=$(cat "$dir/path")"
  else
    echo LoadState=not-found; echo FragmentPath=
  fi
  if [ -f "$dir/pid" ]; then echo "MainPID=$(cat "$dir/pid")"; else echo MainPID=0; fi ;;
daemon-reload)
  rm -f "$dir/path"
  for f in "$unit"/*.service; do [ ! -f "$f" ] || { echo "$f" > "$dir/path"; cp "$f" "$dir/loaded"; }; done ;;
enable) [ -f "$unit/$2" ] || exit 1; touch "$dir/enabled" ;;
disable) [ -f "$unit/$2" ] || exit 1; rm -f "$dir/enabled" ;;
start) [ -f "$dir/path" ] || exit 5; run ;;
stop) rm -f "$dir/pid" ;;
*) exit 64 ;;
esac
`

// fixture is a home with a stand-in service manager.
type fixture struct {
	*testing.T
	m    *manager
	dir  string // the stand-in's state
	home string
}

func newFixture(t *testing.T, goos string) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{T: t, dir: dir, home: filepath.Join(dir, "home")}
	f.mkdir("home")
	script := map[string]string{"darwin": fakeLaunchctl, "linux": fakeSystemctl}[goos]
	f.write("ctl", strings.ReplaceAll(script, "{dir}", dir), 0o700)
	ctl := tool{path: filepath.Join(dir, "ctl"), env: []string{"PATH=/usr/bin:/bin"}}
	f.m = &manager{home: f.home, uid: os.Getuid(), startWait: 300 * time.Millisecond, settle: 300 * time.Millisecond}
	if goos == "darwin" {
		f.m.sup = &launchd{ctl: ctl, home: f.home, domain: "gui/501", stopWait: 5 * time.Second}
	} else {
		f.m.sup = &systemd{ctl: ctl, home: f.home}
	}
	return f
}

func (f *fixture) mkdir(name string) string {
	f.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		f.Fatal(err)
	}
	return path
}

func (f *fixture) write(name, content string, mode os.FileMode) string {
	f.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		f.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		f.Fatal(err)
	}
	return path
}

func (f *fixture) read(name string) string {
	f.Helper()
	return f.readFile(filepath.Join(f.dir, name))
}

func (f *fixture) readFile(path string) string {
	f.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // A path of this fixture.
	if err != nil && !os.IsNotExist(err) {
		f.Fatal(err)
	}
	return string(b)
}

func (f *fixture) runtimeJob(checkout string) Job {
	f.Helper()
	return Job{
		Role: RoleRuntime, Executable: f.write("callosum", "#!/bin/sh\n", 0o700),
		Directory: f.mkdir(checkout), DataDir: filepath.Join(f.home, ".callosum"), Args: []string{"host", "serve"},
	}
}

func (f *fixture) hubJob(listen string) Job {
	f.Helper()
	return Job{
		Role: RoleHub, Executable: f.write("callosum-computer", "#!/bin/sh\n", 0o700), Directory: f.home,
		Args: []string{"computer", "hub", "serve", "--state", f.mkdir("hub"), "--listen", listen},
	}
}

func (f *fixture) must(action string, job Job, installed, running bool) Status {
	f.Helper()
	s, err := f.m.manage(f.Context(), action, job)
	if err != nil {
		f.Fatalf("%s: %v", action, err)
	}
	if s.Installed != installed || s.Running != running || s.Label == "" {
		f.Fatalf("%s: got %+v, want installed=%t running=%t and a label", action, s, installed, running)
	}
	return s
}

func (f *fixture) refused(action string, job Job, want string) Status {
	f.Helper()
	s, err := f.m.manage(f.Context(), action, job)
	if err == nil || !strings.Contains(err.Error(), want) {
		f.Fatalf("%s: got %+v, %v; want an error with %q", action, s, err, want)
	}
	return s
}

func (f *fixture) definition(job Job) string {
	f.Helper()
	return f.m.sup.path(label(job))
}

func onBoth(t *testing.T, test func(*fixture)) {
	t.Helper()
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) { test(newFixture(t, goos)) })
	}
}

func TestLifecycle(t *testing.T) {
	onBoth(t, func(f *fixture) {
		job := f.runtimeJob("check out")
		id := Job{Role: job.Role, Directory: job.Directory, DataDir: job.DataDir} // what other commands know
		before := f.must("status", id, false, false)
		if after := f.must("install", job, true, true); after.Label != before.Label {
			f.Errorf("label changed from %s to %s", before.Label, after.Label)
		}
		f.must("status", id, true, true)
		f.must("stop", id, true, false)
		f.must("stop", id, true, false)
		f.must("start", id, true, true)
		f.must("start", id, true, true)
		f.must("restart", id, true, true)
		f.must("stop", id, true, false)
		f.must("restart", id, true, true)
		f.must("uninstall", id, false, false)
		f.must("uninstall", id, false, false)
		if _, err := os.Lstat(f.definition(job)); !os.IsNotExist(err) {
			f.Errorf("the definition is still there: %v", err)
		}
		if f.read("enabled") != "" || f.read("pid") != "" {
			f.Error("the service manager still has the service")
		}
		f.must("install", job, true, true)
	})
}

func TestStatusChangesNothing(t *testing.T) {
	onBoth(t, func(f *fixture) {
		f.must("status", f.runtimeJob("checkout"), false, false)
		for _, call := range strings.Split(strings.TrimSpace(f.read("calls")), "\n") {
			if verb := strings.TrimPrefix(call, "--user "); !strings.HasPrefix(verb, "print ") && !strings.HasPrefix(verb, "show ") {
				f.Errorf("status ran %q", call)
			}
		}
		if entries, err := os.ReadDir(f.home); err != nil || len(entries) != 0 {
			f.Errorf("status wrote to the home: %v, %v", entries, err)
		}
	})
}

func TestInstallAgain(t *testing.T) {
	onBoth(t, func(f *fixture) {
		job := f.hubJob("127.0.0.1:7001")
		f.must("install", job, true, true)

		// The same service keeps running: its process is not replaced.
		f.write("pid", "77\n", 0o600)
		f.must("install", job, true, true)
		if f.read("pid") != "77\n" {
			f.Error("an unchanged install restarted the service")
		}

		// Changed arguments reach the running service, under the same label.
		f.must("install", f.hubJob("127.0.0.1:7002"), true, true)
		if loaded := f.read("loaded"); !strings.Contains(loaded, "127.0.0.1:7002") || f.read("pid") == "77\n" {
			f.Errorf("the service still runs its old definition:\n%s", loaded)
		}
	})
}

func TestIdentity(t *testing.T) {
	f := newFixture(t, "linux")
	a, b := f.runtimeJob("a"), f.runtimeJob("b")
	other := a
	other.DataDir = f.mkdir("other data")
	link := filepath.Join(f.dir, "link")
	if err := os.Symlink(a.Directory, link); err != nil {
		t.Fatal(err)
	}
	linked := a
	linked.Directory = link
	first := f.must("status", a, false, false).Label
	if f.must("status", linked, false, false).Label != first {
		t.Error("a symlink to the checkout names another service")
	}
	if f.must("status", b, false, false).Label == first || f.must("status", other, false, false).Label == first {
		t.Error("another checkout or data directory shares the service")
	}
	// A checkout that was deleted can still be uninstalled.
	f.must("install", a, true, true)
	if err := os.Remove(a.Directory); err != nil {
		t.Fatal(err)
	}
	f.must("uninstall", a, false, false)
}

func TestForeignDefinitionIsLeftAlone(t *testing.T) {
	actions := []string{"install", "status", "start", "stop", "restart", "uninstall"}
	onBoth(t, func(f *fixture) {
		job := f.hubJob("127.0.0.1:7001")
		path := f.definition(job)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			f.Fatal(err)
		}
		check := func(name, want string) {
			before := f.readFile(path)
			if err := os.Remove(filepath.Join(f.dir, "calls")); err != nil && !os.IsNotExist(err) {
				f.Fatal(err)
			}
			for _, action := range actions {
				f.refused(action, job, want)
			}
			if f.readFile(path) != before {
				f.Errorf("%s: the definition was changed", name)
			}
			for _, verb := range []string{"boot", "kick", "enable", "disable", "start", "stop", "reload"} {
				if strings.Contains(f.read("calls"), verb) {
					f.Errorf("%s: the service manager was told to %s:\n%s", name, verb, f.read("calls"))
				}
			}
		}

		if err := os.WriteFile(path, []byte("someone else's"), 0o600); err != nil {
			f.Fatal(err)
		}
		check("foreign", "left as it is")

		if err := os.Remove(path); err != nil {
			f.Fatal(err)
		}
		if err := os.Symlink("/dev/null", path); err != nil {
			f.Fatal(err)
		}
		check("link", "left as it is")

		if err := os.Remove(path); err != nil {
			f.Fatal(err)
		}
		f.must("install", job, true, true)
		rel, err := filepath.Rel(f.dir, path)
		if err != nil {
			f.Fatal(err)
		}
		f.write(rel, strings.Replace(f.readFile(path), "7001", "7009", 1), 0o600)
		check("edited", "left as it is")

		// The label is loaded from a file that is not ours.
		if err := os.Remove(path); err != nil {
			f.Fatal(err)
		}
		f.write("path", "/elsewhere/job\n", 0o600)
		check("loaded elsewhere", "/elsewhere/job")
	})
}

func TestUninstallAfterDefinitionWasDeleted(t *testing.T) {
	onBoth(t, func(f *fixture) {
		job := f.hubJob("127.0.0.1:7001")
		f.must("install", job, true, true)
		if err := os.Remove(f.definition(job)); err != nil {
			f.Fatal(err)
		}
		f.must("status", job, false, true)
		f.must("uninstall", job, false, false)
	})
}

func TestSystemdStillRunsAForgottenUnit(t *testing.T) {
	f := newFixture(t, "linux")
	job := f.hubJob("127.0.0.1:7001")
	f.must("install", job, true, true)
	// Its file is gone and systemd was reloaded since.
	for _, path := range []string{f.definition(job), filepath.Join(f.dir, "path")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	f.must("status", job, false, true)
	f.must("uninstall", job, false, false)
}

// A hub or runtime waits for what it needs by failing and starting again. A
// connector retries its connections itself: when it exits with an error,
// such as after every pairing was revoked, starting it again is no use.
func TestRestartPolicy(t *testing.T) {
	for goos, want := range map[string]struct{ failure, crash string }{
		"darwin": {"<key>SuccessfulExit</key>\n\t\t<false/>", "<key>Crashed</key>\n\t\t<true/>"},
		"linux":  {"\nRestart=on-failure\n", "\nRestart=on-abnormal\n"},
	} {
		t.Run(goos, func(t *testing.T) {
			f := newFixture(t, goos)
			connector := awkwardConnector(f)
			for _, test := range []struct {
				job          Job
				has, without string
			}{
				{f.hubJob("127.0.0.1:7001"), want.failure, want.crash},
				{f.runtimeJob("checkout"), want.failure, want.crash},
				{connector, want.crash, want.failure},
			} {
				got := string(f.m.sup.render(label(test.job), test.job))
				if !strings.Contains(got, test.has) || strings.Contains(got, test.without) {
					t.Errorf("%s has the wrong restart policy:\n%s", test.job.Role, got)
				}
			}
		})
	}
}

func TestManagerFailures(t *testing.T) {
	onBoth(t, func(f *fixture) {
		job := f.hubJob("127.0.0.1:7001")
		start, stop, query := "bootstrap", "bootout", "print"
		if _, linux := f.m.sup.(*systemd); linux {
			start, stop, query = "start", "stop", "show"
		}
		f.refused("start", job, "not installed")
		f.refused("stop", job, "not installed")
		f.refused("restart", job, "not installed")

		f.write("fail", query, 0o600)
		f.refused("install", job, "stand-in refuses "+query)
		if _, err := os.Lstat(f.definition(job)); !os.IsNotExist(err) {
			f.Error("a definition was written although the manager does not answer")
		}

		f.write("fail", start, 0o600)
		if s := f.refused("install", job, "stand-in refuses "+start); !s.Installed || s.Running {
			f.Errorf("got %+v, want the status after the failure", s)
		}
		f.write("fail", "", 0o600)
		f.must("install", job, true, true) // finishes the failed attempt

		f.write("fail", stop, 0o600)
		if s := f.refused("uninstall", job, "stand-in refuses "+stop); !s.Installed || !s.Running {
			f.Errorf("got %+v, want the service still there", s)
		}
		f.refused("install", f.hubJob("127.0.0.1:7002"), "stand-in refuses "+stop)
		if !strings.Contains(f.readFile(f.definition(job)), "7001") {
			f.Error("the definition changed under a service that could not be stopped")
		}
		f.write("fail", "", 0o600)
		f.must("stop", job, true, false)

		f.write("crash", "", 0o600)
		f.refused("start", job, "did not stay running")
	})
}

func TestCancelledBeforeChange(t *testing.T) {
	onBoth(t, func(f *fixture) {
		ctx, cancel := context.WithCancel(f.Context())
		cancel()
		job := f.hubJob("127.0.0.1:7001")
		if _, err := f.m.manage(ctx, "install", job); err == nil {
			f.Error("a cancelled install succeeded")
		}
		if _, err := os.Lstat(f.definition(job)); !os.IsNotExist(err) {
			f.Error("a cancelled install wrote a definition")
		}
	})
}

func TestLaunchdWaitsForTheOldProcess(t *testing.T) {
	f := newFixture(t, "darwin")
	job := f.hubJob("127.0.0.1:7001")
	f.must("install", job, true, true)
	f.write("slow", "", 0o600)
	f.must("restart", job, true, true)
}

func TestConcurrentChangeIsRefused(t *testing.T) {
	f := newFixture(t, "linux")
	job := f.hubJob("127.0.0.1:7001")
	f.must("install", job, true, true)
	unlock, err := lock(filepath.Dir(f.definition(job)))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	f.refused("stop", job, "another callosum command")
	f.must("status", job, true, true)
}

func TestNoEnvironmentIsCaptured(t *testing.T) {
	t.Setenv("SOMA_TOKEN", "secret-canary")
	onBoth(t, func(f *fixture) {
		job := f.runtimeJob("checkout")
		f.must("install", job, true, true)
		if strings.Contains(f.read("loaded")+f.read("env"), "secret-canary") {
			f.Error("the caller's environment reached the definition or the manager")
		}
		info, err := os.Stat(f.definition(job))
		if err != nil || info.Mode().Perm() != 0o600 {
			f.Errorf("definition is not private: %v, %v", info, err)
		}
	})
}

func TestRefusedJobs(t *testing.T) {
	f := newFixture(t, "linux")
	hub, run := f.hubJob("127.0.0.1:7001"), f.runtimeJob("checkout")
	state := f.mkdir("state")
	connector := hub
	connector.Role, connector.Args = RoleConnector, []string{"computer", "connect", "--state", state, "--workspace", "w=" + state}
	f.must("install", connector, true, true)
	f.must("uninstall", connector, false, false)

	open := f.write("open", "", 0o700)
	if err := os.Chmod(open, 0o777); err != nil { //nolint:gosec // The unsafe mode is what is refused.
		t.Fatal(err)
	}
	plain := f.write("plain", "", 0o600)
	with := func(job Job, change func(*Job)) Job { change(&job); return job }
	args := func(job Job, args ...string) Job { job.Args = args; return job }
	for name, test := range map[string]struct {
		job  Job
		want string
	}{
		"role":                  {with(hub, func(j *Job) { j.Role = "cron" }), "role"},
		"relative executable":   {with(hub, func(j *Job) { j.Executable = "callosum" }), "absolute"},
		"missing executable":    {with(hub, func(j *Job) { j.Executable = "/nonexistent/x" }), "no such file"},
		"writable executable":   {with(hub, func(j *Job) { j.Executable = open }), "other users can change"},
		"plain file":            {with(hub, func(j *Job) { j.Executable = plain }), "not an executable"},
		"translocated":          {with(hub, func(j *Job) { j.Executable = "/private/AppTranslocation/x/callosum" }), "move the app"},
		"hub outside home":      {with(hub, func(j *Job) { j.Directory = state }), "home"},
		"hub data":              {with(hub, func(j *Job) { j.DataDir = state }), "data directory"},
		"hub driver":            {with(hub, func(j *Job) { j.DriverDir = state }), "driver"},
		"driver missing":        {with(connector, func(j *Job) { j.DriverDir = state }), "cua-driver"},
		"runtime data missing":  {with(run, func(j *Job) { j.DataDir = "" }), "absolute"},
		"runtime directory":     {with(run, func(j *Job) { j.Directory = f.dir + "/none" }), "no such file"},
		"runtime in system":     {with(run, func(j *Job) { j.Directory = "/usr" }), "belong"},
		"line break":            {with(run, func(j *Job) { j.Directory = "/a\nExecStart=/bin/sh" }), "control"},
		"runtime network":       {args(run, "host", "serve", "--listen", "0.0.0.0:1"), "arguments"},
		"shell":                 {args(hub, "-c", "true"), "arguments"},
		"no arguments":          {args(hub), "arguments"},
		"stray secret":          {args(hub, append(hub.Args, "secret-canary")...), "arguments"},
		"unknown flag":          {args(hub, append(hub.Args, "--token", "secret-canary")...), "arguments"},
		"no listener":           {args(hub, "runtime", "serve", "--state", state), "arguments"},
		"two listeners":         {args(hub, append(hub.Args, "--listen", "127.0.0.1:2")...), "arguments"},
		"every interface":       {args(hub, "runtime", "serve", "--state", state, "--listen", "0.0.0.0:1"), "arguments"},
		"relative state":        {args(hub, "runtime", "serve", "--state", "hub", "--listen", "127.0.0.1:1"), "arguments"},
		"connector without use": {args(connector, "computer", "connect", "--state", state), "arguments"},
		"relative workspace":    {args(connector, "computer", "connect", "--state", state, "--workspace", "w=x"), "arguments"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.m.manage(t.Context(), "install", test.job)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error with %q", err, test.want)
			}
			if strings.Contains(err.Error(), "secret-canary") {
				t.Errorf("the error repeats an argument: %v", err)
			}
		})
	}
	if entries, _ := filepath.Glob(filepath.Join(f.home, ".config/systemd/user/*")); len(entries) != 0 {
		t.Errorf("a refused job left %v", entries)
	}
	f.refused("reload", hub, "action")
	f.m.uid = 0
	f.refused("status", hub, "root")
}

const awkward = `a b"c'd\e$HOME ${X} %h;<&>é`

// awkwardConnector has characters in every value that a definition must escape.
func awkwardConnector(f *fixture) Job {
	f.Helper()
	driver := f.mkdir("drivers " + awkward)
	f.write("drivers "+awkward+"/cua-driver", "#!/bin/sh\n", 0o700)
	state := f.mkdir("state " + awkward)
	return Job{
		Role: RoleConnector, Executable: f.write("exe "+awkward, "#!/bin/sh\n", 0o700), Directory: f.home, DriverDir: driver,
		Args: []string{"computer", "connect", "--state", state, "--workspace", awkward + "=" + state},
	}
}

func TestLaunchAgentDefinition(t *testing.T) {
	f := newFixture(t, "darwin")
	job := awkwardConnector(f)
	s := f.must("install", job, true, true)
	content := f.read("loaded")
	want := append([]string{job.Executable}, job.Args...)
	if got := plistStrings(t, content, "ProgramArguments"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("arguments\n%q, want\n%q", got, want)
	}
	if got := plistStrings(t, content, "Label"); len(got) != 1 || got[0] != s.Label {
		t.Errorf("label %q, want %q", got, s.Label)
	}
	if got := plistStrings(t, content, "WorkingDirectory"); len(got) != 1 || got[0] != f.home {
		t.Errorf("working directory %q", got)
	}
	if got := plistStrings(t, content, "EnvironmentVariables"); len(got) != 1 || !strings.HasPrefix(got[0], job.DriverDir+":") {
		t.Errorf("environment %q, want only a PATH that starts with the driver", got)
	}
	lintPlist(t, f.definition(job))
	run := f.runtimeJob("checkout")
	b := string(f.m.sup.render(label(run), run))
	if got := plistStrings(t, b, "EnvironmentVariables"); len(got) != 2 || got[1] != run.DataDir {
		t.Errorf("environment %q, want PATH and CALLOSUM_HOME", got)
	}
}

func lintPlist(t *testing.T, path string) {
	t.Helper()
	if plutil, err := exec.LookPath("plutil"); err == nil {
		if out, err := exec.CommandContext(t.Context(), plutil, "-lint", path).CombinedOutput(); err != nil { //nolint:gosec // Apple's read-only validator on a fixture.
			t.Errorf("plutil: %v: %s", err, out)
		}
	}
}

// plistStrings returns the strings in the value of key.
func plistStrings(t *testing.T, content, key string) []string {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(content))
	var found []string
	inside := false
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return found
		}
		if err != nil {
			t.Fatalf("not XML: %v\n%s", err, content)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" && start.Name.Local != "string" {
			// A key of the outer dictionary ends the value; those in the
			// environment are indented deeper.
			continue
		}
		var text string
		if err := d.DecodeElement(&text, &start); err != nil {
			t.Fatal(err)
		}
		switch {
		case start.Name.Local == "string" && inside:
			found = append(found, text)
		case start.Name.Local == "key" && text != "PATH" && text != "CALLOSUM_HOME":
			inside = text == key
		}
	}
}

func TestSystemdDefinition(t *testing.T) {
	f := newFixture(t, "linux")
	job := awkwardConnector(f)
	f.must("install", job, true, true)
	content := f.read("loaded")
	// In quotes systemd unescapes \\ and \", expands %% to %, and leaves $
	// alone because of the ':' prefix.
	escaped := `a b\"c'd\\e$HOME ${X} %%h;<&>é`
	for _, line := range []string{
		`ExecStart=":` + f.dir + `/exe ` + escaped + `" "computer" "connect" "--state" "` + f.dir + `/state ` + escaped +
			`" "--workspace" "` + escaped + `=` + f.dir + `/state ` + escaped + `"`,
		`WorkingDirectory=` + f.home,
		`Environment="PATH=` + f.dir + `/drivers ` + escaped + `:` + servicePATH + `"`,
		`WantedBy=default.target`,
	} {
		if !strings.Contains(content, "\n"+line+"\n") {
			t.Errorf("missing line\n%s\nin\n%s", line, content)
		}
	}
	if strings.Contains(content, "CALLOSUM_HOME") {
		t.Error("a connector has no data directory")
	}
	run := f.runtimeJob("100% checkout")
	b := string(f.m.sup.render(label(run), run))
	for _, line := range []string{`WorkingDirectory=` + f.dir + `/100%% checkout`, `Environment="CALLOSUM_HOME=` + run.DataDir + `"`} {
		if !strings.Contains(b, "\n"+line+"\n") {
			t.Errorf("missing line %s in\n%s", line, b)
		}
	}
}

// A temporary HOME must never lead to the account's real services.
func TestOtherHomeIsRefused(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("without cgo, Linux takes the account's home from HOME")
	}
	t.Setenv("HOME", t.TempDir())
	if _, err := system(); err == nil || !strings.Contains(err.Error(), "HOME") {
		t.Errorf("got %v, want a refusal", err)
	}
}
