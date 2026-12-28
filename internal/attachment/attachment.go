// Package attachment copies files a user attached to a message into the
// data directory, named by content, so that a conversation keeps what was
// sent when the original moves or changes.
package attachment

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Limits of one message.
const (
	MaxFiles = 10
	MaxBytes = 20 << 20 // of one file
	// MaxImageBytes is the largest image sent to a model as an image; a
	// larger one is attached as a file.
	MaxImageBytes = 5 << 20
)

const (
	dirName = "attachments"
	maxName = 200
)

// File identifies a stored attachment.
type File struct {
	SHA256, Name, MIME string
	Size               int64
}

// Image reports whether f is sent to the model as an image.
func (f File) Image() bool { return f.Displayable() && f.Size <= MaxImageBytes }

// Displayable reports whether f is an image of any size a client can show.
func (f File) Displayable() bool {
	switch f.MIME {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// Item is a file read but not yet stored.
type Item struct {
	File
	data []byte
}

// Data is the content of the file. The caller must not change it.
func (i Item) Data() []byte { return i.data }

// NewItem returns data as a file called name, within the limits of one file.
// It stores nothing. The caller must not change data afterwards.
func NewItem(name string, data []byte) (Item, error) {
	name = CleanName(name)
	switch {
	case len(data) == 0:
		return Item{}, &Error{Name: name, Reason: "the file is empty"}
	case len(data) > MaxBytes:
		return Item{}, &Error{Name: name, Reason: TooLarge}
	}
	sum := sha256.Sum256(data)
	return Item{File: File{SHA256: hex.EncodeToString(sum[:]), Name: name, MIME: mimeType(name, data), Size: int64(len(data))}, data: data}, nil
}

// Path is where f is stored under dataDir.
func (f File) Path(dataDir string) string { return filepath.Join(dataDir, f.rel()) }

func (f File) rel() string { return filepath.Join(dirName, f.SHA256, f.Name) }

// TooLarge is the reason a file over MaxBytes is refused.
var TooLarge = fmt.Sprintf("it is larger than %d MB", MaxBytes>>20)

// Error explains to the user why a file cannot be attached. It names the
// file, never its directory.
type Error struct{ Name, Reason string }

func (e *Error) Error() string { return fmt.Sprintf("cannot attach %q: %s", e.Name, e.Reason) }

// Read reads the regular files at the absolute paths. It stores nothing.
func Read(paths []string) ([]Item, error) {
	if len(paths) > MaxFiles {
		return nil, fmt.Errorf("a message takes at most %d attachments", MaxFiles)
	}
	items := make([]Item, 0, len(paths))
	for _, p := range paths {
		item, err := read(p)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func read(path string) (Item, error) {
	name := CleanName(filepath.Base(path))
	refuse := func(reason string) (Item, error) { return Item{}, &Error{Name: name, Reason: reason} }
	if !filepath.IsAbs(path) {
		return refuse("its path is not absolute")
	}
	// Check before opening: opening a FIFO would block.
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return refuse("the file does not exist")
	case err != nil:
		return refuse("the file cannot be read")
	case !info.Mode().IsRegular():
		return refuse("it is not a regular file")
	case info.Size() == 0:
		return refuse("the file is empty")
	}
	f, err := os.Open(path) //nolint:gosec // G304: the user chose this file to attach
	if err != nil {
		return refuse("the file cannot be read")
	}
	defer func() { _ = f.Close() }() // only read
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return refuse("the file cannot be read")
	}
	return NewItem(name, data)
}

// mimeType trusts the content of an image over its name, because the model
// decodes it, and the name for the rest.
func mimeType(name string, data []byte) string {
	sniffed, _, _ := strings.Cut(http.DetectContentType(data), ";")
	if strings.HasPrefix(sniffed, "image/") {
		return sniffed
	}
	byName, _, _ := strings.Cut(mime.TypeByExtension(filepath.Ext(name)), ";")
	if byName != "" && !strings.HasPrefix(byName, "image/") {
		return byName
	}
	return sniffed
}

// CleanName keeps a name readable in a prompt and valid as one path element.
func CleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == unicode.ReplacementChar || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(name, "_"))
	if len(name) > maxName {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		name = strings.ToValidUTF8(name[:maxName-len(ext)], "") + ext
	}
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}

// ReadSaved returns the content of f stored under dataDir. It fails unless
// that is still exactly what was saved.
func ReadSaved(dataDir string, f File) ([]byte, error) {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, errNotIntact
	}
	defer func() { _ = root.Close() }()
	// Checked before opening, like the original: opening a FIFO would block.
	info, err := root.Lstat(f.rel())
	if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size || f.Size > MaxBytes {
		return nil, errNotIntact
	}
	data, err := root.ReadFile(f.rel())
	if err != nil {
		return nil, errNotIntact
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.SHA256 {
		return nil, errNotIntact
	}
	return data, nil
}

var errNotIntact = errors.New("the saved attachment is missing or changed")

// Save stores the items under dataDir. Content already there is kept.
func Save(dataDir string, items []Item) (err error) {
	if len(items) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return errors.New("the attachments could not be saved")
	}
	defer func() { _ = root.Close() }()
	for _, item := range items {
		if err := save(root, item); err != nil {
			return &Error{Name: item.Name, Reason: "it could not be saved"}
		}
	}
	return nil
}

func save(root *os.Root, item Item) error {
	rel := item.rel()
	if old, err := root.ReadFile(rel); err == nil && bytes.Equal(old, item.data) {
		return nil
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o700); err != nil {
		return err
	}
	// Written aside, then renamed, so that a crash leaves no partial file.
	// Its own name, because runs can save the same content at once.
	tmp := rel + "." + rand.Text() + ".partial"
	err := root.WriteFile(tmp, item.data, 0o600)
	if err == nil {
		err = root.Rename(tmp, rel)
	}
	if err != nil {
		_ = root.Remove(tmp) // the write error is the one to report
	}
	return err
}
