package check

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Snapshot holds the paths git status reports as changed or untracked,
// relative to the repository top Repo.
type Snapshot struct {
	Repo  string
	Files map[string]FileState
}

// FileState records a file's size, modification time, and Git status.
type FileState struct {
	Size   int64
	Mod    time.Time
	Status string
}

// TakeSnapshot is false outside a git repository or when git fails.
func TakeSnapshot(ctx context.Context, dir string) (Snapshot, bool) {
	top, ok := repoTop(ctx, dir)
	if !ok {
		return Snapshot{}, false
	}
	out, err := gitOutput(ctx, top, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Snapshot{}, false
	}
	snap := Snapshot{Repo: top, Files: map[string]FileState{}}
	entries := splitZ(out)
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		x, y, rel := e[0], e[1], e[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			// The source path of a rename or copy follows as its own entry.
			i++
		}
		if x == '!' {
			continue
		}
		state := FileState{Status: e[:2], Size: -1}
		if info, err := os.Lstat(filepath.Join(top, rel)); err == nil {
			state.Size, state.Mod = info.Size(), info.ModTime()
		}
		snap.Files[rel] = state
	}
	return snap, true
}

// Changed lists the paths added, removed, or with a different state between
// two snapshots, sorted.
func Changed(before, after Snapshot) []string {
	var paths []string
	for rel, a := range after.Files {
		b, ok := before.Files[rel]
		if !ok || b.Size != a.Size || b.Status != a.Status || !b.Mod.Equal(a.Mod) {
			paths = append(paths, rel)
		}
	}
	for rel := range before.Files {
		if _, ok := after.Files[rel]; !ok {
			paths = append(paths, rel)
		}
	}
	sort.Strings(paths)
	return paths
}
