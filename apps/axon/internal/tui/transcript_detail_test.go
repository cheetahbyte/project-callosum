package tui

import (
	"slices"
	"testing"
)

// twoViews is a transcript of a call shown one way in each view: two
// detailed rows, then the quiet summary row, then the answer.
func twoViews() *Transcript {
	tr := NewTranscript(100, 1<<20)
	tr.Append("question", DetailMark+"call one", DetailMark+"call two", QuietMark+"summary", "answer")
	return tr
}

func TestQuietViewHidesDetailedLines(t *testing.T) {
	rows, _ := twoViews().View(40, 10)
	if want := []string{"question", "summary", "answer"}; !slices.Equal(rows, want) {
		t.Errorf("quiet view %q, want %q", rows, want)
	}
}

func TestDetailedViewHidesQuietLines(t *testing.T) {
	tr := twoViews()
	tr.SetDetail(true)
	rows, _ := tr.View(40, 10)
	if want := []string{"question", "call one", "call two", "answer"}; !slices.Equal(rows, want) {
		t.Errorf("detailed view %q, want %q", rows, want)
	}
}

func TestSwitchingBackRestoresTheQuietView(t *testing.T) {
	tr := twoViews()
	tr.SetDetail(true)
	tr.SetDetail(false)
	rows, _ := tr.View(40, 10)
	if want := []string{"question", "summary", "answer"}; !slices.Equal(rows, want) {
		t.Errorf("view %q after switching back, want %q", rows, want)
	}
}

func TestScrollingStepsOverHiddenLines(t *testing.T) {
	tr := twoViews()
	tr.Scroll(-1, 40, 2)
	rows, below := tr.View(40, 2)
	if want := []string{"question", "summary"}; !slices.Equal(rows, want) || below != 1 {
		t.Errorf("one row up shows %q with %d below, want %q with 1", rows, below, want)
	}
}

func TestScrolledViewKeepsAShownLineOnTopAfterSwitching(t *testing.T) {
	tr := twoViews()
	tr.SetDetail(true)
	tr.Scroll(-1, 40, 2) // top: "call one"
	tr.SetDetail(false)
	rows, _ := tr.View(40, 2)
	if want := []string{"summary", "answer"}; !slices.Equal(rows, want) {
		t.Errorf("view %q, want %q", rows, want)
	}
}

func TestSearchFindsOnlyShownLines(t *testing.T) {
	tr := twoViews()
	s := newSearchOn(tr, "call")
	if len(s.matches) != 0 {
		t.Fatalf("quiet view matched hidden lines: %v", s.matches)
	}
	tr.SetDetail(true)
	s.sync(tr)
	if len(s.matches) != 2 {
		t.Errorf("detailed view has %d matches, want 2", len(s.matches))
	}
}

func TestSelectionLeavesOutHiddenLines(t *testing.T) {
	tr := twoViews()
	got := tr.selectedText(cellPos{seq: 0}, cellPos{seq: 4, col: lineEnd}, 40)
	if want := "question\nsummary\nanswer"; got != want {
		t.Errorf("selected %q, want %q", got, want)
	}
}

func TestHiddenHistoryDoesNotStopPagingOlder(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(400, 300)
	// The 60 entries before the ring belong to the detailed view only.
	f.detail = func(i int) bool { return i >= 220 && i < 280 }
	for range 30 {
		tr.Scroll(-h, w, h)
		settle(t, tr, f, w, h)
	}
	if got := topLine(tr, w, h); got >= 220 {
		t.Errorf("scrolling up stopped at %d, above the hidden entries", got)
	}
}

// TestShownIndexMatchesTheLines checks the index of shown lines against the
// lines themselves after the ring has dropped some, with a tail, in both
// views: counting, and the next and previous line shown.
func TestShownIndexMatchesTheLines(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	tr := NewTranscript(40, 1<<20)
	for i := range 100 {
		switch {
		case i%7 < 4:
			tr.Append(DetailMark + "call")
		case i%7 == 4:
			tr.Append(QuietMark + "summary")
		default:
			tr.Append("answer")
		}
	}
	tr.SetTail([]string{DetailMark + "live call", "live text"})
	lo, end := tr.segment(tr.base)
	for _, detail := range []bool{false, true} {
		tr.SetDetail(detail)
		for a := lo; a <= end; a++ {
			n, next, prev := 0, end, lo-1
			for s := a; s < end; s++ {
				if !tr.hidden(s) {
					n++
					next = min(next, s)
				}
			}
			for s := lo; s <= min(a, end-1); s++ {
				if !tr.hidden(s) {
					prev = s
				}
			}
			if got := tr.shownIn(a, end); got != n {
				t.Errorf("detail %v: %d lines shown from %d, want %d", detail, got, a, n)
			}
			if got := tr.nextShown(a, end); got != next {
				t.Errorf("detail %v: next shown from %d is %d, want %d", detail, a, got, next)
			}
			if a < end {
				if got := tr.prevShown(a, lo); got != prev {
					t.Errorf("detail %v: previous shown from %d is %d, want %d", detail, a, got, prev)
				}
			}
		}
	}
}

func TestLinesBelowSkipHiddenOnes(t *testing.T) {
	tr := twoViews()
	tr.Append(DetailMark+"late call", "end")
	tr.Scroll(-3, 40, 2) // quiet view: question, summary, answer, end
	rows, below := tr.View(40, 2)
	if want := []string{"question", "summary"}; !slices.Equal(rows, want) || below != 2 {
		t.Errorf("view %q with %d below, want %q with 2", rows, below, want)
	}
}
