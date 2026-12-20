package localtools_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func TestGuidanceLoadsRootAgentsFileWithDigest(t *testing.T) {
	dir := t.TempDir()
	content := "  Run `go test ./...` before committing.\n"
	writeGuidance(t, dir, content)

	g := open(t, dir).Guidance()

	sum := sha256.Sum256([]byte(content))
	if !g.Loaded() || g.Text != content || g.Size != int64(len(content)) || g.SHA256 != hex.EncodeToString(sum[:]) || g.Skipped != "" {
		t.Errorf("Guidance() = %+v, want the exact file with its size and digest", g)
	}
}

func TestGuidanceSkipsWithReason(t *testing.T) {
	outside := t.TempDir()
	writeGuidance(t, outside, "outside rules\n")
	cases := map[string]struct {
		setup func(t *testing.T, dir string)
		want  string
	}{
		"absent": {func(*testing.T, string) {}, localtools.SkipAbsent},
		"empty": {func(t *testing.T, dir string) {
			t.Helper()
			writeGuidance(t, dir, " \n\t\n")
		}, localtools.SkipEmpty},
		"too large": {func(t *testing.T, dir string) {
			t.Helper()
			writeGuidance(t, dir, strings.Repeat("a", localtools.MaxGuidanceBytes+1))
		}, localtools.SkipTooLarge},
		"binary": {func(t *testing.T, dir string) {
			t.Helper()
			writeGuidance(t, dir, "rules\x00more")
		}, localtools.SkipNotText},
		"invalid": {func(t *testing.T, dir string) {
			t.Helper()
			writeGuidance(t, dir, "rules \xff")
		}, localtools.SkipNotText},
		"directory": {func(t *testing.T, dir string) {
			t.Helper()
			mkdir(t, filepath.Join(dir, "AGENTS.md"))
		}, localtools.SkipNotRegular},
		"symlink escape": {func(t *testing.T, dir string) {
			t.Helper()
			symlink(t, filepath.Join(outside, "AGENTS.md"), filepath.Join(dir, "AGENTS.md"))
		}, localtools.SkipOutside},
		"relative symlink escape": {func(t *testing.T, dir string) {
			t.Helper()
			rel, err := filepath.Rel(dir, filepath.Join(outside, "AGENTS.md"))
			if err != nil {
				t.Fatal(err)
			}
			symlink(t, rel, filepath.Join(dir, "AGENTS.md"))
		}, localtools.SkipOutside},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			g := open(t, dir).Guidance()
			if g.Loaded() || g.Skipped != tc.want || g.Text != "" {
				t.Errorf("Guidance() = %+v, want skipped %q without text", g, tc.want)
			}
		})
	}
}

func TestGuidanceFollowsSymlinkInsideWorkspace(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, "docs"))
	writeGuidance(t, filepath.Join(dir, "docs"), "shared rules\n")
	symlink(t, filepath.Join("docs", "AGENTS.md"), filepath.Join(dir, "AGENTS.md"))

	if g := open(t, dir).Guidance(); !g.Loaded() || g.Text != "shared rules\n" {
		t.Errorf("Guidance() = %+v, want the in-workspace target", g)
	}
}

func TestGuidanceIgnoresParentDirectories(t *testing.T) {
	parent := t.TempDir()
	writeGuidance(t, parent, "parent rules\n")
	dir := filepath.Join(parent, "child")
	mkdir(t, dir)

	if g := open(t, dir).Guidance(); g.Loaded() || g.Skipped != localtools.SkipAbsent {
		t.Errorf("Guidance() = %+v, want absent: parents are never read", g)
	}
}

func TestGuidanceAcceptsFileAtLimit(t *testing.T) {
	dir := t.TempDir()
	writeGuidance(t, dir, strings.Repeat("a", localtools.MaxGuidanceBytes))

	if g := open(t, dir).Guidance(); !g.Loaded() || g.Size != localtools.MaxGuidanceBytes {
		t.Errorf("Guidance() = %+v, want loaded at the limit", g)
	}
}

func TestGuidanceOnClosedWorkspaceIsUnreadable(t *testing.T) {
	dir := t.TempDir()
	writeGuidance(t, dir, "rules\n")
	ws, err := localtools.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}

	if g := ws.Guidance(); g.Loaded() || g.Skipped != localtools.SkipUnreadable {
		t.Errorf("Guidance() = %+v, want unreadable", g)
	}
}

func writeGuidance(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}
