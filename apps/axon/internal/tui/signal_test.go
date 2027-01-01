package tui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const signalWaiting = -time.Second

// A complete drawing operation: absolute cursor position, RGB, then text.
var signalPaint = regexp.MustCompile(`\x1b\[([0-9]+);([0-9]+)H\x1b\[38;2;[0-9]+;[0-9]+;[0-9]+m([^\x1b]+)`)

func TestSignalPaintsWithinViewportWithoutChangingTerminalModes(t *testing.T) {
	var s Signal
	for _, size := range [][2]int{{50, 18}, {81, 25}, {160, 38}, {1, 1}} {
		w, h := size[0], size[1]
		frame := s.Frame(w, h, 65*time.Second, signalWaiting)
		if !strings.HasPrefix(frame, "\x1b[2J") || !strings.HasSuffix(frame, "\x1b[0m") {
			t.Fatalf("%dx%d: frame must start by clearing the screen and reset its colors at the end", w, h)
		}
		body := strings.TrimSuffix(strings.TrimPrefix(frame, "\x1b[2J"), "\x1b[0m")
		for _, paint := range signalPaint.FindAllStringSubmatch(body, -1) {
			row, _ := strconv.Atoi(paint[1])
			col, _ := strconv.Atoi(paint[2])
			if row < 1 || row > h || col < 1 || col+utf8.RuneCountInString(paint[3])-1 > w {
				t.Fatalf("%dx%d: paint outside viewport: %q", w, h, paint[0])
			}
			body = strings.TrimPrefix(body, paint[0])
		}
		if body != "" {
			t.Fatalf("%dx%d: unexpected terminal output: %q", w, h, body)
		}
	}
}

func TestSignalShowsRestartStatusAtMinimumSize(t *testing.T) {
	var s Signal
	frame := s.Frame(50, 18, 65*time.Second, signalWaiting)
	for _, label := range []string{"A X O N", "S O M A", "Soma is restarting", "Reconnecting  ·  01:05", "Ctrl+C to cancel"} {
		if !strings.Contains(frame, label) {
			t.Errorf("missing %q", label)
		}
	}
}

func TestSignalHoverRespondsThenFades(t *testing.T) {
	var idle, hovered Signal
	hovered.Pointer(40, 4, "hover", 0)
	for _, age := range []time.Duration{0, 3 * time.Second} {
		same := idle.Frame(80, 24, age, signalWaiting) == hovered.Frame(80, 24, age, signalWaiting)
		if same != (age > 0) {
			t.Errorf("at %s, hover matches idle: %t", age, same)
		}
	}
}

func TestSignalDragPullsBridgeUntilRelease(t *testing.T) {
	var dragging, hovering Signal
	stamp := time.Second
	dragging.Pointer(40, 3, "drag", stamp)
	hovering.Pointer(40, 3, "hover", stamp)
	baseline := hovering.Frame(80, 24, stamp, signalWaiting)
	// Look just past the pointer halo, where only the bridge can be pulled up.
	above := func(frame string) int {
		row := 24
		for y := range signalBridgeRows(frame, 44, 48) {
			row = min(row, y)
		}
		return row
	}
	if above(dragging.Frame(80, 24, stamp, signalWaiting)) >= above(baseline) {
		t.Fatal("drag did not pull the bridge toward the pointer")
	}
	dragging.Pointer(40, 3, "up", stamp)
	if dragging.Frame(80, 24, stamp, signalWaiting) != baseline {
		t.Fatal("release kept pulling the waves")
	}
}

func TestSignalClickRippleOutlastsReleaseButExpires(t *testing.T) {
	var clicked, hovering Signal
	clicked.Pointer(40, 10, "down", 0)
	clicked.Pointer(40, 10, "up", 0)
	hovering.Pointer(40, 10, "hover", 0)
	for _, age := range []time.Duration{500 * time.Millisecond, 1800 * time.Millisecond} {
		same := clicked.Frame(80, 24, age, signalWaiting) == hovering.Frame(80, 24, age, signalWaiting)
		if same != (age >= 1800*time.Millisecond) {
			t.Errorf("at %s, click matches hover: %t", age, same)
		}
	}
}

func TestSignalSuccessFlashesThenSettlesInMint(t *testing.T) {
	var s Signal
	started := 2 * time.Second
	flashAge, endAge := 150*time.Millisecond, 1100*time.Millisecond
	flash := s.Frame(80, 24, started+flashAge, flashAge)
	settled := s.Frame(80, 24, started+endAge, endAge)
	if !strings.Contains(flash, "\x1b[38;2;255;255;255m") || strings.Contains(settled, "\x1b[38;2;255;255;255m") {
		t.Error("expected a bright pulse during the resolve, not after it")
	}
	if !strings.Contains(settled, "\x1b[38;2;126;255;197mReconnected") || strings.Contains(settled, "Reconnecting") {
		t.Error("success did not replace the waiting status with a mint Reconnected label")
	}
	if settled != s.Frame(80, 24, started+2*endAge, 2*endAge) {
		t.Error("the success animation did not settle by 1.1 seconds")
	}
}

func TestSignalWavesResolveIntoOneLine(t *testing.T) {
	var s Signal
	start, end := 2*time.Second, 1100*time.Millisecond
	if rows := signalBridgeRows(s.Frame(80, 24, start, 0), 30, 50); len(rows) < 2 {
		t.Fatal("the bridge should still be wavy when the transition starts")
	}
	if rows := signalBridgeRows(s.Frame(80, 24, start+end, end), 30, 50); len(rows) != 1 {
		t.Fatalf("the resolved bridge spans %d rows, want 1", len(rows))
	}
}

func signalBridgeRows(frame string, firstCol, lastCol int) map[int]bool {
	rows := make(map[int]bool)
	for _, paint := range signalPaint.FindAllStringSubmatch(frame, -1) {
		glyph, _ := utf8.DecodeRuneInString(paint[3])
		if glyph < 0x2801 || glyph > 0x28ff {
			continue
		}
		col, _ := strconv.Atoi(paint[2])
		if col >= firstCol && col <= lastCol {
			row, _ := strconv.Atoi(paint[1])
			rows[row] = true
		}
	}
	return rows
}
