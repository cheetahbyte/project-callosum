// Package session manages persistent session logs and conversation history.
package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestRecallLegacyCollapsedResult(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, assistantCalls("call"))
	f, err := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.NewEncoder(f).Encode(toolResult("call", "original")); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	l = reopen(t, l)
	handle := l.EntryID(1)
	appendAll(t, l, Entry{Kind: KindCollapse, Handles: []string{handle}})
	l = reopen(t, l)
	if !l.Collapsed(1) {
		t.Fatal("not collapsed")
	}
	m, ok, err := l.Recall(handle)
	if err != nil || !ok || m.Text() != "original" {
		t.Fatal(m, ok, err)
	}
}

// A directory inside the storage root may be one a failed writer created, so
// its sync failure makes both the commit and a later reopen fail.
func TestBarrierFailureWithinRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := Create(root, "/work", "")
	sessions := filepath.Join(root, "sessions")
	failed := errors.New("sessions barrier failed")
	calls := 0
	failParent := func(f *os.File) error {
		if filepath.Clean(f.Name()) == sessions {
			calls++
			return failed
		}
		return f.Sync()
	}
	l.syncFile = failParent
	r, _, err := l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	if id, _, err := r.Commit(userEntry("maybe")); id != "" || !errors.Is(err, failed) {
		t.Fatalf("commit: %q, %v", id, err)
	}
	if _, _, err = l.ReserveSubmission("key"); !errors.Is(err, failed) {
		t.Fatal("uncertain handle", err)
	}
	if _, err = openWithSync(l.Path(), failParent); !errors.Is(err, failed) || calls != 2 {
		t.Fatalf("reopen skipped failed barrier: %d, %v", calls, err)
	}
	l = reopen(t, l)
	r, id, err := l.ReserveSubmission("key")
	if r != nil || id != l.EntryID(0) || id == "" || len(l.Messages()) != 1 || err != nil {
		t.Fatal(id, err)
	}
}

// The barrier ends at the storage root: the root's own entry is the
// provisioner's, and directories above it may refuse a sync or an open.
func TestBarrierStopsAtRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := Create(root, "/work", "")
	syncedRoot := false
	sync := func(f *os.File) error {
		name := filepath.Clean(f.Name())
		if rel, err := filepath.Rel(root, name); err != nil || !filepath.IsLocal(rel) && rel != "." {
			t.Errorf("synced %s above the root", name)
			return errors.New("above root")
		}
		syncedRoot = syncedRoot || name == root
		return f.Sync()
	}
	l.syncFile = sync
	r, _, err := l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Commit(userEntry("x")); err != nil || !syncedRoot {
		t.Fatal(syncedRoot, err)
	}
	syncedRoot = false
	if _, err := openWithSync(l.Path(), sync); err != nil || !syncedRoot {
		t.Fatal(syncedRoot, err)
	}
}

// A storage root whose ancestors cannot be opened still takes submissions.
func TestBarrierUnderUnreadableAncestor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	locked := t.TempDir()
	root := filepath.Join(locked, "root")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	t.Setenv("AXON_HOME", root)
	l := Create(root, "/work", "")
	r, _, err := l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Commit(userEntry("x")); err != nil {
		t.Fatal(err)
	}
	reopen(t, l)
}

// Without hard links, publication renames without replacing: a log and a
// blob still appear whole, and an existing file is never clobbered.
func TestPublishWithoutHardLinks(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no rename without replacement here")
	}
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: errors.ErrUnsupported} }
	t.Cleanup(func() { linkFile = os.Link })
	l, _ := newLog(t)
	name, err := l.Blobs().Put([]byte("img"), "png")
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(l.Blobs().Path(name))
	if err != nil {
		t.Fatal(err)
	}
	if again, err := l.Blobs().Put([]byte("img"), "png"); err != nil || again != name {
		t.Fatal(again, err)
	}
	if second, err := os.Stat(l.Blobs().Path(name)); err != nil || !os.SameFile(first, second) {
		t.Fatal("blob replaced", err)
	}
	appendAll(t, l, userEntry("x"))
	if got := reopen(t, l).Messages(); len(got) != 1 {
		t.Fatal(got)
	}
	clash := Create(filepath.Dir(filepath.Dir(filepath.Dir(l.Path()))), "/other", "")
	clash.path = l.Path()
	if err := clash.Append(userEntry("y")); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if got := reopen(t, l).Messages(); len(got) != 1 || got[0].Text() != "x" {
		t.Fatal(got)
	}
	entries, err := os.ReadDir(filepath.Dir(l.Path()))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatal("temporary file left:", e.Name())
		}
	}
}

// A failure before the file is published is certain, so the same handle
// retries; the retry must sync the directories the failed attempt created.
func TestRetrySyncsDirectoriesOfFailedAttempt(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "missing", "root")
	t.Setenv("AXON_HOME", root)
	l := Create(root, "/work", "")
	failed := errors.New("temp sync failed")
	l.syncFile = func(*os.File) error { return failed }
	r, _, err := l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Commit(userEntry("first")); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(l.Path())); err != nil {
		t.Fatal("failed attempt should have left its directories:", err)
	}
	synced := false
	l.syncFile = func(f *os.File) error {
		if filepath.Clean(f.Name()) == parent {
			synced = true
		}
		return f.Sync()
	}
	r, _, err = l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Commit(userEntry("first")); err != nil || !synced {
		t.Fatal(synced, err)
	}
}

func TestFirstHeaderPublication(t *testing.T) {
	l, _ := newLog(t)
	failed := errors.New("header sync failed")
	l.syncFile = func(f *os.File) error {
		if _, err := os.Stat(l.Path()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("final file already visible: %v", err)
		}
		if err := f.Truncate(3); err != nil {
			t.Fatal(err)
		}
		return failed
	}
	if err := l.Append(userEntry("x")); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	l.syncFile = (*os.File).Sync
	if err := os.WriteFile(l.Path(), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(userEntry("x")); err == nil {
		t.Fatal("clobbered corrupt session")
	}
	if _, err := Open(l.Path()); err == nil {
		t.Fatal("opened corrupt session")
	}
	b, err := os.ReadFile(l.Path())
	if err != nil || string(b) != "bad" {
		t.Fatal(string(b), err)
	}
}

func TestOrdinaryAppendSkipsSubmissionBarrier(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("first"))
	l.syncFile = func(*os.File) error {
		t.Fatal("unexpected sync")
		return nil
	}
	appendAll(t, l, Entry{Kind: KindCheck})
}

// Every Put of the same data must leave the file it saw in place: a
// submission may already have synced that inode.
func TestConcurrentPutKeepsFirstFile(t *testing.T) {
	l, _ := newLog(t)
	data := []byte("same image")
	var wg sync.WaitGroup
	seen := make([]os.FileInfo, 16)
	errs := make([]error, len(seen))
	for i := range seen {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name, err := l.Blobs().Put(data, "png")
			if err == nil {
				seen[i], err = os.Stat(l.Blobs().Path(name))
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i, info := range seen {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if !os.SameFile(info, seen[0]) {
			t.Fatal("a later Put replaced the blob file")
		}
	}
}
