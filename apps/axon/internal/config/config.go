package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/axon/internal/core"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

// DefaultContextWindow is the fallback context window size in tokens.
const DefaultContextWindow = somaconfig.DefaultContextWindow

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

// ModelInfo describes a model and its capabilities.
type ModelInfo = somaconfig.ModelInfo

// ProviderConfig holds the configuration for a model provider.
type ProviderConfig = somaconfig.ProviderConfig

// Settings holds Axon preferences read from settings.json.
type Settings struct {
	DefaultModel       string            `json:"defaultModel"`       // "provider/model"
	DefaultLeadModel   string            `json:"defaultLeadModel"`   // new subagents with can_delegate
	DefaultWorkerModel string            `json:"defaultWorkerModel"` // other new subagents
	DefaultThinking    string            `json:"defaultThinking"`
	EnabledModels      []string          `json:"enabledModels"`
	Bash               core.BashSettings `json:"bash"`
	StatusLine         []string          `json:"statusLine"`
	ShowThinking       *bool             `json:"showThinking"`
	Header             *bool             `json:"header"`    // nil shows the start header
	Highlight          *bool             `json:"highlight"` // nil colors fenced code
	Mermaid            *bool             `json:"mermaid"`   // nil draws mermaid fences
	Links              *bool             `json:"links"`     // nil draws links as hyperlinks
	Images             *bool             `json:"images"`    // nil draws local images in capable terminals
	Mouse              *bool             `json:"mouse"`     // nil reports the mouse wheel for scrolling
	Icons              string            `json:"icons"`     // "nerd" or "none" (default)
	Theme              string            `json:"theme"`     // "auto" (default), "light", or "dark"
	Accent             string            `json:"accent"`    // "#RRGGBB"; default a soft violet
	Search             string            `json:"search"`    // "auto" (default), "fsearch", or "builtin"
	RunSummary         *bool             `json:"runSummary"`
	ChangeDirectory    bool              `json:"changeDirectory"`
	CDSearchRoot       string            `json:"cdSearchRoot"`
	Codemode           *bool             `json:"codemode"`   // nil offers codemode when an MCP server exposes tools to scripts
	Subagents          *bool             `json:"subagents"`  // nil offers the subagent tools
	AgentNames         []string          `json:"agentNames"` // names subagents are shown under; empty uses the built-in list
	Paths              struct {
		Skills  []string `json:"skills"`
		Agents  []string `json:"agents"`
		Prompts []string `json:"prompts"`
	} `json:"paths"`
	Context ContextSettings `json:"context"`
	Check   CheckSettings   `json:"check"`
	Nudges  NudgeSettings   `json:"nudges"`
}

// NudgeSettings tune the reminders that keep the model moving.
type NudgeSettings struct {
	ReadOnlyStreak *int `json:"readOnlyStreak"` // nil: 25; 0 turns the reminder off
}

// Streak is the read-only streak length that gets a reminder; 0 is off.
func (n NudgeSettings) Streak() int {
	if n.ReadOnlyStreak == nil {
		return 25
	}
	return max(*n.ReadOnlyStreak, 0)
}

// CheckSettings limit the completion gate; zero means the default.
type CheckSettings struct {
	MaxAttempts int `json:"maxAttempts"` // failed gates per pending work; default 3
	Timeout     int `json:"timeout"`     // seconds; default 600
}

// WithDefaults returns c with every zero or negative field set to its default.
func (c CheckSettings) WithDefaults() CheckSettings {
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 3
	}
	if c.Timeout <= 0 {
		c.Timeout = 600
	}
	return c
}

// ContextSettings are the thresholds of collapsing and compaction; zero
// means the default.
type ContextSettings struct {
	CollapsePercent   int `json:"collapsePercent"`   // default 75; 100 or more turns collapsing off
	CollapseKeepTurns int `json:"collapseKeepTurns"` // default 8
	CollapseMinBytes  int `json:"collapseMinBytes"`  // default 2048
	ReserveTokens     int `json:"reserveTokens"`     // default 16384
	KeepRecentTokens  int `json:"keepRecentTokens"`  // default 20000
}

// WithDefaults returns c with every zero field set to its default.
func (c ContextSettings) WithDefaults() ContextSettings {
	def := func(v *int, d int) {
		if *v == 0 {
			*v = d
		}
	}
	def(&c.CollapsePercent, 75)
	def(&c.CollapseKeepTurns, 8)
	def(&c.CollapseMinBytes, 2048)
	def(&c.ReserveTokens, 16384)
	def(&c.KeepRecentTokens, 20000)
	return c
}

// Config combines Axon settings with the Soma model configuration.
type Config struct {
	*somaconfig.Config
	Root       string // Axon home; Config.Root is the Soma connection-specific catalog root.
	Settings   Settings
	discovered bool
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

// Load reads the configuration, using cached Soma discovery data when available.
func Load() (*Config, error) {
	return load(true)
}

// LoadFresh reloads settings and queries Soma live, bypassing and refreshing
// the local discovery cache.
func LoadFresh() (*Config, error) {
	return load(false)
}

func load(useCache bool) (*Config, error) {
	root, settings, err := LoadSettings()
	if err != nil {
		return nil, err
	}
	conn, err := loadConnection(root)
	if err != nil {
		return nil, err
	}
	var cfg *Config
	var ok bool
	if useCache {
		cfg, ok = loadCachedDiscovery(root, conn)
	}
	if !ok {
		cfg, err = discover(context.Background(), root, conn)
		if err != nil {
			return nil, err
		}
	}
	if settings.DefaultModel == "" {
		settings.DefaultModel = conn.DefaultModel
	}
	cfg.Settings = settings
	return cfg, nil
}

// Clone returns an independent copy of a discovered Config with settings
// re-read from disk, avoiding redundant network discovery on session switches.
// Returns nil when c cannot be cloned without reloading.
func (c *Config) Clone() *Config {
	if c == nil || !c.discovered || c.Config == nil {
		return nil
	}
	settings := c.Settings
	var fresh Settings
	if err := readJSON(filepath.Join(c.Root, "settings.json"), &fresh); err == nil {
		if fresh.DefaultModel == "" {
			if conn, err := loadConnection(c.Root); err == nil {
				fresh.DefaultModel = conn.DefaultModel
			}
		}
		settings = fresh
	}
	sc := &somaconfig.Config{
		Root:      c.Config.Root,
		Providers: maps.Clone(c.Providers),
	}
	return &Config{
		Config:     sc,
		Root:       c.Root,
		Settings:   settings,
		discovered: true,
	}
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
