package tui

import (
	"encoding/base64"
	"errors"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const (
	pasteOn    = "\x1b[?2004h"
	pasteOff   = "\x1b[?2004l"
	altOn      = "\x1b[?1049h"
	altOff     = "\x1b[?1049l"
	mouseOn    = "\x1b[?1002h\x1b[?1006h"
	motionOff  = "\x1b[?1003l"
	mouseOff   = motionOff + "\x1b[?1006l\x1b[?1002l"
	focusOn    = "\x1b[?1004h"
	focusOff   = "\x1b[?1004l"
	themeOn    = "\x1b[?2031h"
	themeOff   = "\x1b[?2031l"
	syncOn     = "\x1b[?2026h"
	syncOff    = "\x1b[?2026l"
	cursorHide = "\x1b[?25l"
	cursorShow = "\x1b[?25h"

	statusPrefix = "\x1b]7501;app=axon:state="
	statusEnd    = "\x1b\\"
	statusMsgMax = 200
)

// Terminal is the controlling terminal in raw mode. Output goes to standard
// output; keys are read from standard input with ReadKeys.
type Terminal struct {
	inFd, outFd  int
	out          *os.File
	state        *term.State
	sig          chan os.Signal
	resized      chan struct{}
	sizeStale    atomic.Bool // set by SIGWINCH; size asks the terminal again
	w, h         atomic.Int32
	mu           sync.Mutex
	closed       bool
	suspended    bool // another program has the terminal; output is dropped
	mouse        bool
	themeEnabled bool
	keys         *keyReader // nil when Keys fell back to ReadKeys
	keyCh        <-chan Key
	status       string
	resumeToken  string // OSC 7577; empty when the terminal gave none
	resumeKey    string // command and directory of the last OSC 7577 report
}

// Open puts standard input in raw mode, switches to the alternate screen,
// and enables bracketed paste and, when mouse is set, mouse reporting. It
// fails when standard input or standard output is not a terminal.
func Open(mouse bool) (*Terminal, error) {
	inFd, outFd := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(inFd) || !term.IsTerminal(outFd) {
		return nil, errors.New("standard input and standard output must be a terminal")
	}
	state, err := term.MakeRaw(inFd)
	if err != nil {
		return nil, err
	}
	t := &Terminal{
		inFd:    inFd,
		outFd:   outFd,
		out:     os.Stdout,
		state:   state,
		sig:     make(chan os.Signal, 1),
		resized: make(chan struct{}, 1),
		mouse:   mouse,
	}
	t.sizeStale.Store(true)
	signal.Notify(t.sig, syscall.SIGWINCH)
	go func() {
		for range t.sig {
			t.sizeStale.Store(true)
			select {
			case t.resized <- struct{}{}:
			default:
			}
		}
	}()
	t.write([]byte(t.enterSeq()))
	return t, nil
}

func (t *Terminal) enterSeq() string {
	enter := altOn + pasteOn + focusOn
	if t.mouse {
		enter += mouseOn
	}
	if t.themeEnabled {
		enter += themeOn
	}
	return enter
}

func (t *Terminal) exitSeq() string {
	exit := syncOff + mouseOff + focusOff + pasteOff
	if t.themeEnabled {
		exit += themeOff
	}
	return exit + styleReset + cursorShow + altOff
}

// Keys starts reading keys from standard input, the first time it is
// called, and returns them. Unlike ReadKeys, the reading stops while Suspend
// has handed the terminal to another program. The channel is closed at the
// end of input or on a read error.
func (t *Terminal) Keys() <-chan Key {
	if t.keyCh == nil {
		if kr, err := newKeyReader(t.inFd); err == nil {
			t.keys, t.keyCh = kr, kr.ch
		} else {
			t.keyCh = ReadKeys(os.Stdin)
		}
	}
	return t.keyCh
}

// Suspend hands the terminal to another program until Resume: it stops
// reading keys, turns reporting and bracketed paste off, leaves the
// alternate screen, and restores the mode the terminal had before Open.
// Output is dropped meanwhile. It returns the keys that were read but not
// yet received from Keys, in order. Call it on the goroutine that receives
// from Keys.
func (t *Terminal) Suspend() ([]Key, error) {
	if t.keys == nil {
		return nil, errors.New("keys are not read in a way that can pause")
	}
	held := t.keys.pause()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		t.keys.resumeReading()
		return held, errors.New("the terminal is closed")
	}
	if !t.suspended {
		t.suspended = true
		_, _ = t.out.WriteString(t.exitSeq())
		_ = term.Restore(t.inFd, t.state)
	}
	return held, nil
}

// Resume takes the terminal back after Suspend: raw mode, the alternate
// screen, the reporting that Open turned on, and the last status report.
// The caller repaints the whole screen. Call it on the goroutine that
// called Suspend.
func (t *Terminal) Resume() error {
	t.mu.Lock()
	if t.closed || !t.suspended {
		t.mu.Unlock()
		return nil
	}
	_, err := term.MakeRaw(t.inFd)
	t.suspended = false
	_, _ = t.out.WriteString(t.enterSeq())
	if t.status != "" {
		_, _ = t.out.WriteString(statusPrefix + t.status + statusEnd)
	}
	t.sizeStale.Store(true)
	t.mu.Unlock()
	t.keys.resumeReading()
	return err
}

// Close disables terminal reporting and bracketed paste, resets styles,
// shows the cursor, leaves the alternate screen, and restores terminal mode.
// It is safe to call more than once.
func (t *Terminal) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.closed = true
	signal.Stop(t.sig)
	close(t.sig)
	if !t.suspended {
		_, _ = t.out.WriteString(t.exitSeq())
	}
	if t.status != "" {
		_, _ = t.out.WriteString(statusPrefix + "clear" + statusEnd)
	}
	_ = term.Restore(t.inFd, t.state)
}

// QueryBackground asks the terminal for its background color. The reply, if
// the terminal gives one, arrives later as a key from ReadKeys with
// Background set.
func (t *Terminal) QueryBackground() { t.write([]byte("\x1b]11;?\x1b\\")) }

// SubscribeThemeChanges asks the terminal to report dark or light theme changes.
func (t *Terminal) SubscribeThemeChanges() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.themeEnabled {
		return
	}
	if t.suspended {
		t.themeEnabled = true // Resume turns it on
		return
	}
	_, err := t.out.WriteString(themeOn)
	t.themeEnabled = err == nil
}

// Width is the number of columns on screen.
func (t *Terminal) Width() int {
	w, _ := t.size()
	return w
}

// Height is the number of rows on screen.
func (t *Terminal) Height() int {
	_, h := t.size()
	return h
}

// Resized receives a value after the window size changed. Several changes
// between two receives are reported once.
func (t *Terminal) Resized() <-chan struct{} { return t.resized }

// size is the window size, asked of the terminal again only after SIGWINCH,
// since every paint needs it and the ioctl is a system call.
func (t *Terminal) size() (int, int) {
	if t.sizeStale.Swap(false) {
		w, h, err := term.GetSize(t.outFd)
		if err != nil || w <= 0 || h <= 0 {
			w, h = 80, 24
		}
		t.w.Store(int32(w))
		t.h.Store(int32(h))
	}
	return int(t.w.Load()), int(t.h.Load())
}

// Status is one report of the Program Status Protocol (OSC 7501). State is
// "idle", "working", "blocked", "done", or "error". Kind says what a blocked
// program waits for, and Msg is one line of what it does, waits for, or
// finished; both may be empty.
type Status struct {
	State, Kind, Msg string
}

// ReportStatus tells the terminal what the program is doing. A report equal
// to the last one is not written again, and Close clears it.
func (t *Terminal) ReportStatus(st Status) {
	body := st.State
	if st.Kind != "" && st.State == "blocked" {
		body += ":kind=" + st.Kind
	}
	if msg := StatusText(st.Msg); msg != "" {
		body += ":msg=" + base64.StdEncoding.EncodeToString([]byte(msg))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.status == body {
		return
	}
	t.status = body
	if !t.suspended {
		_, _ = t.out.WriteString(statusPrefix + body + statusEnd)
	}
}

// StatusText bounds a status preview to 200 runes and makes it one line
// without control characters, as the Program Status Protocol requires.
func StatusText(msg string) string {
	var b strings.Builder
	n := 0
	for _, r := range msg {
		if n == statusMsgMax {
			break
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// maxOSC52Bytes is the most text sent in an OSC 52 sequence; terminals drop
// larger ones.
const maxOSC52Bytes = 70000

// CopyToClipboard asks the terminal to put text on the clipboard with OSC 52.
func (t *Terminal) CopyToClipboard(text string) {
	if len(text) > maxOSC52Bytes {
		return
	}
	t.write([]byte("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"))
}

// TrackHover temporarily includes pointer motion without a button down.
func (t *Terminal) TrackHover(on bool) {
	if !t.mouse {
		return
	}
	if on {
		t.write([]byte("\x1b[?1003h"))
	} else {
		t.write([]byte(motionOff + mouseOn))
	}
}

// PaintSignal replaces the viewport until the next full Screen paint.
func (t *Terminal) PaintSignal(frame string) {
	t.write([]byte(syncOn + cursorHide + styleReset + frame + styleReset + syncOff))
}

// WriteRaw sends p to the terminal as is, between frames.
func (t *Terminal) WriteRaw(p []byte) { t.write(p) }

// CellSize is the size of a cell in pixels, or zeros when the terminal does
// not report it.
func (t *Terminal) CellSize() (w, h int) {
	ws, err := unix.IoctlGetWinsize(t.outFd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 0, 0
	}
	return int(ws.Xpixel) / int(ws.Col), int(ws.Ypixel) / int(ws.Row)
}

func (t *Terminal) write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.suspended {
		return
	}
	_, _ = t.out.Write(p)
}
