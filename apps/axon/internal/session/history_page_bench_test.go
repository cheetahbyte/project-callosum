package session

import (
	"testing"
)

// BenchmarkHistoryTail measures what the first view of a resumed log reads:
// opening the file for History, which reads the header and finds the end of
// the last complete line, and decoding the entries of its last 32 KiB. It
// excludes rendering and process startup; BenchmarkOpenLongSession is the
// whole restore it stands beside, not a part of it.
func BenchmarkHistoryTail(b *testing.B) {
	root := b.TempDir()
	b.Setenv("AXON_HOME", root)
	for _, c := range []struct {
		name    string
		entries int
	}{{"entries=2000", 2000}, {"entries=20000", 20000}} {
		path, size, _ := writeLongSession(b, root, c.name, c.entries, false)
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ReportMetric(float64(size), "file-bytes")
			n := 0
			for i := 0; i < b.N; i++ {
				h, err := OpenHistory(path)
				if err != nil {
					b.Fatal(err)
				}
				es, _, err := h.Before(h.End(), 32<<10)
				if err != nil {
					b.Fatal(err)
				}
				n = len(es)
				_ = h.Close()
			}
			b.ReportMetric(float64(n), "entries-decoded")
		})
	}
}

// BenchmarkHistoryPageBackward measures reading one 256 KiB page of entries
// from the middle of the log, as scrolling up into older history does.
func BenchmarkHistoryPageBackward(b *testing.B) {
	root := b.TempDir()
	b.Setenv("AXON_HOME", root)
	path, size, _ := writeLongSession(b, root, "entries=20000", 20000, false)
	h, err := OpenHistory(path)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	b.ReportAllocs()
	b.ReportMetric(float64(size), "file-bytes")
	mid := h.Start() + (h.End()-h.Start())/2
	_, mid, _ = h.Before(mid, 1) // a page boundary
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := h.Before(mid, 256<<10); err != nil {
			b.Fatal(err)
		}
	}
}
