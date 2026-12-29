//go:build unix

package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const valid = `{"name":"notes","command":["/usr/bin/true","--stdio"]}`

// definitionAt writes content as a definition file outside the workspace
// and returns its path and the workspace.
func definitionAt(t *testing.T, content string) (path, workspace string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace = filepath.Join(base, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(base, "server.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, workspace
}

func refusal(t *testing.T, path, workspace string) string {
	t.Helper()
	_, err := LoadDefinition(path, workspace)
	var de *DefinitionError
	if !errors.As(err, &de) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	return de.Reason
}

func TestLoadDefinition(t *testing.T) {
	t.Setenv("CALLOSUM_TEST_PASSED", "passed-value")
	path, ws := definitionAt(t, `{"name":"notes","command":["/usr/bin/true","--stdio"],
		"cwd":"/tmp","env":{"MODE":"fast"},"pass_env":["CALLOSUM_TEST_PASSED"],"start_timeout_seconds":3,"call_timeout_seconds":120}`)
	def, err := LoadDefinition(path, ws)
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := []string{"CALLOSUM_TEST_PASSED=passed-value", "MODE=fast", "PATH=" + serverPATH}
	if def.Name != "notes" || !slices.Equal(def.Command, []string{"/usr/bin/true", "--stdio"}) ||
		def.Cwd != "/tmp" || !slices.Equal(def.Env, wantEnv) || def.StartTimeout != 3*time.Second || def.CallTimeout != 120*time.Second || len(def.SHA256) != 64 {
		t.Fatalf("definition = %+v", def)
	}
}

func TestLoadDefinitionDefaultsInheritNothing(t *testing.T) {
	t.Setenv("CALLOSUM_TEST_SECRET", "host-secret")
	path, ws := definitionAt(t, valid)
	def, err := LoadDefinition(path, ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(def.Env, []string{"PATH=" + serverPATH}) || def.Cwd != "" || def.StartTimeout != DefaultStartTimeout || def.CallTimeout != DefaultCallTimeout {
		t.Fatalf("definition = %+v", def)
	}
}

func TestLoadDefinitionRefusesInvalidContent(t *testing.T) {
	const marker = "private-value-91c2"
	for _, tc := range []struct{ name, content string }{
		{"not JSON", `name = "notes"`},
		{"unknown field", `{"name":"notes","command":["/usr/bin/true"],"auto_start":true}`},
		{"trailing data", valid + `{}`},
		{"no name", `{"command":["/usr/bin/true"]}`},
		{"bad name", `{"name":"No Spaces","command":["/usr/bin/true"]}`},
		{"no command", `{"name":"notes"}`},
		{"relative command", `{"name":"notes","command":["server"]}`},
		{"tools field", `{"name":"notes","command":["/usr/bin/true"],"tools":["a"]}`},
		{"empty tools field", `{"name":"notes","command":["/usr/bin/true"],"tools":[]}`},
		{"relative cwd", `{"name":"notes","command":["/usr/bin/true"],"cwd":"."}`},
		{"bad env name", `{"name":"notes","command":["/usr/bin/true"],"env":{"A=B":"` + marker + `"}}`},
		{"unset pass_env", `{"name":"notes","command":["/usr/bin/true"],"pass_env":["CALLOSUM_TEST_NOT_SET"]}`},
		{"env and pass_env", `{"name":"notes","command":["/usr/bin/true"],"env":{"PATH":"x"},"pass_env":["PATH"]}`},
		{"zero timeout", `{"name":"notes","command":["/usr/bin/true"],"call_timeout_seconds":0}`},
		{"long timeout", `{"name":"notes","command":["/usr/bin/true"],"call_timeout_seconds":121}`},
		{"long start", `{"name":"notes","command":["/usr/bin/true"],"start_timeout_seconds":61}`},
		{"oversize", `{"name":"notes","command":["/usr/bin/true"],"env":{"A":"` + strings.Repeat("x", MaxDefinitionBytes) + `"}}`},
		{"value in bad file", `{"name":"notes","command":["/usr/bin/true"],"env":{"MODE":"` + marker + `"},"extra":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, ws := definitionAt(t, tc.content)
			if reason := refusal(t, path, ws); reason == "" || strings.Contains(reason, marker) {
				t.Fatalf("reason = %q", reason)
			}
		})
	}
}

func TestLoadDefinitionRefusesFilesTheWorkspaceControls(t *testing.T) {
	path, ws := definitionAt(t, valid)
	inside := filepath.Join(ws, "mcp.json")
	if err := os.WriteFile(inside, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := refusal(t, inside, ws); !strings.Contains(reason, "inside the workspace") {
		t.Fatalf("reason = %q", reason)
	}
	// Case-insensitive filesystems may resolve a differently spelled path
	// to the same directory without a symlink.
	alias := filepath.Join(filepath.Dir(ws), "WORKSPACE", "mcp.json")
	if _, err := os.Stat(alias); err == nil {
		if reason := refusal(t, alias, ws); !strings.Contains(reason, "inside the workspace") {
			t.Fatalf("case alias reason = %q", reason)
		}
	}
	// So is a relative path, also from a symlinked spelling of the workspace.
	spelled := filepath.Join(filepath.Dir(path), "spelled")
	if err := os.Symlink(ws, spelled); err != nil {
		t.Fatal(err)
	}
	t.Chdir(spelled)
	if reason := refusal(t, "mcp.json", ws); !strings.Contains(reason, "inside the workspace") {
		t.Fatalf("relative reason = %q", reason)
	}
	// A link outside the workspace to a file inside it is still inside.
	link := filepath.Join(filepath.Dir(path), "link.json")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	if reason := refusal(t, link, ws); !strings.Contains(reason, "inside the workspace") {
		t.Fatalf("link reason = %q", reason)
	}
}

func TestLoadDefinitionRefusesFilesOthersCanWrite(t *testing.T) {
	path, ws := definitionAt(t, valid)
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := DefinitionForUpload(path); err == nil {
			t.Fatalf("accepted writable upload with mode %o", mode)
		}
		if reason := refusal(t, path, ws); !strings.Contains(reason, "writable") {
			t.Fatalf("mode %o: reason = %q", mode, reason)
		}
	}
}

func TestLoadDefinitionRefusesMissingAndSpecialFiles(t *testing.T) {
	path, ws := definitionAt(t, valid)
	dir := filepath.Dir(path)
	if reason := refusal(t, filepath.Join(dir, "absent.json"), ws); !strings.Contains(reason, "cannot be found") {
		t.Fatalf("reason = %q", reason)
	}
	if reason := refusal(t, dir, ws); !strings.Contains(reason, "regular") {
		t.Fatalf("directory reason = %q", reason)
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := LoadDefinition(fifo, ws)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "regular") {
			t.Fatalf("fifo err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("loading a FIFO blocked")
	}
}

func TestDefinitionForUploadChecksFileWithoutReadingHostEnvironment(t *testing.T) {
	const hosted = `{"name":"notes","command":["/usr/bin/notes"],"pass_env":["CALLOSUM_TEST_HOST_ONLY"]}`
	path, _ := definitionAt(t, hosted)
	raw, err := DefinitionForUpload(path)
	if err != nil || string(raw) != hosted {
		t.Fatalf("definition: %v", err)
	}
	bad, _ := definitionAt(t, `{"name":"notes","command":["/usr/bin/notes"],"extra":"other-file-private"}`)
	if _, err = DefinitionForUpload(bad); err == nil || strings.Contains(err.Error(), "other-file-private") {
		t.Fatalf("invalid definition: %v", err)
	}
}
