package desktop_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

func evidencePNG(fill byte, size int) []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{fill}, size)...)
}

func TestEvidenceIsReadBackOnlyForItsRun(t *testing.T) {
	data := t.TempDir()
	first, second := evidencePNG(1, 10), evidencePNG(2, 20)
	for _, s := range []struct {
		run, op string
		png     []byte
	}{{"run-a", "op-z", first}, {"run-a", "op-b", second}, {"run-b", "op-c", first}} {
		if err := desktop.SaveEvidence(data, s.run, s.op, s.png); err != nil {
			t.Fatal(err)
		}
	}
	view, err := desktop.ListEvidence(data, "run-a")
	if err != nil || view.Version != 1 || view.RunID != "run-a" || len(view.Screenshots) != 2 {
		t.Fatalf("list = %+v, %v", view, err)
	}
	sizes := map[string]int64{}
	for _, s := range view.Screenshots {
		sizes[s.OperationID] = s.Size
		if s.CapturedAt.IsZero() {
			t.Errorf("%s has no time", s.OperationID)
		}
	}
	if sizes["op-z"] != int64(len(first)) || sizes["op-b"] != int64(len(second)) {
		t.Errorf("sizes = %v", sizes)
	}
	if got, readErr := desktop.ReadEvidence(data, "run-a", "op-b"); readErr != nil || !bytes.Equal(got, second) {
		t.Errorf("read = %d bytes, %v", len(got), readErr)
	}
	for _, id := range [][2]string{{"run-b", "op-b"}, {"run-a", "op-c"}, {"run", "op-b"}, {"run-a", "op"}, {"../run-a", "op-b"}, {"run-a", "../run-b/op-c"}, {"", "op-b"}, {".", "op-b"}} {
		if got, readErr := desktop.ReadEvidence(data, id[0], id[1]); !errors.Is(readErr, desktop.ErrNoEvidence) || got != nil {
			t.Errorf("read %q = %d bytes, %v", id, len(got), readErr)
		}
	}
	view, err = desktop.ListEvidence(data, "run-c")
	if err != nil || view.Screenshots == nil || len(view.Screenshots) != 0 {
		t.Errorf("run without evidence = %+v, %v", view, err)
	}
}

func TestEvidenceIsPrivateAndNeverReplaced(t *testing.T) {
	data := t.TempDir()
	png := evidencePNG(1, 10)
	if err := desktop.SaveEvidence(data, "run", "op", png); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SaveEvidence(data, "run", "op", evidencePNG(2, 10)); err == nil {
		t.Error("evidence was replaced")
	}
	if got, err := desktop.ReadEvidence(data, "run", "op"); err != nil || !bytes.Equal(got, png) {
		t.Errorf("read = %q, %v", got, err)
	}
	files := 0
	err := filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == data {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is %v", path, info.Mode())
		}
		if !d.IsDir() {
			files++
		}
		return nil
	})
	if err != nil || files != 1 {
		t.Errorf("%d files, %v", files, err)
	}
}

func TestEvidenceRefusesUnsafeInput(t *testing.T) {
	data := t.TempDir()
	png := evidencePNG(1, 10)
	for name, s := range map[string]struct {
		run, op string
		png     []byte
	}{
		"run path":   {"../run", "op", png},
		"no run":     {"", "op", png},
		"dot run":    {"..", "op", png},
		"operation":  {"run", "a/b", png},
		"long":       {"run", strings.Repeat("a", 200), png},
		"no PNG":     {"run", "op", []byte("text")},
		"empty":      {"run", "op", nil},
		"over limit": {"run", "op", evidencePNG(1, desktop.MaxScreenshot)},
	} {
		if err := desktop.SaveEvidence(data, s.run, s.op, s.png); err == nil || strings.Contains(err.Error(), data) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if err := desktop.SaveEvidence("relative", "run", "op", png); err == nil {
		t.Error("a relative data directory was accepted")
	}
	if left, err := os.ReadDir(data); err != nil || len(left) != 0 {
		t.Errorf("refused evidence left %v, %v", left, err)
	}
}

func TestEvidenceFollowsNoLinks(t *testing.T) {
	data, other := t.TempDir(), t.TempDir()
	png := evidencePNG(1, 10)
	if err := desktop.SaveEvidence(data, "run", "op", png); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(other, "secret.png")
	if err := os.WriteFile(outside, png, 0o600); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			stored = path
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(stored), os.Symlink(outside, stored)); err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.ReadEvidence(data, "run", "op"); !errors.Is(err, desktop.ErrNoEvidence) {
		t.Errorf("linked file = %v", err)
	}
	if view, err := desktop.ListEvidence(data, "run"); err != nil || len(view.Screenshots) != 0 {
		t.Errorf("linked file listed: %+v, %v", view, err)
	}
	runs := filepath.Dir(filepath.Dir(stored))
	if err := os.Symlink(filepath.Join(runs, "run"), filepath.Join(runs, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SaveEvidence(data, "linked", "op2", png); err == nil {
		t.Error("evidence was saved through a linked run directory")
	}
	if _, err := desktop.ReadEvidence(data, "linked", "op2"); !errors.Is(err, desktop.ErrNoEvidence) {
		t.Errorf("linked run = %v", err)
	}
}
