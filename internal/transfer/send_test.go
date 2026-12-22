package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

type exchangeFunc = func(context.Context, json.RawMessage) (json.RawMessage, error)

func testReceiver(t *testing.T) (*Receiver, string) {
	t.Helper()
	root := t.TempDir()
	r, err := NewReceiver(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return r, root
}

func exchangeAs(r *Receiver, owner string) exchangeFunc {
	return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		return r.Handle(ctx, owner, raw)
	}
}

func testDecode(t *testing.T, raw json.RawMessage) request {
	t.Helper()
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Errorf("request: %v", err)
	}
	return req
}

func testWrite(t *testing.T, path string, data []byte, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func testSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func testNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func testWantNames(t *testing.T, dir string, want ...string) {
	t.Helper()
	got := testNames(t, dir)
	if len(got) != len(want) {
		t.Errorf("directory holds %q, want %q", got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("directory holds %q, want %q", got, want)
			return
		}
	}
}

func testWantFile(t *testing.T, path string, data []byte, mode fs.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // G304: a path in the test's own directory.
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("%s: %d bytes differ from the %d sent: %v", filepath.Base(path), len(got), len(data), err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != mode {
		t.Errorf("%s: mode %v, want %v (%v)", filepath.Base(path), info, mode, err)
	}
}

// testApp is larger than two chunks, does not compress, and has the symbolic
// links of a versioned macOS framework.
func testApp(t *testing.T) (app string, tool []byte) {
	t.Helper()
	app = filepath.Join(t.TempDir(), "Demo.app")
	tool = make([]byte, 1300<<10)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(tool)
	testWrite(t, filepath.Join(app, "Contents/MacOS/demo"), tool, 0o755)
	testWrite(t, filepath.Join(app, "Contents/Info.plist"), []byte("plist"), 0o644)
	testWrite(t, filepath.Join(app, "Contents/Icon\r"), nil, 0o644)
	framework := filepath.Join(app, "Contents/Frameworks/Kit.framework")
	testWrite(t, filepath.Join(framework, "Versions/A/Kit"), []byte("kit"), 0o755)
	testSymlink(t, "A", filepath.Join(framework, "Versions/Current"))
	testSymlink(t, "Versions/Current/Kit", filepath.Join(framework, "Kit"))
	if err := os.Mkdir(filepath.Join(app, "Contents/Empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	return app, tool
}

func TestSendDirectory(t *testing.T) {
	r, root := testReceiver(t)
	app, tool := testApp(t)
	chunks := 0
	err := Send(t.Context(), app, "builds/New.app", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		// Leave the 1 MiB transport frame room for its envelope.
		if len(raw) > 800<<10 {
			t.Errorf("request of %d bytes", len(raw))
		}
		if testDecode(t, raw).Action == actionChunk {
			chunks++
		}
		return r.Handle(ctx, "mac", raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if chunks < 3 {
		t.Errorf("sent %d chunks", chunks)
	}
	testWantNames(t, root, "builds")
	testWantNames(t, filepath.Join(root, "builds"), "New.app")
	got := filepath.Join(root, "builds/New.app")
	testWantNames(t, filepath.Join(got, "Contents"), "Empty", "Frameworks", "Icon\r", "Info.plist", "MacOS")
	testWantNames(t, filepath.Join(got, "Contents/Empty"))
	testWantFile(t, filepath.Join(got, "Contents/MacOS/demo"), tool, 0o700)
	testWantFile(t, filepath.Join(got, "Contents/Info.plist"), []byte("plist"), 0o600)
	testWantFile(t, filepath.Join(got, "Contents/Icon\r"), nil, 0o600)
	framework := filepath.Join(got, "Contents/Frameworks/Kit.framework")
	for link, want := range map[string]string{"Kit": "Versions/Current/Kit", "Versions/Current": "A"} {
		if target, err := os.Readlink(filepath.Join(framework, link)); err != nil || target != want {
			t.Errorf("link %s: %q %v", link, target, err)
		}
	}
	if info, err := os.Stat(filepath.Join(framework, "Kit")); err != nil || info.Size() != int64(len("kit")) {
		t.Errorf("through links: %v %v", info, err)
	}
}

func TestSendAppearsComplete(t *testing.T) {
	r, root := testReceiver(t)
	app, tool := testApp(t)
	stop, seen := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			if _, err := os.Lstat(filepath.Join(root, "New.app")); err == nil {
				info, err := os.Stat(filepath.Join(root, "New.app/Contents/MacOS/demo"))
				if err == nil && info.Size() != int64(len(tool)) {
					err = errors.New("partial content")
				}
				seen <- err
				return
			}
			select {
			case <-stop:
				seen <- errors.New("never appeared")
				return
			default:
			}
		}
	}()
	err := Send(t.Context(), app, "New.app", exchangeAs(r, "mac"))
	if err != nil {
		close(stop)
	}
	if seenErr := <-seen; err != nil || seenErr != nil {
		t.Errorf("send: %v, observer: %v", err, seenErr)
	}
}

func TestSendFile(t *testing.T) {
	r, root := testReceiver(t)
	dir := t.TempDir()
	script, empty := filepath.Join(dir, "run.sh"), filepath.Join(dir, "empty")
	testWrite(t, script, []byte("#!/bin/sh\n"), 0o755)
	testWrite(t, empty, nil, 0o644)
	if err := Send(t.Context(), script, "tool", exchangeAs(r, "mac")); err != nil {
		t.Fatal(err)
	}
	if err := Send(t.Context(), empty, "nothing", exchangeAs(r, "mac")); err != nil {
		t.Fatal(err)
	}
	testWantFile(t, filepath.Join(root, "tool"), []byte("#!/bin/sh\n"), 0o700)
	testWantFile(t, filepath.Join(root, "nothing"), nil, 0o600)
	testWantNames(t, root, "nothing", "tool")
}

func TestSendNeverReplacesDestination(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	testWrite(t, file, []byte("new"), 0o600)
	app, _ := testApp(t)
	occupy := map[string]func(t *testing.T, path string){
		"file":          func(t *testing.T, path string) { t.Helper(); testWrite(t, path, []byte("old"), 0o600) },
		"directory":     func(t *testing.T, path string) { t.Helper(); testWrite(t, filepath.Join(path, "kept"), nil, 0o600) },
		"dangling link": func(t *testing.T, path string) { t.Helper(); testSymlink(t, "missing", path) },
		"empty directory": func(t *testing.T, path string) {
			t.Helper()
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, occupyPath := range occupy {
		for kind, source := range map[string]string{"file": file, "app": app} {
			// The destination may also appear while the content is under way.
			for _, when := range []string{actionBegin, actionCommit} {
				t.Run(kind+" onto "+name+" at "+when, func(t *testing.T) {
					r, root := testReceiver(t)
					path := filepath.Join(root, "taken")
					var before fs.FileInfo
					chunks := 0
					err := Send(t.Context(), source, "taken", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
						action := testDecode(t, raw).Action
						if action == actionChunk {
							chunks++
						}
						if action == when {
							occupyPath(t, path)
							var err error
							if before, err = os.Lstat(path); err != nil {
								t.Fatal(err)
							}
						}
						return r.Handle(ctx, "mac", raw)
					})
					if err == nil {
						t.Error("reported success")
					}
					if when == actionBegin && chunks != 0 {
						t.Errorf("sent %d chunks to a taken destination", chunks)
					}
					after, err := os.Lstat(path)
					if err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
						t.Errorf("destination changed: %v %v", after, err)
					}
					testWantNames(t, root, "taken")
				})
			}
		}
	}
}

func TestSendRefusesUnsafeSource(t *testing.T) {
	link := func(target string) func(*testing.T, string) string {
		return func(t *testing.T, app string) string {
			t.Helper()
			testSymlink(t, target, filepath.Join(app, "Contents/link"))
			return app
		}
	}
	for name, prepare := range map[string]func(t *testing.T, app string) string{
		"absolute link":  link("/etc/passwd"),
		"escaping link":  link("../../outside"),
		"returning link": link("../../Demo.app/Contents/Info.plist"),
		"dangling link":  link("missing"),
		"looping link":   link("link"),
		"link to source": func(t *testing.T, app string) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), "Link.app")
			testSymlink(t, app, path)
			return path + "/"
		},
		"named pipe inside": func(t *testing.T, app string) string {
			t.Helper()
			if err := syscall.Mkfifo(filepath.Join(app, "Contents/pipe"), 0o600); err != nil {
				t.Fatal(err)
			}
			return app
		},
		"named pipe": func(t *testing.T, _ string) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), "pipe")
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"missing": func(_ *testing.T, app string) string { return filepath.Join(app, "missing") },
		"empty":   func(*testing.T, string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			app, _ := testApp(t)
			testWrite(t, filepath.Join(filepath.Dir(app), "outside"), nil, 0o600)
			err := Send(t.Context(), prepare(t, app), "new", func(context.Context, json.RawMessage) (json.RawMessage, error) {
				t.Error("contacted the receiver")
				return nil, errors.New("unexpected")
			})
			if err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestSendRefusesSourceChangedMeanwhile(t *testing.T) {
	r, root := testReceiver(t)
	source := filepath.Join(t.TempDir(), "log")
	testWrite(t, source, []byte("first"), 0o600)
	err := Send(t.Context(), source, "log", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		if testDecode(t, raw).Action == actionBegin {
			testWrite(t, source, []byte("first and more"), 0o600)
		}
		return r.Handle(ctx, "mac", raw)
	})
	if err == nil {
		t.Error("sent a file that changed underneath")
	}
	testWantNames(t, root)
}

func TestSendCleansUpWithoutRetrying(t *testing.T) {
	lost := errors.New("outcome unknown")
	for name, tc := range map[string]struct {
		failAt    string
		delivered bool // the receiver acted, but its reply was lost
		cancel    bool
		published bool
	}{
		"cancelled during a chunk": {failAt: actionChunk, cancel: true},
		"chunk not delivered":      {failAt: actionChunk},
		"chunk reply lost":         {failAt: actionChunk, delivered: true},
		"begin reply lost":         {failAt: actionBegin, delivered: true},
		"commit not delivered":     {failAt: actionCommit},
		"commit reply lost":        {failAt: actionCommit, delivered: true, published: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, root := testReceiver(t)
			app, _ := testApp(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sent := map[string]int{}
			want := lost
			if tc.cancel {
				want = context.Canceled
			}
			err := Send(ctx, app, "New.app", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
				req := testDecode(t, raw)
				sent[req.Action]++
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if req.Action != tc.failAt || (req.Action == actionChunk && req.Offset == 0) {
					return r.Handle(ctx, "mac", raw)
				}
				if tc.delivered {
					if _, err := r.Handle(ctx, "mac", raw); err != nil {
						t.Error(err)
					}
				}
				if tc.cancel {
					cancel()
				}
				return nil, want
			})
			if !errors.Is(err, want) {
				t.Errorf("error %v, want %v", err, want)
			}
			wantSent := map[string]int{actionBegin: 1, actionAbort: 1}
			switch tc.failAt {
			case actionChunk:
				wantSent[actionChunk] = 2
			case actionCommit:
				wantSent[actionChunk], wantSent[actionCommit] = sent[actionChunk], 1
			}
			for _, action := range []string{actionBegin, actionChunk, actionCommit, actionAbort} {
				if sent[action] != wantSent[action] {
					t.Errorf("sent %v, want %v", sent, wantSent)
					break
				}
			}
			if tc.published {
				testWantNames(t, root, "New.app")
			} else {
				testWantNames(t, root)
			}
		})
	}
}

func TestSendRejectsUnexpectedConfirmation(t *testing.T) {
	app, _ := testApp(t)
	for _, action := range []string{actionBegin, actionChunk, actionCommit} {
		for _, reply := range []string{"", "null", "{}", `{"transfer":"other"}`} {
			r, _ := testReceiver(t)
			err := Send(t.Context(), app, "New.app", func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
				if testDecode(t, raw).Action == action {
					return json.RawMessage(reply), nil
				}
				return r.Handle(ctx, "mac", raw)
			})
			if err == nil {
				t.Errorf("accepted %q as confirmation of %s", reply, action)
			}
		}
	}
}

func TestSendConcurrently(t *testing.T) {
	r, root := testReceiver(t)
	app, tool := testApp(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	owners := []string{"mac", "mac", "linux", "linux"}
	for i, owner := range owners {
		wg.Go(func() { errs[i] = Send(t.Context(), app, "same.app", exchangeAs(r, owner)) })
	}
	other := make([]error, 2)
	for i, name := range []string{"one.app", "two.app"} {
		wg.Go(func() { other[i] = Send(t.Context(), app, name, exchangeAs(r, "mac")) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d transfers claimed one destination: %v", won, errs)
	}
	if err := errors.Join(other...); err != nil {
		t.Error(err)
	}
	testWantNames(t, root, "one.app", "same.app", "two.app")
	for _, name := range testNames(t, root) {
		testWantFile(t, filepath.Join(root, name, "Contents/MacOS/demo"), tool, 0o700)
	}
}
