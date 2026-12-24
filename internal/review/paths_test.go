package review

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestPathsStaysInSelectedFolderAndExcludesIgnoredFiles(t *testing.T) {
	root := newRepo(t)
	write(t, root, "outside.txt", "not here")
	write(t, root, "project/.gitignore", "cache/\n")
	write(t, root, "project/code.go", "package main")
	git(t, root, "add", ".")
	write(t, root, "project/cache/private.txt", "ignored")
	write(t, root, "project/test file.go", "package main")
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), ".git"))
	paths, err := Paths(t.Context(), filepath.Join(root, "project"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{".gitignore", "code.go", "test file.go"}) {
		t.Fatal(paths)
	}
}
