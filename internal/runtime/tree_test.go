package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// stopTree returns a tree with the given original deadline, a root and one
// child whose context ends at childDeadline unless the tree cancels it.
func stopTree(t *testing.T, deadline, childDeadline time.Time) (tr *tree, root *node, child context.Context) {
	t.Helper()
	store, err := history.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	tr = New(Options{}).newTree(store, inference.Config{}, func(Event) {}, deadline, 0, nil, nil)
	root = &node{runID: strings.Repeat("a", 32)}
	ctx, cancel := context.WithDeadline(context.Background(), childDeadline)
	t.Cleanup(cancel)
	tr.nodes = []*node{root, {runID: strings.Repeat("b", 32), parent: root, ctx: ctx, cancel: cancel}}
	return tr, root, ctx
}

// TestStopAfterDeadlineLeavesChildrenToTimeOut: a subtree stop at or after
// the tree's original deadline does not cancel the descendants, so each
// ends with its own deadline and fails with timeout, even when its timer
// fires after the stop.
func TestStopAfterDeadlineLeavesChildrenToTimeOut(t *testing.T) {
	deadline := time.Now()
	// The child's timer fires after the stop, as it may under load.
	tr, root, child := stopTree(t, deadline, deadline.Add(50*time.Millisecond))
	tr.stop(root)
	<-child.Done()
	if !errors.Is(child.Err(), context.DeadlineExceeded) {
		t.Errorf("child context ended with %v, want its deadline", child.Err())
	}
}

// TestStopBeforeDeadlineCancelsChildren: a subtree stop before the original
// deadline cancels the descendants at once, so each ends as cancelled.
func TestStopBeforeDeadlineCancelsChildren(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	tr, root, child := stopTree(t, deadline, deadline)
	tr.stop(root)
	select {
	case <-child.Done():
	default:
		t.Fatal("child context still live after the stop")
	}
	if !errors.Is(child.Err(), context.Canceled) {
		t.Errorf("child context ended with %v, want cancellation", child.Err())
	}
}
