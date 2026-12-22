// Package activity prepares private previews of a running tool operation for
// the client watching it: bounded, valid UTF-8, without control sequences
// and with obvious secrets hidden. Hiding is best effort; a preview is still
// private and must never be logged or stored.
package activity

import (
	"context"
	"io"
	"sync"
	"unicode/utf8"
)

const (
	// MaxOutput bounds the preview of one output stream.
	MaxOutput = 8 << 10
	// MaxText bounds the preview of a command or path.
	MaxText = 2 << 10

	// keepRaw is how much of the end of a stream a preview is made from. It
	// exceeds MaxOutput so that a secret starting before the preview is seen
	// whole, such as a private key.
	keepRaw = 16 << 10
)

// Output keeps the latest output of one operation. Writing never waits for
// whoever reads the previews.
type Output struct {
	mu             sync.Mutex
	stdout, stderr tail
	changed        bool
}

type tail struct {
	buf []byte
	cut bool // earlier bytes were dropped
}

type stream struct {
	o *Output
	t *tail
}

func (s stream) Write(p []byte) (int, error) {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	written := len(p)
	if len(p) > keepRaw {
		p, s.t.cut = p[len(p)-keepRaw:], true
	}
	if len(s.t.buf)+len(p) > 2*keepRaw {
		keep := min(len(s.t.buf), keepRaw)
		s.t.buf = append(s.t.buf[:0], s.t.buf[len(s.t.buf)-keep:]...)
		s.t.cut = true
	}
	s.t.buf = append(s.t.buf, p...)
	s.o.changed = true
	return written, nil
}

// Stdout and Stderr return the writers of the operation's streams.
func (o *Output) Stdout() io.Writer { return stream{o, &o.stdout} }

// Stderr is documented with Stdout.
func (o *Output) Stderr() io.Writer { return stream{o, &o.stderr} }

// Preview returns the end of each stream as red shows it, whether anything
// was left out, and whether output arrived since the last call.
func (o *Output) Preview(red Redactor) (stdout, stderr string, truncated, changed bool) {
	o.mu.Lock()
	out, cut1 := o.stdout.last()
	diag, cut2 := o.stderr.last()
	changed, o.changed = o.changed, false
	o.mu.Unlock()
	stdout, cut1 = red.output(out, cut1)
	stderr, cut2 = red.output(diag, cut2)
	return stdout, stderr, cut1 || cut2, changed
}

// last copies what a preview is made from.
func (t *tail) last() ([]byte, bool) {
	from := max(len(t.buf)-keepRaw, 0)
	return append([]byte(nil), t.buf[from:]...), t.cut || from > 0
}

type outputKey struct{}

// WithOutput returns a context whose tool call copies its live output to o.
func WithOutput(ctx context.Context, o *Output) context.Context {
	return context.WithValue(ctx, outputKey{}, o)
}

// OutputOf returns the Output of the tool call running under ctx, or nil.
func OutputOf(ctx context.Context) *Output {
	o, _ := ctx.Value(outputKey{}).(*Output)
	return o
}

// end returns at most limit bytes of the end of s, from a line start if there
// is one, else from a rune boundary.
func end(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	s = s[len(s)-limit:]
	if line := afterLine(s); line != "" {
		return line, true
	}
	for s != "" && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s, true
}
