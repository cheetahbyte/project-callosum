package localtools_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDigestHashesRegularFilesInsideTheWorkspace(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(dir, "sub", "a.txt"), "hello")
	write(t, filepath.Join(outside, "secret"), "outside")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub/a.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	ws := open(t, dir)

	sum, size, exists, err := ws.Digest("sub/a.txt")
	want := sha256.Sum256([]byte("hello"))
	if err != nil || !exists || size != 5 || sum != hex.EncodeToString(want[:]) {
		t.Fatalf("Digest = %q %d %t %v", sum, size, exists, err)
	}
	for _, missing := range []string{"absent", "sub/absent", "absent/x", "sub/a.txt/x"} {
		if sum, _, exists, err := ws.Digest(missing); err != nil || exists || sum != "" {
			t.Errorf("%s: Digest = %q %t %v, want missing", missing, sum, exists, err)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "escape", "link", "out/secret", "sub", "."} {
		sum, _, exists, err := ws.Digest(bad)
		if err == nil || exists || sum != "" || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), outside) {
			t.Errorf("%q: Digest = %q %t %v, want a safe error", bad, sum, exists, err)
		}
	}
}
