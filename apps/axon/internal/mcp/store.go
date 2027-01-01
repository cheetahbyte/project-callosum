package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Credentials are the OAuth client and tokens of one HTTP server, stored
// under its name in <root>/mcp-auth.json. No token is ever put into an
// error or any other output.
type Credentials struct {
	URL           string `json:"url"` // the server the tokens are for
	TokenEndpoint string `json:"tokenEndpoint"`
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret,omitempty"`
	Access        string `json:"access"`
	Refresh       string `json:"refresh,omitempty"`
	Expires       int64  `json:"expires,omitempty"` // Unix milliseconds; 0 when unknown
}

func authPath(root string) string { return filepath.Join(root, "mcp-auth.json") }

func readAuth(root string) (map[string]Credentials, error) {
	all := map[string]Credentials{}
	data, err := os.ReadFile(authPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", authPath(root), err)
	}
	if all == nil {
		all = map[string]Credentials{}
	}
	return all, nil
}

// LoadCredentials returns the stored credentials of a server, when they
// belong to url. It takes no lock: the file is only replaced by a rename.
func LoadCredentials(root, name, url string) (Credentials, bool, error) {
	all, err := readAuth(root)
	if err != nil {
		return Credentials{}, false, err
	}
	c, ok := all[name]
	if !ok || c.URL != url || c.Access == "" {
		return Credentials{}, false, nil
	}
	return c, true, nil
}

// updateCredentials applies change to the file under an exclusive lock held
// across processes, so concurrent axon processes keep each other's entries.
func updateCredentials(root string, change func(all map[string]Credentials) error) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, "mcp-auth.lock"), os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("locking %s: %w", lock.Name(), err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()
	return updateLocked(root, change)
}

func updateLocked(root string, change func(all map[string]Credentials) error) error {
	all, err := readAuth(root)
	if err != nil {
		return err
	}
	if err := change(all); err != nil {
		return err
	}
	data, err := json.MarshalIndent(all, "", "  ") // #nosec G117 -- client secret is persisted by design for OAuth refresh
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(root, ".mcp-auth-*.json")
	if err != nil {
		return err
	}
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(append(data, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), authPath(root))
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("saving %s: %w", authPath(root), err)
	}
	return nil
}
