package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoConnection indicates that no Soma connection has been configured.
var ErrNoConnection = errors.New("no Soma connection configured: run axon login")

type connection struct {
	URL          string `json:"url"`
	Token        string `json:"token"`
	DefaultModel string `json:"defaultModel,omitempty"`
}

func (c connection) validate() error {
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("soma URL must be an HTTP(S) server URL without credentials, query, or fragment")
	}
	// Soma interprets a leading dollar sign as an environment variable reference.
	if c.Token == "" || strings.HasPrefix(c.Token, "$") || strings.ContainsAny(c.Token, " \t\n\r") {
		return errors.New("invalid Soma bearer token")
	}
	return nil
}

func loadConnection(root string) (connection, error) {
	var c connection
	b, err := os.ReadFile(filepath.Join(root, "connection.json")) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if errors.Is(err, os.ErrNotExist) {
		return c, ErrNoConnection
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, errors.New("invalid connection.json")
	}
	return c, nil
}

// SaveConnection replaces the login and its fallback model together. The
// temporary file has mode 0600, even when replacing a less private file.
func SaveConnection(root, url, token, defaultModel string) error {
	c := connection{url, token, defaultModel}
	if err := c.validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(root, ".connection-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(c)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(root, "connection.json"))
}
