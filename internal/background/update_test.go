//go:build darwin || linux

package background

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func nothing(context.Context) error { return nil }

func (f *fixture) connector(states ...string) Job {
	f.Helper()
	args := []string{"computer", "connect"}
	for _, state := range states {
		args = append(args, "--state", f.mkdir(state))
	}
	return Job{
		Role: RoleConnector, Executable: f.write("callosum-computer", "#!/bin/sh\n", 0o700), Directory: f.home,
		Args: append(args, "--workspace", "code="+f.mkdir("my code")),
	}
}

func with(job Job) func(Current) (Job, error) {
	return func(Current) (Job, error) { return job, nil }
}

func TestSetupReadsBackTheInstalledConnector(t *testing.T) {
	onBoth(t, func(f *fixture) {
		job := awkwardConnector(f)
		f.must("install", job, true, true)
		f.write("pid", "77\n", 0o600)
		s, err := f.m.update(f.Context(), RoleConnector, func(now Current) (Job, error) {
			got := now.Job
			if !now.Installed || !now.Running || got.Executable != job.Executable || got.Directory != job.Directory ||
				got.DriverDir != job.DriverDir || !slices.Equal(got.Args, job.Args) {
				f.Errorf("got %+v, want %+v", now, job)
			}
			return got, nil
		}, nothing)
		if err != nil || !s.Running || f.read("pid") != "77\n" {
			f.Errorf("an unchanged connector was disturbed: %+v %v", s, err)
		}
	})
}

func TestSetupCommitsOnlyAnInstallableJob(t *testing.T) {
	onBoth(t, func(f *fixture) {
		committed := false
		commit := func(context.Context) error { committed = true; return nil }
		bad := f.connector("one")
		bad.Executable = "/nonexistent/x"
		if _, err := f.m.update(f.Context(), RoleConnector, with(bad), commit); err == nil || committed {
			t.Errorf("commit ran for a job that cannot be installed: %v", err)
		}
		f.write("path", "/elsewhere/job\n", 0o600) // not ours
		if _, err := f.m.update(f.Context(), RoleConnector, with(f.connector("one")), commit); err == nil || committed {
			t.Errorf("commit ran beside a foreign service: %v", err)
		}
		if err := os.Remove(filepath.Join(f.dir, "path")); err != nil {
			f.Fatal(err)
		}
		no := errors.New("declined")
		s, err := f.m.update(f.Context(), RoleConnector, with(f.connector("one")), func(context.Context) error { return no })
		if !errors.Is(err, no) || s.Installed || s.Running {
			t.Errorf("declined: %+v %v", s, err)
		}
	})
}

func TestSetupFailureRestoresTheWorkingConnector(t *testing.T) {
	onBoth(t, func(f *fixture) {
		start, stop := "bootstrap", "bootout"
		if _, linux := f.m.sup.(*systemd); linux {
			start, stop = "start", "stop"
		}
		old, wider := f.connector("one"), f.connector("one", "two")
		f.must("install", old, true, true)
		before := f.readFile(f.definition(old))
		check := func(name string, err error, running bool) {
			f.Helper()
			if err == nil {
				f.Fatalf("%s: update succeeded", name)
			}
			f.must("status", old, true, running)
			if f.readFile(f.definition(old)) != before {
				f.Errorf("%s: the old definition is gone", name)
			}
		}

		f.write("fail", stop, 0o600)
		_, err := f.m.update(f.Context(), RoleConnector, with(wider), nothing)
		check("cannot stop", err, true)
		f.write("fail", "", 0o600)

		// The wider connector ends at once; the old one can run.
		script := strings.Replace(f.read("ctl"), `if [ -f "$dir/crash" ]`, `if grep -q '/two' "$dir/loaded"`, 1)
		f.write("ctl", script, 0o700)
		_, err = f.m.update(f.Context(), RoleConnector, with(wider), nothing)
		check("ends at once", err, true)
		if !strings.Contains(err.Error(), "previous service was restored") || !strings.Contains(f.read("loaded"), "/one") || strings.Contains(f.read("loaded"), "/two") {
			f.Errorf("not restored: %v", err)
		}

		// It has a process for a moment and then ends.
		f.write("ctl", strings.Replace(script, `rm -f "$dir/pid"; else`, `echo 9 > "$dir/pid"; (sleep 0.1; rm -f "$dir/pid") >/dev/null 2>&1 & else`, 1), 0o700)
		_, err = f.m.update(f.Context(), RoleConnector, with(wider), nothing)
		check("ends soon", err, true)

		f.must("stop", old, true, false)
		f.write("fail", start, 0o600)
		_, err = f.m.update(f.Context(), RoleConnector, with(wider), nothing)
		check("was stopped", err, false)
	})
}

func TestSetupCancelledDuringRestartRestores(t *testing.T) {
	onBoth(t, func(f *fixture) {
		f.m.settle = 2 * time.Second
		old := f.connector("one")
		f.must("install", old, true, true)
		ctx, cancel := context.WithTimeout(f.Context(), time.Second) // during settle
		defer cancel()
		_, err := f.m.update(ctx, RoleConnector, with(f.connector("one", "two")), nothing)
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "restored") {
			f.Fatalf("got %v", err)
		}
		f.must("status", old, true, true)
		if strings.Contains(f.read("loaded"), "/two") {
			f.Error("the interrupted connector still runs")
		}
	})
}

func TestSetupNamesTheAppOnlyFromItsBundle(t *testing.T) {
	f := newFixture(t, "darwin")
	info := func(id string) string {
		return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>Callosum</string>
<!-- a comment --><key>CFBundleIdentifier</key><string>` + id + `</string>
</dict></plist>`
	}
	job := f.connector("one")
	for name, test := range map[string]struct {
		dir, id string
		want    []string
	}{
		"app":        {"Callosum.app/Contents/MacOS", "CallosumDesktop", []string{"CallosumDesktop"}},
		"other app":  {"Other.app/Contents/MacOS", "com.example.other", nil},
		"no bundle":  {"plain/Contents/MacOS", "CallosumDesktop", nil},
		"standalone": {"bin", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f.mkdir(test.dir)
			if test.id != "" {
				f.write(filepath.Join(filepath.Dir(test.dir), "Info.plist"), info(test.id), 0o600)
			}
			app := job
			app.Executable = f.write(filepath.Join(test.dir, "callosum-computer"), "#!/bin/sh\n", 0o700)
			f.must("install", app, true, true)
			if got := plistStrings(t, f.read("loaded"), "AssociatedBundleIdentifiers"); !slices.Equal(got, test.want) {
				t.Errorf("got %q, want %q", got, test.want)
			}
			lintPlist(t, f.definition(app))
			// Reading it back keeps the program and arguments.
			now, err := f.m.sup.parse([]byte(f.read("loaded")))
			if err != nil || now.Executable != app.Executable || !slices.Equal(now.Args, app.Args) {
				t.Errorf("read back %+v, %v", now, err)
			}
		})
	}
	// The real app has the identifier that the definition names.
	b, err := os.ReadFile("../../apps/desktop-old/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if got := plistStrings(t, string(b), "CFBundleIdentifier"); !slices.Equal(got, []string{desktopBundleID}) {
		t.Errorf("the app is %q", got)
	}
	hub := f.hubJob("127.0.0.1:7001")
	hub.Executable = filepath.Join(f.dir, "Callosum.app/Contents/MacOS/callosum-computer")
	if strings.Contains(string(f.m.sup.render(label(hub), hub)), "AssociatedBundleIdentifiers") {
		t.Error("only the connector names the app")
	}
}
