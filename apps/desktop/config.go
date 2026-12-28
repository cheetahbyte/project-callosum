package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type config struct {
	path       string
	Projects   []string `json:"projects"`
	Pinned     []string `json:"pinned"`
	Project    string   `json:"project"`
	Upstream   string   `json:"upstream"`
	Model      string   `json:"model"`
	Effort     string   `json:"effort"`
	Expanded   []string `json:"expanded"`
	Appearance string   `json:"appearance,omitempty"` // system, light or dark
	Silent     bool     `json:"silent,omitempty"`
	// SilentAssistants is nil until it was set apart from Silent.
	SilentAssistants *bool `json:"silent_assistants,omitempty"`
	KeepAwake        bool  `json:"keep_awake,omitempty"`
	HideSummary      bool  `json:"hide_summary,omitempty"`
	OpaqueSidebar    bool  `json:"opaque_sidebar,omitempty"`
	StillAvatars     bool  `json:"still_avatars,omitempty"`
	// Hosts are the paired hosts. Their credentials are in the Keychain.
	Hosts []hostConfig `json:"hosts"`
	// Destinations are where new chats live and work, by project folder. The one
	// of "" is for all others.
	Destinations map[string]destination `json:"destinations,omitempty"`
	// AssistantModels are the models of assistants' main chats by assistant key.
	AssistantModels map[string]modelChoice `json:"assistant_models"`
	// Seen is the last reply seen in each assistant's main chat.
	Seen map[string]string `json:"seen"`
	// MenuBar is nil until the settings of the SwiftUI app were taken over.
	MenuBar *menuBarConfig `json:"menu_bar"`
}

type menuBarConfig struct {
	Hidden      bool   `json:"hidden,omitempty"`
	Assistant   string `json:"assistant,omitempty"` // an assistant key, or "" for the first of this Mac
	StartHidden bool   `json:"start_hidden,omitempty"`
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
		previousSetting("projects", "json", &cfg.Projects)
		cfg.complete()
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	cfg.complete()
	return cfg, nil
}

func (c *config) complete() {
	if c.AssistantModels == nil {
		c.AssistantModels = map[string]modelChoice{}
		previousSetting("assistantModelChoices", "raw", &c.AssistantModels)
	}
	if c.Hosts == nil {
		c.Hosts = []hostConfig{}
		names := map[string]string{}
		previousSetting("personalHostNames", "json", &names)
		for _, address := range slices.Sorted(maps.Keys(names)) {
			c.Hosts = append(c.Hosts, hostConfig{Address: address, Name: names[address]})
		}
	}
	if c.Seen == nil {
		c.Seen = map[string]string{}
	}
	if c.MenuBar == nil {
		shown, starts := "true", "false"
		c.MenuBar = &menuBarConfig{}
		previousSetting("showsMenuBarItem", "text", &shown)
		previousSetting("startsInMenuBar", "text", &starts)
		previousSetting("menuBarAssistant", "text", &c.MenuBar.Assistant)
		c.MenuBar.Hidden, c.MenuBar.StartHidden = !settingOn(shown), settingOn(starts)
		c.MenuBar.Assistant = strings.TrimPrefix(c.MenuBar.Assistant, "host:")
	}
}

func settingOn(text string) bool { return text == "true" || text == "1" }

func (c *config) previousSomaServer() string {
	var server string
	previousSetting("somaServer", "text", &server)
	return server
}

// previousSetting reads, without changing it, a setting of the SwiftUI app.
// Raw data is base64, and text a plain string. A missing setting leaves value alone.
func previousSetting(key, format string, value any) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	plist := filepath.Join(home, "Library", "Preferences", "CallosumDesktop.plist")
	raw := format
	if format == "text" {
		raw = "raw"
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", key, raw, "-o", "-", plist).Output() //nolint:gosec,noctx // Fixed program and keys and a path below the user's home; a short local read at launch.
	if err != nil {
		return
	}
	if text, ok := value.(*string); ok && format == "text" {
		*text = strings.TrimSpace(string(out))
		return
	}
	if format == "raw" {
		if out, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(out))); err != nil {
			return
		}
	}
	_ = json.Unmarshal(out, value)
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

func toggled(list []string, item string) []string {
	if i := slices.Index(list, item); i >= 0 {
		return slices.Delete(slices.Clone(list), i, i+1)
	}
	return append(slices.Clone(list), item)
}
