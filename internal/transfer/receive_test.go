package transfer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type testEntry struct {
	name, body string
	mode       fs.FileMode
}

func testTree(extra ...testEntry) []testEntry {
	return append([]testEntry{
		{topName + "/", "", fs.ModeDir | 0o755},
		{topName + "/dir/", "", fs.ModeDir | 0o755},
		{topName + "/dir/file", "content", 0o644},
	}, extra...)
}

func testZip(t *testing.T, entries []testEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if e.body == "" {
			continue
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testID(n int) string { return fmt.Sprintf("%032x", n) }

func testHandle(ctx context.Context, t *testing.T, r *Receiver, owner string, req request) error {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Handle(ctx, owner, raw)
	return err
}

func testCommit(id string, data []byte) request {
	sum := sha256.Sum256(data)
	return request{Action: actionCommit, Transfer: id, Size: int64(len(data)), Digest: hex.EncodeToString(sum[:])}
}

// testStage sends everything but the commit.
func testStage(t *testing.T, r *Receiver, owner, id, destination string, data []byte) {
	t.Helper()
	if err := testHandle(t.Context(), t, r, owner, request{Action: actionBegin, Transfer: id, Destination: destination}); err != nil {
		t.Fatal(err)
	}
	if err := testHandle(t.Context(), t, r, owner, request{Action: actionChunk, Transfer: id, Data: data}); err != nil {
		t.Fatal(err)
	}
}

func testReceive(t *testing.T, r *Receiver, data []byte) error {
	t.Helper()
	testStage(t, r, "mac", testID(1), "new", data)
	return testHandle(t.Context(), t, r, "mac", testCommit(testID(1), data))
}

func TestReceiverRefusesUnsafeArchive(t *testing.T) {
	file := func(name string) []testEntry { return testTree(testEntry{name, "x", 0o644}) }
	link := func(target string) []testEntry {
		return testTree(testEntry{topName + "/dir/link", target, fs.ModeSymlink | 0o777})
	}
	for name, entries := range map[string][]testEntry{
		"parent path":         file(topName + "/dir/../../../escaped"),
		"leading parent":      file("../escaped"),
		"absolute path":       file("/tmp/escaped"),
		"empty element":       file(topName + "//escaped"),
		"outside the top":     file("escaped"),
		"undeclared parent":   file(topName + "/missing/file"),
		"parent by case":      file(topName + "/DIR/file2"),
		"parent is a file":    file(topName + "/dir/file/below"),
		"duplicate":           file(topName + "/dir/file"),
		"duplicate directory": testTree(testEntry{topName + "/dir/", "", fs.ModeDir | 0o755}),
		"second top":          testTree(testEntry{topName, "x", 0o644}),
		"directory as file":   testTree(testEntry{topName + "/other", "", fs.ModeDir | 0o755}),
		"absolute link":       link("/etc/passwd"),
		"escaping link":       link("../../escaped"),
		"dangling link":       link("missing"),
		"empty link":          link(""),
		"long link":           link(strings.Repeat("a/../", 1000) + "file"),
		"top link":            {{topName, "/etc/passwd", fs.ModeSymlink | 0o777}},
		"write through link": testTree(
			testEntry{topName + "/link", "dir", fs.ModeSymlink | 0o777},
			testEntry{topName + "/link/file2", "x", 0o644}),
		"escape through links": testTree(
			testEntry{topName + "/dir/up", "..", fs.ModeSymlink | 0o777},
			testEntry{topName + "/out", "dir/up/..", fs.ModeSymlink | 0o777}),
		"device":     testTree(testEntry{topName + "/dir/dev", "", fs.ModeDevice | 0o644}),
		"named pipe": testTree(testEntry{topName + "/dir/pipe", "", fs.ModeNamedPipe | 0o644}),
		"setuid":     testTree(testEntry{topName + "/dir/tool", "x", fs.ModeSetuid | 0o755}),
		"empty":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			r, root := testReceiver(t)
			if err := testReceive(t, r, testZip(t, entries)); err == nil {
				t.Error("published")
			}
			testWantNames(t, root)
			testWantNames(t, filepath.Dir(root), filepath.Base(root))
		})
	}
	t.Run("not an archive", func(t *testing.T) {
		r, root := testReceiver(t)
		if err := testReceive(t, r, []byte("plain text")); err == nil {
			t.Error("published")
		}
		testWantNames(t, root)
	})
	t.Run("intact", func(t *testing.T) {
		r, root := testReceiver(t)
		if err := testReceive(t, r, testZip(t, testTree())); err != nil {
			t.Fatal(err)
		}
		testWantFile(t, filepath.Join(root, "new/dir/file"), []byte("content"), 0o600)
	})
}

func TestReceiverRefusesUnsafeDestination(t *testing.T) {
	r, root := testReceiver(t)
	outside := t.TempDir()
	testSymlink(t, outside, filepath.Join(root, "exit"))
	testWrite(t, filepath.Join(root, "file"), nil, 0o600)
	data := testZip(t, testTree())
	for i, destination := range []string{
		"", ".", "..", "../new", "/tmp/new", "a/../../new", "a/./new", "a//new", "new/", "nul\x00byte", "exit/new", "file/new",
	} {
		id := testID(i)
		err := testHandle(t.Context(), t, r, "mac", request{Action: actionBegin, Transfer: id, Destination: destination})
		if err == nil {
			err = testHandle(t.Context(), t, r, "mac", request{Action: actionChunk, Transfer: id, Data: data})
			if err != nil {
				t.Fatal(err)
			}
			err = testHandle(t.Context(), t, r, "mac", testCommit(id, data))
		}
		if err == nil {
			t.Errorf("%q accepted", destination)
		} else if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), outside) {
			t.Errorf("error discloses a local path: %v", err)
		}
	}
	testWantNames(t, outside)
	testWantNames(t, root, "exit", "file")
}

func TestReceiverBoundsContents(t *testing.T) {
	// A tiny archive may still expand far beyond its own size.
	data := testZip(t, testTree(testEntry{topName + "/big", strings.Repeat("0", 1<<20), 0o644}))
	size := int64(1<<20 + len("content"))
	for _, tc := range []struct {
		name   string
		limits limits
		ok     bool
	}{
		{"at the limit", limits{size, 4}, true},
		{"expands too far", limits{size - 1, 4}, false},
		{"too many entries", limits{size, 3}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, root := testReceiver(t)
			r.limits = tc.limits
			if err := testReceive(t, r, data); (err == nil) != tc.ok {
				t.Errorf("result: %v", err)
			}
			if !tc.ok {
				testWantNames(t, root)
			}
		})
	}
	t.Run("archive too large", func(t *testing.T) {
		r, root := testReceiver(t)
		r.limits.bytes = int64(len(data)) - 1
		if err := testHandle(t.Context(), t, r, "mac", request{Action: actionBegin, Transfer: testID(1), Destination: "new"}); err != nil {
			t.Fatal(err)
		}
		if err := testHandle(t.Context(), t, r, "mac", request{Action: actionChunk, Transfer: testID(1), Data: data}); err == nil {
			t.Error("stored more than the limit")
		}
		r.Disconnect("mac")
		testWantNames(t, root)
	})
}

func TestReceiverRefusesInvalidRequests(t *testing.T) {
	r, root := testReceiver(t)
	data := testZip(t, testTree())
	for _, raw := range []string{"", "null", "[]", "{", `{"action":"launch"}`, `{"action":"abort","extra":1}`, `{"action":"abort"} {}`} {
		if res, err := r.Handle(t.Context(), "mac", json.RawMessage(raw)); err == nil {
			t.Errorf("%q accepted: %s", raw, res)
		}
	}
	for _, id := range []string{"", "../x", strings.ToUpper(testID(0xab)), testID(1) + "00"} {
		if err := testHandle(t.Context(), t, r, "mac", request{Action: actionBegin, Transfer: id, Destination: "new"}); err == nil {
			t.Errorf("transfer ID %q accepted", id)
		}
	}
	if err := testHandle(t.Context(), t, r, "mac", request{Action: actionChunk, Transfer: testID(9), Data: data}); err == nil {
		t.Error("chunk of an unknown transfer accepted")
	}

	half := len(data) / 2
	testStage(t, r, "mac", testID(1), "new", data[:half])
	if err := testHandle(t.Context(), t, r, "mac", request{Action: actionBegin, Transfer: testID(1), Destination: "new"}); err == nil {
		t.Error("transfer ID used twice")
	}
	for name, req := range map[string]request{
		"empty":           {Offset: int64(half)},
		"repeated":        {Data: data[:half]},
		"gap":             {Offset: int64(half) + 1, Data: data[half+1:]},
		"negative offset": {Offset: -1, Data: data},
		"over 512 KiB":    {Offset: int64(half), Data: make([]byte, 512<<10+1)},
	} {
		req.Action, req.Transfer = actionChunk, testID(1)
		if err := testHandle(t.Context(), t, r, "mac", req); err == nil {
			t.Errorf("chunk accepted: %s", name)
		}
	}
	// Refused chunks do not disturb the transfer.
	if err := testHandle(t.Context(), t, r, "mac", request{Action: actionChunk, Transfer: testID(1), Offset: int64(half), Data: data[half:]}); err != nil {
		t.Fatal(err)
	}
	if err := testHandle(t.Context(), t, r, "mac", testCommit(testID(1), data)); err != nil {
		t.Fatal(err)
	}
	testWantNames(t, root, "new")
}

func TestReceiverRefusesUnverifiedContent(t *testing.T) {
	data := testZip(t, testTree())
	damaged := bytes.Clone(data)
	damaged[len(damaged)/2] ^= 1
	truncated := testCommit(testID(1), data)
	truncated.Size--
	for name, tc := range map[string]struct {
		sent   []byte
		commit request
	}{
		"damaged":    {damaged, testCommit(testID(1), data)},
		"incomplete": {data[:len(data)-1], testCommit(testID(1), data)},
		"wrong size": {data, truncated},
		"no digest":  {data, request{Action: actionCommit, Transfer: testID(1), Size: int64(len(data))}},
	} {
		t.Run(name, func(t *testing.T) {
			r, root := testReceiver(t)
			testStage(t, r, "mac", testID(1), "new", tc.sent)
			if err := testHandle(t.Context(), t, r, "mac", tc.commit); err == nil {
				t.Error("published")
			}
			testWantNames(t, root)
		})
	}
}

func TestReceiverSeparatesOwners(t *testing.T) {
	r, root := testReceiver(t)
	data := testZip(t, testTree())
	testStage(t, r, "mac", testID(1), "mac", data)
	testStage(t, r, "linux", testID(2), "linux", data)
	for _, req := range []request{
		{Action: actionChunk, Transfer: testID(1), Offset: int64(len(data)), Data: data},
		{Action: actionAbort, Transfer: testID(1)},
		testCommit(testID(1), data),
	} {
		if err := testHandle(t.Context(), t, r, "linux", req); err == nil {
			t.Errorf("another owner may %s", req.Action)
		}
	}
	r.Disconnect("linux")
	r.Disconnect("never connected")
	if left := testNames(t, root); len(left) != 1 {
		t.Errorf("disconnect left %q, want one staged transfer", left)
	}
	if err := testHandle(t.Context(), t, r, "linux", testCommit(testID(2), data)); err == nil {
		t.Error("transfer survived disconnect")
	}
	if err := testHandle(t.Context(), t, r, "mac", testCommit(testID(1), data)); err != nil {
		t.Fatal(err)
	}
	r.Disconnect("mac")
	testWantNames(t, root, "mac")
}

func TestReceiverBoundsPendingTransfers(t *testing.T) {
	r, root := testReceiver(t)
	begin := func(owner string, n int) error {
		return testHandle(t.Context(), t, r, owner, request{Action: actionBegin, Transfer: testID(n), Destination: "new"})
	}
	for n := range maxPending {
		if err := begin("mac", n); err != nil {
			t.Fatal(err)
		}
	}
	if err := begin("mac", maxPending); err == nil {
		t.Error("accepted unlimited pending transfers")
	}
	if err := begin("linux", 0); err != nil {
		t.Errorf("one owner blocks another: %v", err)
	}
	if err := testHandle(t.Context(), t, r, "mac", request{Action: actionAbort, Transfer: testID(0)}); err != nil {
		t.Fatal(err)
	}
	if err := begin("mac", maxPending); err != nil {
		t.Errorf("abort freed nothing: %v", err)
	}
	r.Disconnect("mac")
	r.Disconnect("linux")
	testWantNames(t, root)
}

func TestReceiverCommitCancelled(t *testing.T) {
	r, root := testReceiver(t)
	data := testZip(t, testTree())
	testStage(t, r, "mac", testID(1), "new", data)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := testHandle(ctx, t, r, "mac", testCommit(testID(1), data)); !errors.Is(err, context.Canceled) {
		t.Errorf("commit: %v", err)
	}
	testWantNames(t, root)
}

// Disconnect may arrive at any moment. Whatever wins, nothing half-done stays.
func TestReceiverDisconnectDuringTransfer(t *testing.T) {
	r, root := testReceiver(t)
	app, tool := testApp(t)
	for range 20 {
		started, done := make(chan struct{}), make(chan error, 1)
		var once sync.Once
		go func() {
			defer once.Do(func() { close(started) })
			done <- Send(t.Context(), app, "New.app", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
				res, err := r.Handle(ctx, "mac", raw)
				once.Do(func() { close(started) })
				return res, err
			})
		}()
		<-started
		r.Disconnect("mac")
		if err := <-done; err != nil {
			testWantNames(t, root)
			continue
		}
		testWantNames(t, root, "New.app")
		testWantFile(t, filepath.Join(root, "New.app/Contents/MacOS/demo"), tool, 0o700)
		if err := os.RemoveAll(filepath.Join(root, "New.app")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReceiverClosed(t *testing.T) {
	r, root := testReceiver(t)
	testStage(t, r, "mac", testID(1), "new", []byte("x"))
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	testWantNames(t, root)
	if err := testHandle(t.Context(), t, r, "mac", request{Action: actionBegin, Transfer: testID(2), Destination: "new"}); err == nil {
		t.Error("accepted a transfer after close")
	}
	testWantNames(t, root)
}

func TestNewReceiverRequiresAbsoluteDirectory(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	testWrite(t, file, nil, 0o600)
	t.Chdir(dir)
	if err := os.Mkdir("relative", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"", ".", "relative", file, filepath.Join(dir, "missing")} {
		if _, err := NewReceiver(root); err == nil {
			t.Errorf("accepted %q", root)
		}
	}
}

func TestReceiverPublishesWithWriterSlot(t *testing.T) {
	r, root := testReceiver(t)
	data := testZip(t, testTree())
	writer, err := localtools.OpenWritable(root)
	if err != nil {
		t.Fatal(err)
	}
	err = testReceive(t, r, data)
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, localtools.ErrBusy) || strings.Contains(err.Error(), root) {
		t.Errorf("published beside another writer: %v", err)
	}
	testWantNames(t, root)

	// Staging does not occupy the slot, and publishing gives it back.
	testStage(t, r, "mac", testID(2), "new", data)
	for _, step := range []string{"staged", "published"} {
		if writer, err = localtools.OpenWritable(root); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if err = writer.Close(); err != nil {
			t.Fatal(err)
		}
		if step == "staged" {
			if err = testHandle(t.Context(), t, r, "mac", testCommit(testID(2), data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	testWantNames(t, root, "new")
}

func TestReceiverRefusesReplacedRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := NewReceiver(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Rename(root, root+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testReceive(t, r, testZip(t, testTree())); err == nil {
		t.Error("published into a directory whose slot it does not hold")
	}
	testWantNames(t, root)
	testWantNames(t, root+".old")
}
