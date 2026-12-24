package main

import (
	"math"
	"testing"
	"time"
)

// The points are measurements of the Codex app's card, in milliseconds and parts of its size.
func TestPanelMovesLikeTheRecordedOne(t *testing.T) {
	for _, way := range []struct {
		name string
		pose func(time.Duration) pose
		want map[int]float64
	}{
		{"arriving", arriving, map[int]float64{40: 0.434, 74: 0.610, 107: 0.723, 140: 0.825, 190: 0.894, 290: 0.967, 390: 0.990}},
		{"leaving", leaving, map[int]float64{16: 0.926, 50: 0.691, 83: 0.466, 116: 0.342, 150: 0.236}},
	} {
		for at, want := range way.want {
			if got := way.pose(time.Duration(at) * time.Millisecond).scale; math.Abs(got-want) > 0.025 {
				t.Errorf("%s after %d ms: %.3f of its size, recorded %.3f", way.name, at, got, want)
			}
		}
	}
}

func TestPanelRestsWhereItArrivesAndStartsWhereItLeaves(t *testing.T) {
	if got := arriving(arriveTime); got != atRest {
		t.Errorf("arrived as %+v", got)
	}
	if got := leaving(0); got.scale < 0.99 || got.card != 1 || got.travel != 1 || got.color != 1 {
		t.Errorf("leaves as %+v", got)
	}
	if got := leaving(leaveTime); got.card != 0 || got.travel != 0 || got.color != 0 {
		t.Errorf("gone as %+v", got)
	}
}

func TestPanelClosedOnItsWayDoesNotJump(t *testing.T) {
	for _, at := range []int{40, 100, 200, 400} {
		from := arriving(time.Duration(at) * time.Millisecond)
		if back := leaving(turnedBack(from)); math.Abs(back.scale-from.scale) > 0.02 {
			t.Errorf("after %d ms it jumps from %.3f to %.3f", at, from.scale, back.scale)
		}
	}
}
