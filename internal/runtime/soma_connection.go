package runtime

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	// somaConnectionFile holds the Soma sign-in of a data directory's owner,
	// token included. Only its owner can read it.
	somaConnectionFile = "soma.json"
	maxSomaConnection  = 64 << 10
)

// errSomaConnection never quotes the file. The runtime refuses to work
// rather than use another credential in place of a damaged one.
var errSomaConnection = errors.New("the saved Soma connection (soma.json in the data directory) is damaged or accessible to other users; connect Soma again")

// somaConnection is one Soma sign-in. The token is only ever sent to
// Endpoint. It has no String method and must not be logged or returned.
type somaConnection struct {
	Version  int    `json:"version"`
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	User     string `json:"user,omitempty"`
	// Upstream and Model are the target chosen for new work, or "".
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
}

// readSomaConnection returns the connection of dataDir, or nil when there is
// none. It is read for every operation, so that a new sign-in applies at once.
func readSomaConnection(dataDir string) (*somaConnection, error) {
	if !filepath.IsAbs(dataDir) {
		return nil, nil //nolint:nilnil // No data directory holds no connection; other operations report it.
	}
	path := filepath.Join(dataDir, somaConnectionFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // Absence is the normal state of a runtime configured otherwise.
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > maxSomaConnection {
		return nil, errSomaConnection
	}
	data, err := os.ReadFile(path) //nolint:gosec // The path is the fixed connection file of the data directory.
	var c somaConnection
	if err != nil || json.Unmarshal(data, &c) != nil || c.Version != 1 ||
		inference.ValidateConnection(inference.Config{Endpoint: c.Endpoint, Token: c.Token}) != nil ||
		(c.Upstream == "") != (c.Model == "") || strings.IndexFunc(c.Upstream+c.Model, unicode.IsControl) >= 0 {
		return nil, errSomaConnection
	}
	return &c, nil
}

// writeSomaConnection replaces the connection of dataDir in one step, so
// that a crash leaves the old or the new one.
func writeSomaConnection(dataDir string, c somaConnection) error {
	if !filepath.IsAbs(dataDir) {
		return ErrNoDataDir
	}
	c.Version = 1
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dataDir, ".soma-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // absent after the rename
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dataDir, somaConnectionFile))
}
