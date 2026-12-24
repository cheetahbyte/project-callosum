package review

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Paths lists project-relative filenames without reading file contents.
func Paths(ctx context.Context, dir string) ([]string, error) {
	g := runner{env: gitEnv()}
	out, err := g.run(ctx, dir, 4<<20, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ".")
	if err != nil {
		return nil, err
	}
	var paths []string
	for raw := range bytes.SplitSeq(out.data[:bytes.LastIndexByte(out.data, 0)+1], []byte{0}) {
		path := string(raw)
		if filepath.IsLocal(path) && utf8.Valid(raw) && !strings.HasSuffix(path, "/") {
			paths = append(paths, path)
		}
	}
	return slices.Compact(paths), nil
}
