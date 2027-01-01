package hosted

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestPairedClientsSeeNoReasoning(t *testing.T) {
	frames := []wire.Frame{{Cursor: 3, Event: &wire.Event{Kind: wire.EventReasoning, Text: "private"}}}
	publicFrames(frames)
	if e := frames[0].Event; e.Text != "" || e.Kind == wire.EventReasoning || frames[0].Cursor != 3 {
		t.Errorf("frame = %+v, want an empty one that keeps its cursor", frames[0])
	}
}
