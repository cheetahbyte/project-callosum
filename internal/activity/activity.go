package activity

import (
	"context"
	"io"
	"sync"
	"unicode/utf8"
)

const (
	MaxOutput = 8 << 10
	MaxText   = 2 << 10

	keepRaw = 16 << 10
)

type Output struct {
	mu             sync.Mutex
	stdout, stderr tail
	changed        bool
}

type tail struct {
	buf []byte
	cut bool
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

func (o *Output) Stdout() io.Writer { return stream{o, &o.stdout} }

func (o *Output) Stderr() io.Writer { return stream{o, &o.stderr} }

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

func (t *tail) last() ([]byte, bool) {
	from := max(len(t.buf)-keepRaw, 0)
	return append([]byte(nil), t.buf[from:]...), t.cut || from > 0
}

type outputKey struct{}

func WithOutput(ctx context.Context, o *Output) context.Context {
	return context.WithValue(ctx, outputKey{}, o)
}

func OutputOf(ctx context.Context) *Output {
	o, _ := ctx.Value(outputKey{}).(*Output)
	return o
}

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
