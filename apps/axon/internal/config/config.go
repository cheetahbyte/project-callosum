package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Root returns the Axon home directory, honoring AXON_HOME when set.
func Root() string {
	if dir := os.Getenv("AXON_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".axon"
	}
	return filepath.Join(home, ".axon")
}

// Settings holds Axon preferences read from settings.json.
type Settings struct {
	StatusLine   []string `json:"statusLine"`
	ShowThinking *bool    `json:"showThinking"`
	Header       *bool    `json:"header"`    // nil shows the start header
	Highlight    *bool    `json:"highlight"` // nil colors fenced code
	Mermaid      *bool    `json:"mermaid"`   // nil draws mermaid fences
	Links        *bool    `json:"links"`     // nil draws links as hyperlinks
	Images       *bool    `json:"images"`    // nil draws local images in capable terminals
	Mouse        *bool    `json:"mouse"`     // nil reports the mouse wheel for scrolling
	Icons        string   `json:"icons"`     // "nerd" or "none" (default)
	Theme        string   `json:"theme"`     // "auto" (default), "light", or "dark"
	Accent       string   `json:"accent"`    // "#RRGGBB"; default a soft violet
	RunSummary   *bool    `json:"runSummary"`
}

// LoadSettings reads settings.json from the config root without loading
// models, auth, or provider catalogs.
func LoadSettings() (string, Settings, error) {
	root := Root()
	var settings Settings
	if err := readJSON(filepath.Join(root, "settings.json"), &settings); err != nil {
		return "", Settings{}, err
	}
	return root, settings, nil
}

// readJSON leaves v unchanged when the file does not exist.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
