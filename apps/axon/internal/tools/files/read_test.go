package files

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func BenchmarkRead(b *testing.B) {
	for _, tc := range []struct {
		name  string
		lines int
		args  string
	}{
		{"small", 40, ""},
		{"slice", 50000, `,"offset":500,"limit":100`},
		{"truncated", 50000, ""},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "file.go")
			if err := os.WriteFile(path, []byte(strings.Repeat("func example() { println(123) }\n", tc.lines)), 0600); err != nil {
				b.Fatal(err)
			}
			raw := json.RawMessage(fmt.Sprintf(`{"path":%q%s}`, path, tc.args))
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if r := (readTool{}).Run(ctx, core.ToolEnv{}, raw); r.IsError {
					b.Fatal(r)
				}
			}
		})
	}
}

func TestReadText(t *testing.T) {
	long := strings.Repeat("x", 65535)
	rows := strings.Repeat("a\n", 2000)
	for _, tc := range []struct {
		name, input   string
		offset, limit int
		want          string
	}{
		{"empty file", "", 1, -1, ""},
		{"offset after split CRLF", long + "\r\nnext\r\nlast", 2, -1, "next\nlast"},
		{"count unterminated tail", "a\nb\n" + long + "x", 1, 1, "a\n\n[2 more lines in file. Use offset=2 to continue.]"},
		{"zero limit", "a\n", 1, 0, "\n\n[1 more lines in file. Use offset=1 to continue.]"},
		{"oversized first line", strings.Repeat("x", 131072), 1, -1, "[Line 1 is 128.0KB, exceeds 50.0KB limit. Use bash: sed -n '1p' file | head -c 51200]"},
		{"byte limit", "skip\na\n" + long + "\nb", 2, -1, "a\n\n[Showing lines 2-2 of 4 (50.0KB limit). Use offset=3 to continue.]"},
		{"line limit", rows + "b\nc", 1, -1, rows + "\n[Showing lines 1-2000 of 2002. Use offset=2001 to continue.]"},
		{"trailing blank at line limit", rows + "\n", 1, -1, rows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := readBuffers.New().(*readBuffer)
			b.args = readArgs{Path: "file", Offset: float64(tc.offset)}
			if tc.limit >= 0 {
				limit := float64(tc.limit)
				b.args.Limit = &limit
			}
			got := b.text(t.Context(), strings.NewReader(tc.input))
			if got.IsError || got.Blocks[0].Text != tc.want {
				t.Fatalf("got %.160q, want %.160q", got.Blocks[0].Text, tc.want)
			}
		})
	}
}

func TestWritePreservesPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Set the initial mode independently of the process umask.
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"path": path, "content": "#!/bin/sh\necho new\n"})
	res := (writeTool{}).Run(t.Context(), core.ToolEnv{Cwd: dir}, raw)
	if res.IsError {
		t.Fatalf("write failed: %v", res)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("perm = %o, want 755", got)
	}
}

func TestGrepOutputModesAndCwdRelativePaths(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.go"), []byte("needle\nother\nneedle\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.go"), []byte("needle\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := core.ToolEnv{Cwd: dir}

	// Content mode returns cwd-relative path even when searching a subdirectory.
	res := (grepTool{}).Run(t.Context(), env, json.RawMessage(`{"pattern":"needle","path":"pkg/sub"}`))
	if res.IsError || !strings.Contains(res.Blocks[0].Text, "pkg/sub/a.go:1: needle") {
		t.Fatalf("content grep = %v", res)
	}

	// files_with_matches returns unique cwd-relative paths.
	res = (grepTool{}).Run(t.Context(), env, json.RawMessage(`{"pattern":"needle","path":"pkg/sub","output_mode":"files_with_matches"}`))
	if res.IsError || !strings.Contains(res.Blocks[0].Text, "pkg/sub/a.go") || !strings.Contains(res.Blocks[0].Text, "pkg/sub/b.go") {
		t.Fatalf("files_with_matches = %v", res)
	}
	if strings.Count(res.Blocks[0].Text, "pkg/sub/a.go") != 1 {
		t.Fatalf("expected unique path for a.go, got %q", res.Blocks[0].Text)
	}

	// count mode returns per-file counts.
	res = (grepTool{}).Run(t.Context(), env, json.RawMessage(`{"pattern":"needle","path":"pkg/sub","output_mode":"count"}`))
	if res.IsError || !strings.Contains(res.Blocks[0].Text, "pkg/sub/a.go: 2") || !strings.Contains(res.Blocks[0].Text, "pkg/sub/b.go: 1") {
		t.Fatalf("count grep = %v", res)
	}
}
