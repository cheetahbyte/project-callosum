package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

type config struct {
	path     string
	Projects []string `json:"projects"`
	Pinned   []string `json:"pinned"`
	Project  string   `json:"project"`
	Upstream string   `json:"upstream"`
	Model    string   `json:"model"`
	Effort   string   `json:"effort"`
}

func configPath() (string, error) {
	if path := os.Getenv("CALLOSUM_DESKTOP_CONFIG"); path != "" {
		return path, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Callosum", "desktop.json"), nil
}

func loadConfig(path string) (*config, error) {
	cfg := &config{path: path}
	data, err := os.ReadFile(path) //nolint:gosec // The user's own settings file.
	if errors.Is(err, fs.ErrNotExist) {
		cfg.Projects = previousProjects()
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// previousProjects reads, without changing them, the projects of the SwiftUI app.
func previousProjects() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	plist := filepath.Join(home, "Library", "Preferences", "CallosumDesktop.plist")
	out, err := exec.Command("/usr/bin/plutil", "-extract", "projects", "json", "-o", "-", plist).Output() //nolint:gosec,noctx // Fixed program and a path below the user's home; a short local read at launch.
	if err != nil {
		return nil
	}
	var projects []string
	if json.Unmarshal(out, &projects) != nil {
		return nil
	}
	return projects
}

func (c *config) save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	next := c.path + ".new"
	if err = os.WriteFile(next, data, 0o600); err != nil {
		return err
	}
	return os.Rename(next, c.path)
}

func (c *config) addProject(dir string) {
	if !slices.Contains(c.Projects, dir) {
		c.Projects = append(c.Projects, dir)
	}
}

func (c *config) togglePin(id string) {
	if i := slices.Index(c.Pinned, id); i >= 0 {
		c.Pinned = slices.Delete(c.Pinned, i, i+1)
		return
	}
	c.Pinned = append(c.Pinned, id)
}
