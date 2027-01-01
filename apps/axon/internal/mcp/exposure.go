package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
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
