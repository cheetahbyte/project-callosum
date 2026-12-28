package attachment_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

func TestNewItemDescribesItsContent(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), 1, 2, 3)
	for _, c := range []struct {
		name, wantName, wantMIME string
		data                     []byte
	}{
		{"shot.txt", "shot.txt", "image/png", png},
		{"../../etc/notes.txt", ".._.._etc_notes.txt", "text/plain", []byte("hi")},
		{"..", "file", "text/plain", []byte("hi")},
	} {
		item, err := attachment.NewItem(c.name, c.data)
		if err != nil {
			t.Fatal(err)
		}
		if item.Name != c.wantName || item.MIME != c.wantMIME || item.Size != int64(len(c.data)) || !bytes.Equal(item.Data(), c.data) {
			t.Errorf("NewItem(%q) = %+v", c.name, item.File)
		}
	}
}

func TestNewItemEnforcesTheSizeLimits(t *testing.T) {
	if _, err := attachment.NewItem("full.bin", make([]byte, attachment.MaxBytes)); err != nil {
		t.Errorf("largest file = %v", err)
	}
	for name, data := range map[string][]byte{"empty.bin": nil, "large.bin": make([]byte, attachment.MaxBytes+1)} {
		_, err := attachment.NewItem(name, data)
		if e, ok := errors.AsType[*attachment.Error](err); !ok || e.Name != name {
			t.Errorf("%s = %v, want an attachment error", name, err)
		}
	}
}

func TestSameContentCanBeSavedAtOnce(t *testing.T) {
	dir := t.TempDir()
	item, err := attachment.NewItem("report.txt", []byte(strings.Repeat("x", 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := attachment.Save(dir, []attachment.Item{item}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if data, err := attachment.ReadSaved(dir, item.File); err != nil || !bytes.Equal(data, item.Data()) {
		t.Errorf("saved %d bytes, %v", len(data), err)
	}
	if left, err := os.ReadDir(filepath.Dir(item.Path(dir))); err != nil || len(left) != 1 {
		t.Errorf("left %v, %v; want only the file", left, err)
	}
}
