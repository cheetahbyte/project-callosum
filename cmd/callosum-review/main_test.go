package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestPrintsReportJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "main")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "a file.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--cwd", dir, "--untracked"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if keys := sortedKeys(raw); !reflect.DeepEqual(keys, []string{"branch", "files", "head", "root"}) {
		t.Fatalf("keys = %v", keys)
	}
	if raw["root"] != dir || raw["head"] != "" || raw["branch"] != "main" {
		t.Fatalf("report = %v", raw)
	}
	files, ok := raw["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatalf("files = %v", raw["files"])
	}
	f, ok := files[0].(map[string]any)
	if !ok {
		t.Fatalf("file = %v", files[0])
	}
	if keys := sortedKeys(f); !reflect.DeepEqual(keys, []string{"diff", "path", "status", "truncated"}) {
		t.Fatalf("file keys = %v", keys)
	}
	if f["path"] != "a file.txt" || f["status"] != "??" || f["truncated"] != false || f["diff"] == "" {
		t.Fatalf("file = %v", f)
	}
}

func TestFailuresUseExitCodesAndStderr(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := map[string]struct {
		args []string
		code int
	}{
		"missing cwd":    {nil, 2},
		"extra argument": {[]string{"--cwd", ".", "x"}, 2},
		"not a repo":     {[]string{"--cwd", t.TempDir()}, 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), tc.args, &stdout, &stderr); code != tc.code {
				t.Fatalf("exit %d, want %d", code, tc.code)
			}
			if stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
