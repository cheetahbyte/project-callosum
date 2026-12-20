package hosted

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// observer applies frames as a client does: a snapshot replaces, an event
// extends.
type observer struct {
	pos    uint64
	hasPos bool
	text   string
	ended  bool
}

func (o *observer) pull(t *testing.T, l *eventLog, limit int) {
	t.Helper()
	frames, end := l.next(o.pos, o.hasPos, limit)
	for _, f := range frames {
		if f.Snapshot != nil {
			o.text = f.Snapshot.Text
		} else {
			if o.hasPos && f.Cursor != o.pos+1 {
				t.Fatalf("event %d after cursor %d", f.Cursor, o.pos)
			}
			o.text += f.Event.Text
		}
		o.pos, o.hasPos = f.Cursor, true
	}
	if end {
		o.ended = true
	}
}

// TestLogReconstructsTextFromAnyPosition appends events of random sizes to
// logs with random limits while observers at random positions, including
// disconnected ones that resume from a random earlier cursor, pull at
// random. Every observer must end with exactly the full text.
func TestLogReconstructsTextFromAnyPosition(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // deterministic test data, not security
	for round := range 300 {
		l := newEventLog(1+rng.IntN(8), rng.IntN(40))
		l.append(wire.Event{Kind: wire.EventStarted})
		var full strings.Builder
		obs := make([]*observer, 4)
		for i := range obs {
			obs[i] = &observer{}
		}
		events := 1 + rng.IntN(60)
		for range events {
			switch rng.IntN(4) {
			case 0:
				l.append(wire.Event{Kind: wire.EventState, State: "streaming"})
			default:
				s := strings.Repeat(string("abcdefghijklmnopqrstuvwxyz"[rng.IntN(26)]), rng.IntN(12))
				full.WriteString(s)
				l.append(wire.Event{Kind: wire.EventText, Text: s})
			}
			checkWindow(t, &l)
			o := obs[rng.IntN(len(obs))]
			switch rng.IntN(5) {
			case 0: // reconnect after any cursor the run has reached
				o.pos = uint64(rng.IntN(int(l.last) + 1)) //nolint:gosec // small non-negative test values
				o.hasPos = true
				o.text = textUpTo(t, &l, o.pos, full.String())
			case 1:
				*o = observer{}
			default:
				o.pull(t, &l, 1+rng.IntN(5))
			}
		}
		l.append(wire.Event{Kind: wire.EventOutcome, Result: &wire.Result{Outcome: "completed"}})
		for i, o := range obs {
			for steps := 0; !o.ended; steps++ {
				if steps > 1000 {
					t.Fatalf("round %d observer %d does not reach the end", round, i)
				}
				o.pull(t, &l, 1+rng.IntN(5))
			}
			if o.text != full.String() {
				t.Fatalf("round %d observer %d: %q, want %q", round, i, o.text, full.String())
			}
		}
	}
}

// textUpTo is the text a client knows at cursor pos <= l.last.
func textUpTo(t *testing.T, l *eventLog, pos uint64, full string) string {
	t.Helper()
	if pos == l.last {
		return full
	}
	// Text after pos is in the window when pos+1 is retained; otherwise the
	// observer gets a snapshot and its text does not matter.
	if pos+1 < l.oldest() {
		return "stale text a snapshot must replace"
	}
	suffix := 0
	for _, e := range l.events[l.head:] {
		if e.cursor > pos {
			suffix += len(e.event.Text)
		}
	}
	return full[:len(full)-suffix]
}

func checkWindow(t *testing.T, l *eventLog) {
	t.Helper()
	n := l.retained()
	if n < 1 || n > l.maxEvents {
		t.Fatalf("window holds %d events, limit %d", n, l.maxEvents)
	}
	if n > 1 && l.bytes > l.maxBytes {
		t.Fatalf("window holds %d bytes, limit %d", l.bytes, l.maxBytes)
	}
	if l.events[len(l.events)-1].cursor != l.last || l.oldest()+uint64(n)-1 != l.last { //nolint:gosec // n is a small positive count
		t.Fatalf("window cursors %d..%d do not end at %d", l.oldest(), l.events[len(l.events)-1].cursor, l.last)
	}
}
