package computercli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func TestServiceInstallRefusesForegroundHub(t *testing.T) {
	state := shortTempDir(t)
	lock, err := computer.LockState(state)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIgnoring(lock)
	_, diag, code := call(t, "", "runtime", "install", "--state", state, "--listen", "127.0.0.1:7777")
	if code != 1 || !strings.Contains(diag, "another owner") {
		t.Fatalf("should leave foreground hub alone: %d %s", code, diag)
	}
}

func TestServiceInstallNeedsAPairing(t *testing.T) {
	state := shortTempDir(t)
	_, diag, code := call(t, "", "computer", "install", "--state", state, "--workspace", "work="+t.TempDir())
	if code != 1 || !strings.Contains(diag, "pair") {
		t.Fatalf("should not install without a pairing: %d %s", code, diag)
	}
	if _, err := os.Stat(filepath.Join(state, "identity.key")); !os.IsNotExist(err) {
		t.Error("install created a new identity")
	}
}

func TestServiceConnectorReusesPairingsAndWorkspace(t *testing.T) {
	_, first := pairComputer(t)
	_, second := pairComputer(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	root := filepath.Join(t.TempDir(), "Test Work")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(root))
	job, err := computerJob("connector", []string{"--state", first, "--workspace", "work=Test Work", "--state", second})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"computer", "connect", "--state", first, "--state", second, "--workspace", "work=" + resolved}
	if !slices.Equal(job.Args, want) || job.DriverDir != "" {
		t.Fatalf("job: %+v", job)
	}
}

func TestServiceHubValidatesListener(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:7777", "[::]:7777", "127.0.0.1:0", "localhost:7777", "[::ffff:0.0.0.0]:7777"} {
		if _, err := hubArgs([]string{"--state", shortTempDir(t), "--listen", addr}); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
}

func TestServiceInstallRequiresExplicitPaths(t *testing.T) {
	dir := shortTempDir(t)
	t.Chdir(dir)
	for _, state := range []string{".", "..", "bad\nname"} {
		if _, err := hubArgs([]string{"--state", state, "--listen", "127.0.0.1:7777"}); err == nil {
			t.Errorf("accepted %q", state)
		}
	}
}
