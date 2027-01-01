package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Exposure specifies whether an MCP tool is available to codemode scripts.
type Exposure string

// Every MCP tool is reached from codemode scripts or not at all: no tool is
// declared to the model, and there is no model-facing mcp tool.
const (
	Codemode Exposure = "codemode"
	Hidden   Exposure = "hidden"
)

// ExposureRule assigns an exposure level to tools matching a pattern.
type ExposureRule struct {
	Pattern  string
	Exposure Exposure
}

// ExposureOf is the one exposure of a tool: an exact name, then the first
// matching pattern in file order, then the server's value.
func (c ServerConfig) ExposureOf(tool string) Exposure {
	for _, r := range c.ToolExposure {
		if !strings.Contains(r.Pattern, "*") && r.Pattern == tool {
			return r.Exposure
		}
	}
	for _, r := range c.ToolExposure {
		if strings.Contains(r.Pattern, "*") && matchPattern(r.Pattern, tool) {
			return r.Exposure
		}
	}
	if c.Exposure == "" {
		return Codemode
	}
	return c.Exposure
}

// MayHave reports from configuration alone whether some tool of the server
// can have exposure e.
func (c ServerConfig) MayHave(e Exposure) bool {
	server := c.Exposure
	if server == "" {
		server = Codemode
	}
	if server == e {
		return true
	}
	for _, r := range c.ToolExposure {
		if r.Exposure == e {
			return true
		}
	}
	return false
}

func matchPattern(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, last)
}

// parseExposure reads one exposure value. The values with which Pi and other
// clients declare a tool to the model, direct and deferred, are read as
// codemode, since axon reaches tools only from scripts. An unknown value
// gives Codemode and ok false.
func parseExposure(v string) (Exposure, bool) {
	switch v {
	case "hidden":
		return Hidden, true
	case "codemode", "codemode-deferred", "direct", "deferred":
		return Codemode, true
	}
	return Codemode, false
}

// parseToolExposure reads the toolExposure object keeping the order of its
// keys, which a Go map would lose.
func parseToolExposure(server string, raw json.RawMessage) ([]ExposureRule, []string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, fmt.Errorf("toolExposure must be an object")
	}
	var rules []ExposureRule
	var warnings []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return nil, nil, fmt.Errorf("toolExposure %q must be a string", k)
		}
		e, ok := parseExposure(v)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("MCP server %q: unknown exposure %q for %q, using codemode", server, v, k))
		}
		rules = append(rules, ExposureRule{Pattern: k.(string), Exposure: e})
	}
	return rules, warnings, nil
}
