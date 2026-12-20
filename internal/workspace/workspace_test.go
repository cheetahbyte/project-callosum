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

func TestStartValidatesWorkspaceAndGrant(t *testing.T) {
	a, _ := checkouts(t)
	if _, err := Start("relative", None); !errors.Is(err, ErrInvalid) {
		t.Errorf("relative start: %v", err)
	}
	if _, err := Start(filepath.Join(a, "missing"), None); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing start: %v", err)
	}
	if _, err := Start(a, Grant("allow-everything")); err == nil {
		t.Error("unknown grant accepted")
	}
	s, err := Start(a+"/.", Write)
	if err != nil || s.Dir() != a || s.Origin() != a || s.Grant() != Write || s.Lowered() {
		t.Fatalf("Start: %+v, %v", s, err)
	}
}

func TestSwitchScopesChangingGrantsToTheOrigin(t *testing.T) {
	for _, c := range []struct {
		granted, elsewhere Grant
	}{
		{None, None},
		{ReadOnly, ReadOnly},
		{Write, ReadOnly},
		{Native, ReadOnly},
	} {
		t.Run(string(c.granted)+"_", func(t *testing.T) {
			a, b := checkouts(t)
			s, err := Start(a, c.granted)
			if err != nil {
				t.Fatal(err)
			}
			lowers := c.elsewhere != c.granted
			away, err := s.Switch("../b")
			if err != nil {
				t.Fatal(err)
			}
			if !away.Moved || away.Scope.Dir() != b || away.Scope.Grant() != c.elsewhere || away.Lowered != lowers || away.Restored || away.Scope.Lowered() != lowers {
				t.Fatalf("switch away: %+v", away)
			}
			back, err := away.Scope.Switch(a)
			if err != nil {
				t.Fatal(err)
			}
			if !back.Moved || back.Scope.Dir() != a || back.Scope.Grant() != c.granted || back.Lowered || back.Restored != lowers {
				t.Fatalf("switch back: %+v", back)
			}
			if s.Dir() != a || away.Scope.Dir() != b {
				t.Fatal("a switch changed the scope it was called on")
			}
		})
	}
}

func TestSwitchToSubdirectoryOfOriginStillLowers(t *testing.T) {
	a, _ := checkouts(t)
	if err := os.Mkdir(filepath.Join(a, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, _ := Start(a, Native)
	c, err := s.Switch("sub")
	if err != nil || c.Scope.Grant() != ReadOnly || !c.Lowered {
		t.Fatalf("subdirectory: %+v, %v", c, err)
	}
}

func TestSwitchToSameWorkspaceChangesNothing(t *testing.T) {
	a, _ := checkouts(t)
	s, _ := Start(a, Write)
	c, err := s.Switch("../a/")
	if err != nil || c.Moved || c.Lowered || c.Restored || c.Scope != s {
		t.Fatalf("same workspace: %+v, %v", c, err)
	}
}

func TestFailedSwitchKeepsScope(t *testing.T) {
	a, _ := checkouts(t)
	s, _ := Start(a, Write)
	c, err := s.Switch("missing")
	if !errors.Is(err, ErrInvalid) || c.Scope != s || c.Moved {
		t.Fatalf("failed switch: %+v, %v", c, err)
	}
	if _, err := (Scope{}).Switch(a); err == nil {
		t.Fatal("zero scope switched")
	}
}
