package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif" // registers GIF for image.Decode
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Inline images use the kitty graphics protocol with Unicode placeholders:
// the picture is sent to the terminal once as a virtual placement, and the
// transcript holds only rows of placeholder cells whose foreground color names
// the image. The rows are ordinary text, so they scroll, wrap, and are capped
// like any line, and the terminal keeps the pixels.

const (
	imageMaxRows  = 20
	imageMaxBytes = 20 << 20
	imageMaxKept  = 64 // remembered files; older ones are sent again if shown again
	imageChunk    = 4096
	placeholder   = "\U0010EEEE"
)

// rowDiacritics are the first entries of kitty's rowcolumn-diacritics table:
// the combining mark at index n names row or column n.
var rowDiacritics = [imageMaxRows]rune{
	0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F, 0x0346, 0x034A,
	0x034B, 0x034C, 0x0350, 0x0351, 0x0352, 0x0357, 0x035B, 0x0363, 0x0364, 0x0365,
}

// GraphicsTerminal reports whether the environment names a terminal that
// draws kitty Unicode placeholders. Multiplexers such as tmux are excluded:
// they would need passthrough.
func GraphicsTerminal(env func(string) string) bool {
	if env("TMUX") != "" || strings.HasPrefix(env("TERM"), "screen") || strings.HasPrefix(env("TERM"), "tmux") {
		return false
	}
	switch strings.ToLower(env("TERM_PROGRAM")) {
	case "rex", "ghostty", "wezterm", "kitty":
		return true
	}
	t := env("TERM")
	return t == "xterm-kitty" || t == "xterm-ghostty" || env("KITTY_WINDOW_ID") != ""
}

// Images sends local image files to the terminal and returns the placeholder
// rows that show them. A nil *Images shows nothing.
type Images struct {
	write        func([]byte)
	cellW, cellH int

	mu    sync.Mutex
	dir   string
	next  uint32
	files map[string]*sentImage
	order []string
}

type sentImage struct {
	id         uint32
	pw, ph     int
	size       int64
	mod        int64
	cols, rows int // the current virtual placement
}

// NewImages draws through write, which must send bytes to the terminal
// unchanged; cellW and cellH are the cell size in pixels, zero if unknown.
func NewImages(write func([]byte), cellW, cellH int) *Images {
	if cellW <= 0 || cellH <= 0 {
		cellW, cellH = 10, 20
	}
	return &Images{write: write, cellW: cellW, cellH: cellH, files: map[string]*sentImage{}}
}

// SetDir sets the directory that relative image paths are resolved in.
func (im *Images) SetDir(dir string) {
	if im == nil {
		return
	}
	im.mu.Lock()
	im.dir = dir
	im.mu.Unlock()
}

// Rows returns the placeholder rows that draw the image at dest, at most
// maxCols wide, or nil when dest is not a readable local PNG, JPEG, or GIF.
func (im *Images) Rows(dest string, maxCols int) []string {
	if im == nil || maxCols < 1 {
		return nil
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	path := im.resolve(dest)
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > imageMaxBytes {
		return nil
	}
	s := im.files[path]
	if s == nil || s.size != info.Size() || s.mod != info.ModTime().UnixNano() {
		if s = im.send(path, info); s == nil {
			return nil
		}
	}
	cols, rows := fitCells(s.pw, s.ph, im.cellW, im.cellH, maxCols, imageMaxRows)
	if cols != s.cols || rows != s.rows {
		im.write(fmt.Appendf(nil, "\x1b_Ga=p,U=1,i=%d,c=%d,r=%d,q=2\x1b\\", s.id, cols, rows))
		s.cols, s.rows = cols, rows
	}
	return placeholderRows(s.id, cols, rows)
}

func (im *Images) resolve(dest string) string {
	dest = strings.TrimPrefix(dest, "file://")
	if dest == "" || strings.Contains(dest, "://") || strings.HasPrefix(dest, "data:") {
		return ""
	}
	if rest, ok := strings.CutPrefix(dest, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dest = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(dest) {
		if im.dir == "" {
			return ""
		}
		dest = filepath.Join(im.dir, dest)
	}
	return filepath.Clean(dest)
}

// send transmits the file as PNG under a new id and remembers it.
func (im *Images) send(path string, info os.FileInfo) *sentImage {
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return nil
	}
	switch format {
	case "png":
	case "jpeg", "gif":
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		var buf bytes.Buffer
		if png.Encode(&buf, img) != nil {
			return nil
		}
		data = buf.Bytes()
	default:
		return nil
	}
	if old := im.files[path]; old != nil {
		im.write(fmt.Appendf(nil, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", old.id))
		im.forget(path)
	}
	im.next = im.next%0xFFFFFF + 1
	s := &sentImage{id: im.next, pw: cfg.Width, ph: cfg.Height, size: info.Size(), mod: info.ModTime().UnixNano()}
	im.write(transmitPNG(s.id, data))
	im.files[path] = s
	im.order = append(im.order, path)
	if len(im.order) > imageMaxKept {
		oldest := im.order[0]
		im.write(fmt.Appendf(nil, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", im.files[oldest].id))
		im.forget(oldest)
	}
	return s
}

func (im *Images) forget(path string) {
	delete(im.files, path)
	for i, p := range im.order {
		if p == path {
			im.order = append(im.order[:i], im.order[i+1:]...)
			break
		}
	}
}

// transmitPNG is the escape sequence that stores png under id without
// showing it, in chunks the protocol accepts.
func transmitPNG(id uint32, png []byte) []byte {
	enc := base64.StdEncoding.EncodeToString(png)
	var b bytes.Buffer
	for first := true; first || enc != ""; first = false {
		n := min(imageChunk, len(enc))
		more := 0
		if n < len(enc) {
			more = 1
		}
		if first {
			fmt.Fprintf(&b, "\x1b_Ga=t,f=100,i=%d,q=2,m=%d;", id, more)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;", more)
		}
		b.WriteString(enc[:n])
		b.WriteString("\x1b\\")
		enc = enc[n:]
	}
	return b.Bytes()
}

// fitCells sizes a pw×ph picture in cells of cellW×cellH pixels: its natural
// size, shrunk to maxCols wide and maxRows tall with its aspect ratio kept.
func fitCells(pw, ph, cellW, cellH, maxCols, maxRows int) (cols, rows int) {
	cols = min(maxCols, ceilDiv(pw, cellW))
	rows = ceilDiv(cols*cellW*ph, pw*cellH)
	if rows > maxRows {
		rows = maxRows
		cols = min(cols, ceilDiv(rows*cellH*pw, ph*cellW))
	}
	return max(cols, 1), max(rows, 1)
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// placeholderRows draws image id on a cols×rows grid. Each row names its row
// and column 0 on its first cell; the cells after it continue the row.
func placeholderRows(id uint32, cols, rows int) []string {
	color := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", id>>16&0xFF, id>>8&0xFF, id&0xFF)
	rest := strings.Repeat(placeholder, cols-1)
	out := make([]string, rows)
	for r := range out {
		out[r] = color + placeholder + string(rowDiacritics[r]) + string(rowDiacritics[0]) + rest + styleReset
	}
	return out
}
