package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// checkouts makes two synthetic checkouts, a and b, side by side.
func checkouts(t *testing.T) (a, b string) {
	t.Helper()
	root := t.TempDir()
	a, b = filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

func TestResolve(t *testing.T) {
	a, b := checkouts(t)
	file := filepath.Join(a, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, want string }{
		{"../b", b},
		{b, b},
		{b + "/", b},
		{"../a/./../b", b},
		{".", a},
	} {
		if got, err := Resolve(a, c.path); err != nil || got != c.want {
			t.Errorf("Resolve(a, %q) = %q, %v; want %q", c.path, got, err, c.want)
		}
	}
}

func TestResolveRefusesUnusablePaths(t *testing.T) {
	a, b := checkouts(t)
	if err := os.WriteFile(filepath.Join(a, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", b)
	t.Setenv("B", b)
	for _, c := range []struct{ path, says string }{
		{"", "empty"},
		{"  ", "empty"},
		{"missing", "no such directory"},
		{"file.txt", "not a directory"},
		{"~", "taken literally"},
		{"$B", "taken literally"},
		{"../*", "taken literally"},
		{`"../b"`, "no such directory"},
		{"a\x00b", "NUL"},
	} {
		got, err := Resolve(a, c.path)
		if !errors.Is(err, ErrInvalid) || got != "" || !strings.Contains(err.Error(), c.says) {
			t.Errorf("Resolve(a, %q) = %q, %v; want ErrInvalid saying %q", c.path, got, err, c.says)
		}
	}
	if _, err := Resolve("relative", "b"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a relative path against a relative base: %v", err)
	}
}

func TestResolveRefusesUnreadableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	a, _ := checkouts(t)
	locked := filepath.Join(a, "locked")
	if err := os.Mkdir(locked, 0o100); err != nil { // search only, no read; empty, so cleanup can still remove it
		t.Fatal(err)
	}
	if _, err := Resolve(a, "locked"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("unreadable directory: %v", err)
	}
}

func TestStartValidatesWorkspace(t *testing.T) {
	a, _ := checkouts(t)
	if _, err := Start("relative"); !errors.Is(err, ErrInvalid) {
		t.Errorf("relative start: %v", err)
	}
	if _, err := Start(filepath.Join(a, "missing")); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing start: %v", err)
	}
	s, err := Start(a + "/.")
	if err != nil || s.Dir() != a || s.Check() != nil {
		t.Fatalf("Start: %+v, %v", s, err)
	}
}

func TestSwitchMovesAndComesBack(t *testing.T) {
	a, b := checkouts(t)
	s, err := Start(a)
	if err != nil {
		t.Fatal(err)
	}
	away, err := s.Switch("../b")
	if err != nil || !away.Moved || away.Scope.Dir() != b || away.Scope.Check() != nil {
		t.Fatalf("switch away: %+v, %v", away, err)
	}
	back, err := away.Scope.Switch(a)
	if err != nil || !back.Moved || back.Scope.Dir() != a || back.Scope.Check() != nil {
		t.Fatalf("switch back: %+v, %v", back, err)
	}
	if s.Dir() != a || away.Scope.Dir() != b {
		t.Fatal("a switch changed the scope it was called on")
	}
}

// replaceDir makes the path dir name another directory than the one a
// scope chose, while that one still exists.
type replaceDir func(t *testing.T, dir string)

var replacements = map[string]replaceDir{
	"retargeted symlink": func(t *testing.T, dir string) {
		t.Helper()
		other := filepath.Join(filepath.Dir(dir), "other")
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, dir); err != nil {
			t.Fatal(err)
		}
	},
	"replaced directory": func(t *testing.T, dir string) {
		t.Helper()
		// Renamed rather than removed, so the new directory cannot reuse
		// the old one's file identity.
		if err := os.Rename(dir, dir+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	},
	"removed directory": func(t *testing.T, dir string) {
		t.Helper()
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	},
}

// replaceable returns a directory, a symlink to it for the retargeted
// case, and a sibling b.
func replaceable(t *testing.T, name string) (dir, b string) {
	t.Helper()
	a, b := checkouts(t)
	if name != "retargeted symlink" {
		return a, b
	}
	link := filepath.Join(filepath.Dir(a), "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	return link, b
}

func TestReplacedWorkspaceIsStale(t *testing.T) {
	for name, replace := range replacements {
		t.Run(name+"/starting", func(t *testing.T) {
			dir, _ := replaceable(t, name)
			s, err := Start(dir)
			if err != nil {
				t.Fatal(err)
			}
			replace(t, dir)
			if err := s.Check(); !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), dir) {
				t.Fatalf("Check after replacement: %v", err)
			}
		})
		t.Run(name+"/switched", func(t *testing.T) {
			dir, b := replaceable(t, name)
			s, _ := Start(b)
			c, err := s.Switch(dir)
			if err != nil {
				t.Fatal(err)
			}
			replace(t, dir)
			if err := c.Scope.Check(); !errors.Is(err, ErrStale) {
				t.Fatalf("Check after replacement: %v", err)
			}
		})
	}
}

func TestSwitchToReplacedPathChoosesWhatItNamesNow(t *testing.T) {
	for _, name := range []string{"retargeted symlink", "replaced directory"} {
		t.Run(name, func(t *testing.T) {
			dir, b := replaceable(t, name)
			s, _ := Start(dir)
			replacements[name](t, dir)
			c, err := s.Switch(dir)
			if err != nil || !c.Moved || c.Scope.Dir() != dir || c.Scope.Check() != nil {
				t.Fatalf("switch to the same path: %+v, %v", c, err)
			}
			// Leaving and returning also chooses the directory named now.
			away, _ := s.Switch(b)
			back, err := away.Scope.Switch(dir)
			if err != nil || !back.Moved || back.Scope.Check() != nil {
				t.Fatalf("return: %+v, %v", back, err)
			}
		})
	}
}

func TestSwitchToSameWorkspaceChangesNothing(t *testing.T) {
	a, _ := checkouts(t)
	s, _ := Start(a)
	c, err := s.Switch("../a/")
	if err != nil || c.Moved || c.Scope != s {
		t.Fatalf("same workspace: %+v, %v", c, err)
	}
}

func TestFailedSwitchKeepsScope(t *testing.T) {
	a, _ := checkouts(t)
	s, _ := Start(a)
	c, err := s.Switch("missing")
	if !errors.Is(err, ErrInvalid) || c.Scope != s || c.Moved {
		t.Fatalf("failed switch: %+v, %v", c, err)
	}
	if _, err := (Scope{}).Switch(a); err == nil {
		t.Fatal("zero scope switched")
	}
	if err := (Scope{}).Check(); err == nil {
		t.Fatal("zero scope checked")
	}
}
