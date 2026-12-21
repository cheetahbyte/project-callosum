package runtime_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestReadInboxEmpty(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	view, err := rt.ReadInbox(t.Context())
	if err != nil || encode(t, view) != `{"version":1,"items":[]}` {
		t.Fatalf("empty inbox = %s, %v", encode(t, view), err)
	}
}
