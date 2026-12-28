package computer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

func fileTestServe(t *testing.T, dir string, beforeCall func(context.Context)) (*fakeRuntime, *fakeRuntimeConn) {
	t.Helper()
	r := fakeRuntimeStart(t)
	state := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: state, Native: true, Workspaces: map[string]string{"proj": dir}, beforeCall: beforeCall})
	c, hello := r.welcome(t)
	if !slices.Contains(hello.Capabilities, Capability{Name: CapFile, Workspace: "proj", ReadOnly: true}) {
		t.Fatalf("file capability not advertised: %+v", hello.Capabilities)
	}
	return r, c
}

func fileTestArgs(t *testing.T, req FileRequest) string {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func fileTestChunk(t *testing.T, c *fakeRuntimeConn, id string, req FileRequest) FileChunk {
	t.Helper()
	out := c.do(t, id, CapFile, "proj", fileTestArgs(t, req))
	var chunk FileChunk
	if out.Status != StatusOK || json.Unmarshal(out.Result, &chunk) != nil {
		t.Fatalf("chunk at %d: status %q, error %q", req.Offset, out.Status, out.Error)
	}
	return chunk
}

func fileTestWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFileOnlyOfferedByNativeAgents(t *testing.T) {
	_, c := agentTestServe(t, agentTestWorkspace(t), nil)
	out := c.do(t, "op", CapFile, "proj", `{"path":"notes.txt"}`)
	if out.Status != StatusFailed || out.Error != agentErrCapability || out.Result != nil {
		t.Errorf("legacy agent served a file: %+v", out)
	}
}

func TestFileChunksReassembleBinaryContent(t *testing.T) {
	dir := t.TempDir()
	want := bytes.Repeat([]byte{0, 0xff, 0x89, '\n', 7}, FileChunkBytes/4)
	fileTestWrite(t, filepath.Join(dir, "out.bin"), want)
	if err := os.Symlink("out.bin", filepath.Join(dir, "latest")); err != nil {
		t.Fatal(err)
	}
	_, c := fileTestServe(t, dir, nil)
	first := fileTestChunk(t, c, "first", FileRequest{Path: "latest"})
	sum := sha256.Sum256(want)
	if first.Size != int64(len(want)) || first.SHA256 != hex.EncodeToString(sum[:]) || len(first.Data) != FileChunkBytes {
		t.Fatalf("first chunk: size %d, digest %q, %d bytes", first.Size, first.SHA256, len(first.Data))
	}
	rest := fileTestChunk(t, c, "second", FileRequest{Path: "latest", Offset: FileChunkBytes, Source: first.Source})
	if rest.Source != first.Source || rest.Offset != FileChunkBytes || !bytes.Equal(append(first.Data, rest.Data...), want) {
		t.Error("chunks do not reassemble the file")
	}
}

func TestFileRefusesUnsafePaths(t *testing.T) {
	outside, dir := agentTestWorkspace(t), agentTestWorkspace(t)
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	fileTestWrite(t, filepath.Join(dir, "empty"), nil)
	fileTestWrite(t, filepath.Join(dir, "huge"), nil)
	if err := os.Truncate(filepath.Join(dir, "huge"), attachment.MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	_, c := fileTestServe(t, dir, nil)
	for name, path := range map[string]string{
		"blank": "", "root": ".", "directory": "sub", "parent": "../notes.txt", "inner parent": "sub/../notes.txt",
		"absolute": filepath.Join(outside, "notes.txt"), "own absolute": filepath.Join(dir, "notes.txt"),
		"escaping link": "link/notes.txt", "missing": "absent", "nul": "notes.txt\x00", "empty": "empty", "too large": "huge",
	} {
		out := c.do(t, name, CapFile, "proj", fileTestArgs(t, FileRequest{Path: path}))
		if out.Status != StatusFailed || out.Error == "" || out.Result != nil {
			t.Errorf("%s: %+v", name, out)
		}
		if strings.Contains(out.Error, outside) || strings.Contains(out.Error, dir) {
			t.Errorf("%s: error discloses a host path: %s", name, out.Error)
		}
	}
	if out := c.do(t, "other", CapFile, "other", `{"path":"notes.txt"}`); out.Status != StatusFailed || out.Result != nil {
		t.Errorf("unexposed workspace: %+v", out)
	}
}

func TestFileRefusesPrivateState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{"private", "workspaces/project"} {
		if err := os.MkdirAll(filepath.Join(home, ".callosum", dir), 0o700); err != nil {
			t.Fatal(err)
		}
		fileTestWrite(t, filepath.Join(home, ".callosum", dir, "data"), []byte("content"))
	}
	if err := os.Symlink(".callosum/private/data", filepath.Join(home, "alias")); err != nil {
		t.Fatal(err)
	}
	r := fakeRuntimeStart(t)
	state := agentTestPair(t, r)
	agentTestRun(t, AgentConfig{StateDir: state, Native: true, Workspaces: map[string]string{"proj": home, "state": state}})
	c, _ := r.welcome(t)
	for _, path := range []string{".callosum/private/data", "alias"} {
		if out := c.do(t, path, CapFile, "proj", fileTestArgs(t, FileRequest{Path: path})); out.Status != StatusFailed || out.Result != nil {
			t.Errorf("%s was served", path)
		}
	}
	if out := c.do(t, "key", CapFile, "state", fileTestArgs(t, FileRequest{Path: keyFile})); out.Status != StatusFailed || out.Result != nil {
		t.Error("the pairing key was served")
	}
	got := fileTestChunk(t, c, "worktree", FileRequest{Path: ".callosum/workspaces/project/data"})
	if string(got.Data) != "content" {
		t.Errorf("managed worktree content = %q", got.Data)
	}
}

func TestFileRefusesAnotherSource(t *testing.T) {
	dir := t.TempDir()
	content := bytes.Repeat([]byte("a"), FileChunkBytes+10)
	fileTestWrite(t, filepath.Join(dir, "a"), content)
	fileTestWrite(t, filepath.Join(dir, "b"), content)
	r, c := fileTestServe(t, dir, nil)
	first := fileTestChunk(t, c, "first", FileRequest{Path: "a"})
	next := FileRequest{Path: "a", Offset: FileChunkBytes, Source: first.Source}
	refused := func(name string, req FileRequest) {
		t.Helper()
		if out := c.do(t, name, CapFile, "proj", fileTestArgs(t, req)); out.Status != StatusFailed || out.Result != nil {
			t.Errorf("%s accepted", name)
		}
	}
	refused("no source", FileRequest{Path: "a", Offset: FileChunkBytes})
	refused("other path", FileRequest{Path: "b", Offset: FileChunkBytes, Source: first.Source})
	refused("negative offset", FileRequest{Path: "a", Offset: -1, Source: first.Source})
	refused("offset past the end", FileRequest{Path: "a", Offset: first.Size, Source: first.Source})

	_ = c.Close()
	c, _ = r.welcome(t)
	refused("source of an earlier connection", next)

	next.Source = fileTestChunk(t, c, "again", FileRequest{Path: "a"}).Source
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a"), later, later); err != nil {
		t.Fatal(err)
	}
	refused("changed file", next)
}

func TestFileReadCancelled(t *testing.T) {
	started := make(chan struct{})
	_, c := fileTestServe(t, agentTestWorkspace(t), func(ctx context.Context) {
		close(started)
		<-ctx.Done()
	})
	c.write(t, Frame{Type: TypeOp, ID: "op", Capability: CapFile, Workspace: "proj", Args: json.RawMessage(`{"path":"notes.txt"}`)})
	<-started
	c.write(t, Frame{Type: TypeCancel, ID: "op"})
	if out := c.outcome(t, "op"); out.Status != StatusCancelled || out.Result != nil {
		t.Errorf("cancelled read: %+v", out)
	}
}
