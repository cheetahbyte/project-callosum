package background

import (
	"io"
	"os"
	"unicode/utf8"
)

// tailBytes is enough for the last few hundred lines; the full output stays
// in the log.
const tailBytes = 256 * 1024

// LogTail reads the last tailBytes bytes of a job's log.
func LogTail(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return "(the log could not be read: " + err.Error() + ")"
	}
	defer func() { _ = f.Close() }()
	var off int64
	if st, err := f.Stat(); err == nil && st.Size() > tailBytes {
		off = st.Size() - tailBytes
	}
	b, err := io.ReadAll(io.NewSectionReader(f, off, tailBytes))
	if err != nil {
		return "(the log could not be read: " + err.Error() + ")"
	}
	if off > 0 {
		// Drop the continuation bytes the cut left at the start.
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
			b = b[1:]
		}
	}
	return string(b)
}
