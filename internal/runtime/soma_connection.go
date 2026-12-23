package runtime

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/config"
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
	Token    string `json:"token,omitempty"`
	// TokenID names the token at Soma, to revoke it. Scope is what the token
	// is limited to; it is "" for one with full access, from before scopes.
	TokenID string `json:"token_id,omitempty"`
	Scope   string `json:"scope,omitempty"`
	User    string `json:"user,omitempty"`
	// Upstream and Model are the target chosen for new work, or "" to follow
	// the account's preferences. Effort is chosen with them, or "".
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// A connection by delegated enrollment (version 2) has no token. KeyRef
	// names the protected key in the embedder's custody; Thumbprint pins it.
	// RegistrationID names the registration at Soma, to revoke it, and
	// CredentialExpiresAt ends it (Unix seconds, zero for durable). Readers
	// of version 1 refuse such a file rather than use another credential.
	KeyRef              string `json:"key_ref,omitempty"`
	Thumbprint          string `json:"thumbprint,omitempty"`
	RegistrationID      string `json:"registration_id,omitempty"`
	CredentialExpiresAt int64  `json:"credential_expires_at,omitempty"`
}

// keyed reports whether c authenticates with a registered key.
func (c somaConnection) keyed() bool { return c.KeyRef != "" }

// valid checks the credential fields of a version.
func (c somaConnection) valid() bool {
	switch c.Version {
	case 1:
		return c.KeyRef == "" && c.Thumbprint == "" && c.RegistrationID == "" &&
			inference.ValidateConnection(inference.Config{Endpoint: c.Endpoint, Token: c.Token}) == nil
	case 2:
		return c.Token == "" && c.TokenID == "" && c.Scope == inference.ScopeInference && keyRef(c.KeyRef) && safeRef(c.RegistrationID) &&
			inference.CheckThumbprint(c.Thumbprint) && c.CredentialExpiresAt >= 0 &&
			inference.CheckEndpoint(c.Endpoint) == nil && strings.HasPrefix(c.Endpoint, "https://")
	}
	return false
}

// keyRef checks an embedder's key reference: opaque, printable, bounded.
func keyRef(s string) bool {
	return s != "" && len(s) <= 512 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// safeRef checks a Soma ID that becomes a path segment.
func safeRef(s string) bool {
	return s != "" && len(s) <= 512 && strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r == '/' || unicode.IsControl(r) }) < 0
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
	if err != nil || json.Unmarshal(data, &c) != nil || !c.valid() ||
		(c.Upstream == "") != (c.Model == "") || strings.IndexFunc(c.Upstream+c.Model, unicode.IsControl) >= 0 ||
		c.Effort != "" && (c.Model == "" || c.Effort != EffortDefault && !slices.Contains(config.Efforts, c.Effort)) {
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
	if c.keyed() {
		c.Version = 2
	}
	return writePrivate(dataDir, somaConnectionFile, c)
}

// writePrivate replaces the file name in dataDir with v as JSON.
func writePrivate(dataDir, name string, v any) error {
	data, err := json.Marshal(v)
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
	return os.Rename(f.Name(), filepath.Join(dataDir, name))
}
