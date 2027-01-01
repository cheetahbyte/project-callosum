package truncate

import (
	"fmt"
	"strings"
	"testing"
)

func numberedLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestTailKeepsLastLines(t *testing.T) {
	r := Tail(numberedLines(2500), MaxLines, MaxBytes)
	if !r.Truncated || r.TotalLines != 2500 || r.FirstLine != 501 || r.LastLine != 2500 {
		t.Fatalf("got truncated=%v total=%d first=%d last=%d", r.Truncated, r.TotalLines, r.FirstLine, r.LastLine)
	}
	lines := strings.Split(r.Text, "\n")
	if len(lines) != 2000 || lines[0] != "line 501" || lines[len(lines)-1] != "line 2500" {
		t.Fatalf("got %d lines from %q to %q", len(lines), lines[0], lines[len(lines)-1])
	}
}

func TestHeadKeepsFirstLines(t *testing.T) {
	r := Head(numberedLines(2500), MaxLines, MaxBytes)
	if !r.Truncated || r.TotalLines != 2500 || r.FirstLine != 1 || r.LastLine != 2000 {
		t.Fatalf("got truncated=%v total=%d first=%d last=%d", r.Truncated, r.TotalLines, r.FirstLine, r.LastLine)
	}
	lines := strings.Split(r.Text, "\n")
	if len(lines) != 2000 || lines[0] != "line 1" || lines[len(lines)-1] != "line 2000" {
		t.Fatalf("got %d lines from %q to %q", len(lines), lines[0], lines[len(lines)-1])
	}
}

func TestByteLimitCutsOnLineBoundary(t *testing.T) {
	line := strings.Repeat("x", 999)
	input := strings.Repeat(line+"\n", 100)
	r := Head(input, MaxLines, MaxBytes)
	if !r.Truncated || r.TotalLines != 100 || r.FirstLine != 1 || r.LastLine != 51 {
		t.Fatalf("got truncated=%v total=%d first=%d last=%d", r.Truncated, r.TotalLines, r.FirstLine, r.LastLine)
	}
	lines := strings.Split(r.Text, "\n")
	if len(lines) != 51 {
		t.Fatalf("got %d lines, want 51", len(lines))
	}
	for i, l := range lines {
		if l != line {
			t.Fatalf("line %d is partial: %d bytes", i+1, len(l))
		}
	}
}

func BenchmarkToolOutput(b *testing.B) {
	for _, n := range []int{100, 50000} {
		s := strings.Repeat("pkg/example/file.go\n", n)
		for name, cut := range map[string]func(string, int, int) Result{"Head": Head, "Tail": Tail} {
			b.Run(fmt.Sprintf("%s/%d", name, n), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					cut(s, MaxLines, MaxBytes)
				}
			})
		}
	}
}

func TestTailDropsPartialRuneFromOversizedLastLine(t *testing.T) {
	got := Tail("old\n日本語\n", MaxLines, 5)
	want := Result{Text: "語", Truncated: true, TotalLines: 2, FirstLine: 2, LastLine: 2}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
