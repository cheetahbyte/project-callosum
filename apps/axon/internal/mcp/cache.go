package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func toolCachePath(root, server string) (string, error) {
	if server == "" || strings.ContainsAny(server, `/\`) || server == "." || server == ".." {
		return "", fmt.Errorf("server name %q cannot name a cache file", server)
	}
	return filepath.Join(root, "cache", "mcp", server+".json"), nil
}

// ReadToolCache returns the tool list last written for a server. A missing or
// unreadable file gives false.
func ReadToolCache(root, server string) ([]ToolInfo, bool) {
	path, err := toolCachePath(root, server)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, false
	}
	var file struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(data, &file); err != nil || file.Tools == nil {
		return nil, false
	}
	return file.Tools, true
}

// WriteToolCache writes the list through a temporary file and a rename, and
// leaves the file alone when it already holds the same list.
func WriteToolCache(root, server string, tools []ToolInfo) error {
	path, err := toolCachePath(root, server)
	if err != nil {
		return err
	}
	if tools == nil {
		tools = []ToolInfo{}
	}
	data, err := json.MarshalIndent(struct {
		Tools []ToolInfo `json:"tools"`
	}{tools}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) { // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tools-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
