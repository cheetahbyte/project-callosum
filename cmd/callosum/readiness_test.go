package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadReadinessJSON(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(t.TempDir(), "not-created")
	env := []string{"CALLOSUM_HOME=" + home}
	check := func(env []string, want string) {
		t.Helper()
		out, diag, code := runChild(t, dir, env, "read", "readiness")
		if code != 0 || out != want+"\n" || diag != "" {
			t.Errorf("status %d stdout %q stderr %q, want %s", code, out, diag, want)
		}
	}
	check(env, `{"version":1,"configured":false,"missing":["SOMA_URL","SOMA_TOKEN","SOMA_UPSTREAM","SOMA_MODEL"],"model":"","upstream":""}`)
	env = append(env, "SOMA_URL=https://synthetic.invalid", "SOMA_TOKEN=synthetic-secret", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=fixture-model")
	check(env, `{"version":1,"configured":true,"missing":[],"model":"fixture-model","upstream":"fixture"}`)
	if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("readiness touched the data directory: %v", err)
	}

	project := filepath.Join(dir, ".callosum")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "config.toml"), []byte(`synthetic-sensitive-key = "synthetic-sensitive-value"`), 0o600); err != nil {
		t.Fatal(err)
	}
	check(env, `{"version":1,"configured":false,"missing":[],"model":"","upstream":""}`)
}

func TestReadReadinessUsage(t *testing.T) {
	dir := t.TempDir()
	if out, diag, code := runChild(t, dir, nil, "read", "--help"); code != 0 || !strings.Contains(out, "callosum read readiness") || diag != "" {
		t.Errorf("help: status %d, readiness missing from help: %t, stderr %q", code, !strings.Contains(out, "callosum read readiness"), diag)
	}
	for _, args := range [][]string{{"read", "readiness", "extra"}, {"--model", "model", "read", "readiness"}} {
		if out, diag, code := runChild(t, dir, nil, args...); code != 2 || out != "" || !strings.Contains(diag, "callosum read readiness") {
			t.Errorf("%v: status %d stdout %q, want usage error with readiness in help", args, code, out)
		}
	}
}
