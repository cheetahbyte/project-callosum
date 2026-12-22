package desktop

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// EvidenceVersion is the version of EvidenceView's JSON.
const EvidenceVersion = 1

// evidenceDir holds one private directory per run, with one PNG per operation.
const evidenceDir = "screenshots"

const pngSignature = "\x89PNG\r\n\x1a\n"

// ErrNoEvidence reports that a run has no intact screenshot of an operation.
var ErrNoEvidence = errors.New("no such screenshot")

var errEvidenceStore = errors.New("the screenshot could not be saved")

// EvidenceView lists the saved screenshots of one run, oldest first.
type EvidenceView struct {
	Version     int        `json:"version"`
	RunID       string     `json:"run_id"`
	Screenshots []Evidence `json:"screenshots"`
}

// Evidence describes one screenshot, without a path.
type Evidence struct {
	OperationID string    `json:"operation_id"`
	Size        int64     `json:"size"`
	CapturedAt  time.Time `json:"captured_at"`
}

// SaveEvidence keeps the screenshot operationID took in runID, privately under
// dataDir. It never replaces one. The caller skips it for an ephemeral run.
func SaveEvidence(dataDir, runID, operationID string, png []byte) (err error) {
	switch {
	case !filepath.IsAbs(dataDir):
		return errors.New("the data directory must be absolute")
	case !validSegment(runID) || !validSegment(operationID):
		return errors.New("the screenshot has no valid run and operation")
	case !validPNG(png):
		return errors.New("the screenshot is not a PNG within the size limit")
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return errEvidenceStore
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Join(evidenceDir, runID)
	for _, d := range []string{evidenceDir, dir} {
		if mkErr := root.Mkdir(d, 0o700); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) || !privateDir(root, d) {
			return errEvidenceStore
		}
	}
	name := filepath.Join(dir, operationID+".png")
	// Readers see only a complete file; Link refuses an existing one.
	temp := name + ".tmp"
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errEvidenceStore
	}
	defer func() { _ = root.Remove(temp) }()
	_, writeErr := f.Write(png)
	if errors.Join(writeErr, f.Sync(), f.Close()) != nil || root.Link(temp, name) != nil {
		return errEvidenceStore
	}
	return nil
}

// ListEvidence lists the screenshots of exactly runID. The caller decides
// whether its client may see that run.
func ListEvidence(dataDir, runID string) (EvidenceView, error) {
	view := EvidenceView{Version: EvidenceVersion, RunID: runID, Screenshots: []Evidence{}}
	if !validSegment(runID) {
		return view, ErrNoEvidence
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return view, errors.New("the screenshots could not be read")
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Join(evidenceDir, runID)
	if _, err = root.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return view, nil
	}
	if !privateDir(root, evidenceDir) || !privateDir(root, dir) {
		return view, errors.New("the screenshots could not be read")
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return view, errors.New("the screenshots could not be read")
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".png")
		info, infoErr := e.Info()
		if !ok || !validSegment(id) || infoErr != nil || !info.Mode().IsRegular() || info.Size() > MaxScreenshot {
			continue
		}
		view.Screenshots = append(view.Screenshots, Evidence{OperationID: id, Size: info.Size(), CapturedAt: info.ModTime().UTC()})
	}
	slices.SortStableFunc(view.Screenshots, func(a, b Evidence) int { return a.CapturedAt.Compare(b.CapturedAt) })
	return view, nil
}

// ReadEvidence returns the PNG that exactly operationID took in runID, or
// ErrNoEvidence.
func ReadEvidence(dataDir, runID, operationID string) ([]byte, error) {
	if !validSegment(runID) || !validSegment(operationID) {
		return nil, ErrNoEvidence
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, ErrNoEvidence
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Join(evidenceDir, runID)
	name := filepath.Join(dir, operationID+".png")
	if !privateDir(root, evidenceDir) || !privateDir(root, dir) {
		return nil, ErrNoEvidence
	}
	// Checked before opening: opening a FIFO would block.
	if info, statErr := root.Lstat(name); statErr != nil || !info.Mode().IsRegular() {
		return nil, ErrNoEvidence
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrNoEvidence
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxScreenshot+1))
	if err != nil || !validPNG(data) {
		return nil, ErrNoEvidence
	}
	return data, nil
}

func validPNG(data []byte) bool {
	return len(data) <= MaxScreenshot && bytes.HasPrefix(data, []byte(pngSignature))
}

func privateDir(root *os.Root, name string) bool {
	info, err := root.Lstat(name)
	return err == nil && info.IsDir() && info.Mode().Perm()&0o077 == 0
}

// validSegment accepts one path element of letters, digits, "-" and "_".
func validSegment(id string) bool {
	return id != "" && len(id) <= 128 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}
