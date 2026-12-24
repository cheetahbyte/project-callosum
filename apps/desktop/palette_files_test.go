package main

import (
	"path/filepath"
	"testing"
)

func TestPaletteRevealsFileOnlyInCurrentProject(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.shows("New chat")
	var path string
	w.app.system.reveal = func(p string) { path = p }
	w.app.loadPaletteFiles()
	w.until("file results", func() bool { return len(w.app.paletteFiles("GREET")) > 0 })
	result := w.app.paletteFiles("GREET")[0]
	result.run()
	if path != filepath.Join(f.project, "greeting.txt") {
		t.Fatal(path)
	}
	path = ""
	w.app.project.Set(t.TempDir())
	result.run()
	if path != "" || len(w.app.paletteFiles("GREET")) != 0 {
		t.Fatal("stale result after switching project")
	}
}
