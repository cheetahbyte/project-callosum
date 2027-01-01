package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

// Tool holds the session's MCP servers. The model reaches their tools only
// from codemode scripts, through the codemode.Remote methods.
type Tool struct {
	root     string
	disabled []ServerConfig
	cwd      string

	// session marks servers from NewSession: no file is read or written.
	session      bool
	changed      func()
	unauthorized func(server string)

	mu       sync.Mutex
	servers  []*server // replaced, never changed in place, by SetServers
	byName   map[string]*server
	listed   map[string][]entry
	byMapped map[string]entry

	closing sync.WaitGroup // servers that SetServers retired, still closing
}

// serverList returns the current servers that are not turned off for the
// session: the ones scripts may reach.
func (t *Tool) serverList() []*server {
	var out []*server
	for _, s := range t.allServers() {
		s.state.Lock()
		off := s.off
		s.state.Unlock()
		if !off {
			out = append(out, s)
		}
	}
	return out
}

// allServers returns the current servers, those turned off too; the slice
// is not changed later.
func (t *Tool) allServers() []*server {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.servers
}

// New returns the servers in <root>/mcp.json, or nil when the file names
// none, with warnings about the file. Nothing is started or connected until
// a script uses a server or Connect is called. changed, when set, is called
// whenever what Snapshot shows changes, on the goroutine that caused it, and
// must not block.
func New(root string, changed func()) (*Tool, []string) {
	cfgs, warnings := LoadAll(root)
	if len(cfgs) == 0 {
		return nil, warnings
	}
	t := &Tool{root: root, byName: map[string]*server{}, listed: map[string][]entry{}, byMapped: map[string]entry{}}
	for _, c := range cfgs {
		if c.Disabled {
			t.disabled = append(t.disabled, c)
			continue
		}
		s := &server{cfg: c, root: root, auth: authorizerFor(root), changed: changed}
		t.servers = append(t.servers, s)
		t.byName[c.Name] = s
	}
	return t, warnings
}

// Enabled reports whether any server is enabled in the configuration.
func (t *Tool) Enabled() bool { return len(t.allServers()) > 0 }

// Close stops every server that was started.
func (t *Tool) Close() {
	var wg sync.WaitGroup
	for _, s := range t.allServers() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.close()
		}()
	}
	wg.Wait()
	t.closing.Wait()
}

func (t *Tool) failure(s *server, err error) string {
	name := s.cfg.Name
	var ae *AuthError
	switch {
	case errors.As(err, &ae) && t.session:
		return fmt.Sprintf("Server %q rejected its access token (HTTP 401). The client has to supply a new token.", name)
	case errors.As(err, &ae):
		if hasHeader(s.cfg.Headers, "Authorization") {
			return fmt.Sprintf("Server %q rejected the Authorization header from mcp.json (HTTP 401). The user has to fix the header.", name)
		}
		return fmt.Sprintf("Server %q requires authorization (HTTP 401). Ask the user to run `axon mcp login %s` in a terminal, then try again.", name, name)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("Server %q did not answer in time.", name)
	case errors.Is(err, context.Canceled):
		return "Cancelled."
	}
	return fmt.Sprintf("Server %q failed: %v", name, err)
}

func score(words []string, t ToolInfo) int {
	name, desc := strings.ToLower(t.Name), strings.ToLower(t.Description+" "+t.Title)
	n := 0
	for _, w := range words {
		if strings.Contains(name, w) {
			n += 2
		}
		if strings.Contains(desc, w) {
			n++
		}
	}
	return n
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}

func convert(env core.ToolEnv, res CallResult) core.ToolResult {
	var text []string
	var images []core.Block
	for _, c := range res.Content {
		switch c.Type {
		case "text":
			text = append(text, c.Text)
		case "image":
			if b, note := image(env, c); note != "" {
				text = append(text, note)
			} else {
				images = append(images, b)
			}
		case "audio":
			text = append(text, "[audio content omitted: "+c.MIMEType+"]")
		case "resource":
			switch {
			case c.Resource != nil && c.Resource.Text != "":
				text = append(text, c.Resource.Text)
			case c.Resource != nil:
				text = append(text, "[binary resource omitted: "+c.Resource.URI+"]")
			}
		case "resource_link":
			text = append(text, "[resource: "+c.URI+"]")
		}
	}
	if len(text) == 0 && len(images) == 0 && len(res.StructuredContent) > 0 {
		text = append(text, string(res.StructuredContent))
	}
	if len(text) == 0 && len(images) == 0 {
		text = append(text, "(no output)")
	}
	out := limited(strings.Join(text, "\n"))
	if len(text) == 0 {
		out.Blocks = nil
	}
	out.Blocks = append(out.Blocks, images...)
	return out
}

var imageExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

func image(env core.ToolEnv, c Content) (core.Block, string) {
	ext, ok := imageExt[strings.ToLower(c.MIMEType)]
	if !ok {
		return core.Block{}, "[image omitted: unsupported type " + c.MIMEType + "]"
	}
	data, err := base64.StdEncoding.DecodeString(c.Data)
	if err != nil {
		return core.Block{}, "[image omitted: invalid data]"
	}
	if env.Blobs == nil {
		return core.Block{}, "[image omitted: no blob store]"
	}
	name, err := env.Blobs.Put(data, ext)
	if err != nil {
		return core.Block{}, "[image omitted: " + err.Error() + "]"
	}
	return core.Block{Type: core.BlockImage, MIME: strings.ToLower(c.MIMEType), Blob: name}, ""
}

// limited applies the output limits of the other tools; the model cannot
// page through a call, so it is told to narrow it.
func limited(s string) core.ToolResult {
	r := truncate.Head(s, truncate.MaxLines, truncate.MaxBytes)
	if !r.Truncated {
		return core.TextResult(s)
	}
	text := r.Text
	if text == "" {
		cut := truncate.MaxBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		text = s[:cut]
	}
	return core.TextResult(fmt.Sprintf("%s\n\n[Output truncated to %s of %s. Narrow the request to see the rest.]",
		text, truncate.FormatSize(int64(len(text))), truncate.FormatSize(int64(len(s)))))
}
