package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	maxAxonFileBytes  = 1 << 20
	maxShownNameBytes = 64
)

var axonEnvironment = []string{"HOME", "USER", "LOGNAME", "LANG", "TMPDIR"}

type axonServer struct {
	URL          string            `json:"url"`
	Command      string            `json:"command"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env"`
	Headers      map[string]string `json:"headers"`
	Transport    string            `json:"transport"`
	Type         string            `json:"type"`
	Enabled      *bool             `json:"enabled"`
	Exposure     *string           `json:"exposure"`
	ToolExposure json.RawMessage   `json:"toolExposure"`
}

func LoadAxon(root, workspace string) (defs []Definition, problems []string) {
	if !filepath.IsAbs(root) {
		return nil, []string{"the Axon home must be an absolute path"}
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		if err = checkOutsideWorkspace(workspace, filepath.Join(resolved, "mcp.json")); err != nil {
			return nil, []string{"no Axon MCP server is used, because the Axon home is inside the workspace or cannot be verified"}
		}
	}
	type source struct{ path, label string }
	var sources []source
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		sources = append(sources, source{filepath.Join(home, ".agents", "mcp.json"), "the shared mcp.json in ~/.agents"})
	}
	entries := map[string]json.RawMessage{}
	for _, from := range append(sources, source{filepath.Join(root, "mcp.json"), "mcp.json in the Axon home"}) {
		var config struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		raw, err := readAxonFile(from.path, workspace)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err == nil && json.Unmarshal(raw, &config) != nil:
			err = errors.New("the file is not valid JSON")
		}
		if err != nil {
			return nil, []string{fmt.Sprintf("no Axon MCP server is used, because %s was refused: %s", from.label, reasonOf(err))}
		}
		maps.Copy(entries, config.Servers)
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		def, enabled, err := axonDefinition(name, entries[name])
		if !enabled {
			continue
		}
		if !serverName.MatchString(name) {
			problems = append(problems, fmt.Sprintf("the Axon MCP server %q is not used: %s", name[:min(len(name), maxShownNameBytes)], reasonOf(err)))
			continue
		}
		if err != nil {
			def = Definition{Name: name, Unavailable: reasonOf(err)}
		} else if def.URL != "" && def.Headers.Get("Authorization") == "" {
			def.signIn = &axonSignIn{root: root, workspace: workspace, name: name, url: def.URL}
		}
		defs = append(defs, def)
	}
	return defs, problems
}

func reasonOf(err error) string {
	if refused, ok := errors.AsType[*DefinitionError](err); ok {
		return refused.Reason
	}
	return err.Error()
}

func readAxonFile(path, workspace string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, refuse("the file cannot be found")
	}
	if err = checkOutsideWorkspace(workspace, resolved); err != nil {
		return nil, err
	}
	return readOwned(resolved, maxAxonFileBytes)
}

func axonDefinition(name string, raw json.RawMessage) (def Definition, enabled bool, err error) {
	var s axonServer
	if json.Unmarshal(raw, &s) != nil {
		return def, true, refuse("its entry does not have the form Axon expects")
	}
	if s.Enabled != nil && !*s.Enabled {
		return def, false, nil
	}
	f, err := s.definition(name)
	if err != nil {
		return def, true, err
	}
	def, err = f.validate()
	if err != nil {
		return def, true, err
	}
	def.SHA256 = axonDigest(f)
	if f.URL == nil {
		def.userPATH = true
		for _, key := range axonEnvironment {
			if _, set := f.Env[key]; set {
				continue
			}
			if value, ok := os.LookupEnv(key); ok {
				def.Env = append(def.Env, key+"="+value)
			}
		}
	}
	return def, true, nil
}

func (s axonServer) definition(name string) (file, error) {
	kind := s.Transport
	if kind == "" {
		kind = s.Type
	}
	remote := kind == "http" || kind == "streamable-http" || kind == "streamableHttp"
	switch {
	case kind != "" && kind != "stdio" && !remote:
		return file{}, refuse("its transport is not supported")
	case kind == "stdio" && s.Command == "":
		return file{}, refuse("it needs a command")
	case len(s.ToolExposure) > 0 && string(s.ToolExposure) != "null":
		return file{}, refuse(`"toolExposure" is not supported, and ignoring it could show tools that Axon hides`)
	case s.Exposure != nil && !slices.Contains([]string{"codemode", "codemode-deferred", "direct", "deferred"}, *s.Exposure):
		return file{}, refuse(`its "exposure" hides it or is not supported`)
	}
	start, call := int(MaxStartTimeout/time.Second), int(MaxCallTimeout/time.Second)
	f := file{Name: &name, StartTimeoutSeconds: &start, CallTimeoutSeconds: &call}
	values := s.Headers
	if s.Command != "" && !remote {
		f.Command, f.Env, values = []string{s.Command}, s.Env, s.Env
		for _, arg := range s.Args {
			f.Command = append(f.Command, expandHome(arg))
		}
	} else {
		f.URL, f.Headers = &s.URL, s.Headers
	}
	for _, value := range values {
		if _, rest, found := strings.Cut(value, "${"); found && strings.Contains(rest, "}") {
			return file{}, refuse("it takes a value from Axon's environment with ${NAME}, which Callosum cannot read")
		}
	}
	return f, nil
}

func expandHome(arg string) string {
	if arg != "~" && !strings.HasPrefix(arg, homePrefix) {
		return arg
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return arg
	}
	return filepath.Join(home, arg[1:])
}

func axonDigest(f file) string {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode([]any{f.Name, f.Command, f.URL, slices.Sorted(maps.Keys(f.Env)), slices.Sorted(maps.Keys(f.Headers))})
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:])
}
