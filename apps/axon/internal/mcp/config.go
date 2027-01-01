// Package mcp is a client for Model Context Protocol servers and the single
// tool that gives the model access to them.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ServerConfig describes how to connect to an MCP server over HTTP or stdio.
type ServerConfig struct {
	Name    string
	URL     string // Streamable HTTP server
	Command string // stdio server
	Args    []string
	Env     map[string]string
	Headers map[string]string
	Roots   []string // directories a stdio server may ask for with roots/list

	Exposure     Exposure       // resolved default for the server; never empty
	ToolExposure []ExposureRule // in file order

	Disabled bool // "enabled": false; only LoadAll returns these
}

// Stdio reports whether the server is configured to run as a subprocess.
func (s ServerConfig) Stdio() bool { return s.Command != "" }

type rawServer struct {
	URL       string            `json:"url"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Headers   map[string]string `json:"headers"`
	Transport string            `json:"transport"`
	Type      string            `json:"type"`
	Enabled   *bool             `json:"enabled"`

	Exposure     *string         `json:"exposure"`
	ToolExposure json.RawMessage `json:"toolExposure"`
}

// LoadConfig reads ~/.agents/mcp.json and <root>/mcp.json. Entries in root
// replace shared entries with the same name, including disabled entries.
// Missing files are ignored; unreadable files and invalid entries produce
// warnings. Servers are sorted by name.
func LoadConfig(root string) ([]ServerConfig, []string) {
	return loadConfig(root, false)
}

// LoadAll is LoadConfig with the entries that have "enabled": false, marked
// Disabled, so that a report can list them. Their problems are not warned about.
func LoadAll(root string) ([]ServerConfig, []string) {
	return loadConfig(root, true)
}

func loadConfig(root string, withDisabled bool) ([]ServerConfig, []string) { //nolint:gocognit // legacy state machine kept intact
	paths := []string{filepath.Join(root, "mcp.json")}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append([]string{filepath.Join(home, ".agents", "mcp.json")}, paths...)
	}
	entries := map[string]json.RawMessage{}
	seen := map[string]bool{}
	var warnings []string
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			resolved = path
		}
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("MCP config skipped: %s: %v", path, err))
			continue
		}
		var file struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			warnings = append(warnings, fmt.Sprintf("MCP config skipped: %s: %v", path, err))
			continue
		}
		for name, raw := range file.Servers {
			entries[name] = raw
		}
	}
	var servers []ServerConfig
	for name, raw := range entries {
		var r rawServer
		if err := json.Unmarshal(raw, &r); err != nil {
			warnings = append(warnings, fmt.Sprintf("MCP server %q skipped: %v", name, err))
			continue
		}
		disabled := r.Enabled != nil && !*r.Enabled
		if disabled && !withDisabled {
			continue
		}
		warn := func(msg string) {
			if !disabled {
				warnings = append(warnings, msg)
			}
		}
		kind := r.Transport
		if kind == "" {
			kind = r.Type
		}
		switch {
		case kind == "sse":
			warn(fmt.Sprintf("MCP server %q skipped: the legacy SSE transport is not supported", name))
			continue
		case kind != "" && kind != "stdio" && kind != "http" && kind != "streamable-http" && kind != "streamableHttp":
			warn(fmt.Sprintf("MCP server %q skipped: unknown transport %q", name, kind))
			continue
		case r.Command == "" && r.URL == "", kind == "stdio" && r.Command == "":
			warn(fmt.Sprintf("MCP server %q skipped: it needs a command or a url", name))
			continue
		}
		s := ServerConfig{Name: name, Env: map[string]string{}, Headers: map[string]string{}, Disabled: disabled, Exposure: Codemode}
		if r.Exposure != nil {
			e, ok := parseExposure(*r.Exposure)
			if !ok {
				warn(fmt.Sprintf("MCP server %q: unknown exposure %q, using codemode", name, *r.Exposure))
			}
			s.Exposure = e
		}
		if len(r.ToolExposure) > 0 && string(r.ToolExposure) != "null" {
			rules, ws, err := parseToolExposure(name, r.ToolExposure)
			if err != nil {
				warn(fmt.Sprintf("MCP server %q: toolExposure ignored: %v", name, err))
			} else {
				s.ToolExposure = rules
				for _, w := range ws {
					warn(w)
				}
			}
		}
		if r.Command != "" && kind != "http" && kind != "streamable-http" && kind != "streamableHttp" {
			s.Command = expandHome(r.Command)
			for _, a := range r.Args {
				s.Args = append(s.Args, expandHome(a))
			}
			for k, v := range r.Env {
				s.Env[k] = expandEnv(v)
			}
		} else {
			s.URL = r.URL
			for k, v := range r.Headers {
				s.Headers[k] = expandEnv(v)
			}
		}
		servers = append(servers, s)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	sort.Strings(warnings)
	return servers, warnings
}

// expandEnv replaces ${NAME} with the environment variable, or "" when unset.
func expandEnv(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := strings.IndexByte(s[i:], '}')
		if j < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(os.Getenv(s[i+2 : i+j]))
		s = s[i+j+1:]
	}
}

func expandHome(s string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, s[1:])
		}
	}
	return s
}
