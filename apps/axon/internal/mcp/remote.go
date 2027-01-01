package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/codemode"
	"github.com/cheetahbyte/axon/internal/core"
)

var _ codemode.Remote = (*Tool)(nil)

// entry is one tool of one server under its mapped name.
type entry struct {
	srv      *server
	info     ToolInfo
	mapped   string
	exposure Exposure
}

// SetCwd sets the directory stdio servers start in: the session directory,
// whatever the working directory of the call that starts them.
func (t *Tool) SetCwd(cwd string) { t.cwd = cwd }

// Offers reports from configuration alone whether some enabled server may
// have tools for scripts.
func (t *Tool) Offers() bool { return len(t.ServersWith(Codemode)) > 0 }

// ServersWith returns the names of the enabled servers that may have tools
// with exposure e, in file order.
func (t *Tool) ServersWith(e Exposure) []string {
	var names []string
	for _, s := range t.withExposure(e) {
		names = append(names, s.cfg.Name)
	}
	return names
}

func (t *Tool) withExposure(e Exposure) []*server {
	var out []*server
	for _, s := range t.serverList() {
		if t.may(s, e) {
			out = append(out, s)
		}
	}
	return out
}

func (t *Tool) may(s *server, e Exposure) bool { return s.cfg.MayHave(e) }

func (t *Tool) exposureOf(s *server, tool string) Exposure { return s.cfg.ExposureOf(tool) }

func (t *Tool) dir(_ string) string {
	return t.cwd
}

// searchWait is how long one server may take to answer within a search or a
// describe.
const searchWait = 10 * time.Second

// buildEntries gives each tool its mapped name and exposure.
func (t *Tool) buildEntries(s *server, tools []ToolInfo) []entry {
	originals := make([]string, len(tools))
	for i, tl := range tools {
		originals[i] = tl.Name
	}
	mapped := MappedNames(s.cfg.Name, originals)
	es := make([]entry, len(tools))
	for i, tl := range tools {
		es[i] = entry{s, tl, mapped[i], t.exposureOf(s, tl.Name)}
	}
	return es
}

// cachedEntries returns the server's tool entries when already listed in this
// session or available in the on-disk tool cache, without opening a connection.
func (t *Tool) cachedEntries(s *server) ([]entry, bool) {
	t.mu.Lock()
	es, ok := t.listed[s.cfg.Name]
	t.mu.Unlock()
	if ok {
		return es, true
	}
	if t.session {
		return nil, false
	}
	tools, ok := ReadToolCache(t.root, s.cfg.Name)
	if !ok {
		return nil, false
	}
	return t.buildEntries(s, tools), true
}

// known returns the tools of a server that are known without a connection:
// the list fetched in this session, or else the cache file.
func (t *Tool) known(s *server) []entry {
	es, _ := t.cachedEntries(s)
	return es
}

// entries lists a server's tools with their mapped names and exposure,
// connecting when the server was not listed yet.
func (t *Tool) entries(ctx context.Context, s *server, cwd string) ([]entry, error) {
	t.mu.Lock()
	es, ok := t.listed[s.cfg.Name]
	t.mu.Unlock()
	if ok {
		return es, nil
	}
	tools, err := s.list(ctx, t.dir(cwd))
	if err != nil {
		return nil, err
	}
	es = t.buildEntries(s, tools)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byName[s.cfg.Name] != s {
		return es, nil // replaced while listing: keep its tools out of the catalog
	}
	t.listed[s.cfg.Name] = es
	for _, e := range es {
		if _, dup := t.byMapped[e.mapped]; !dup {
			t.byMapped[e.mapped] = e
		}
	}
	return es, nil
}

// entriesWithin is entries with a limit on the wait; the attempt is given up
// when the limit passes, also while it waits for another caller's connection.
func (t *Tool) entriesWithin(ctx context.Context, s *server, cwd string, wait time.Duration) ([]entry, error) {
	if wait <= 0 {
		return t.entries(ctx, s, cwd)
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	type result struct {
		es  []entry
		err error
	}
	done := make(chan result, 1)
	go func() {
		es, err := t.entries(ctx, s, cwd)
		done <- result{es, err}
	}()
	select {
	case r := <-done:
		return r.es, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// unanswered words why a server gave no list, for a script.
func (t *Tool) unanswered(s *server, err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("MCP server %q did not answer within %d seconds", s.cfg.Name, int(searchWait/time.Second))
	}
	return "MCP server " + t.failure(s, err)
}

// candidates are the servers whose mapped names can start name.
func (t *Tool) candidates(name string) []*server {
	var out []*server
	for _, s := range t.serverList() {
		if strings.HasPrefix(name, "mcp__"+sanitizeName(s.cfg.Name)+"__") {
			out = append(out, s)
		}
	}
	return out
}

// reachable returns the entry for a mapped name unless the tool is hidden.
// It lists the one server the name belongs to when that server was not listed
// yet. err is set when a server that could own the name gave no list and no
// other did own it.
func (t *Tool) reachable(ctx context.Context, cwd, name string, wait time.Duration) (e entry, ok bool, err error) {
	for _, s := range t.candidates(name) {
		es, lerr := t.entriesWithin(ctx, s, cwd, wait)
		if lerr != nil {
			err = errors.New(t.unanswered(s, lerr))
			continue
		}
		for _, e := range es {
			if e.mapped == name && e.exposure != Hidden {
				return e, true, nil
			}
		}
	}
	return entry{}, false, err
}

// Names lists the callable names known without a connection.
func (t *Tool) Names(_ context.Context) []string {
	var names []string
	for _, s := range t.serverList() {
		for _, e := range t.known(s) {
			if e.exposure != Hidden {
				names = append(names, e.mapped)
			}
		}
	}
	return names
}

// allEntries lists the servers at once, each within searchWait. A server that
// gives no list contributes nothing and is named in a warning of the script.
func (t *Tool) allEntries(ctx context.Context, servers []*server) []entry {
	per := make([][]entry, len(servers))
	notes := make([]string, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		if es, ok := t.cachedEntries(s); ok {
			per[i] = es
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			es, err := t.entriesWithin(ctx, s, "", searchWait)
			if err != nil {
				notes[i] = t.unanswered(s, err)
				return
			}
			per[i] = es
		}()
	}
	wg.Wait()
	var out []entry
	for i, es := range per {
		out = append(out, es...)
		if notes[i] != "" {
			codemode.Warn(ctx, notes[i])
		}
	}
	return out
}

// Search returns ranked matches among visible tools, optionally restricted to one server.
func (t *Tool) Search(ctx context.Context, query, server string, limit int) []codemode.Match {
	servers := t.serverList()
	if server != "" {
		servers = nil
		for _, s := range t.serverList() {
			if s.cfg.Name == server {
				servers = append(servers, s)
			}
		}
	}
	words := strings.Fields(strings.ToLower(query))
	type scored struct {
		m     codemode.Match
		score int
	}
	var found []scored
	for _, e := range t.allEntries(ctx, servers) {
		if e.exposure == Hidden {
			continue
		}
		if sc := score(words, e.info); sc > 0 || len(words) == 0 {
			found = append(found, scored{codemode.Match{Name: e.mapped, Namespace: e.srv.cfg.Name, Description: oneLine(e.info.Description)}, sc})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	var out []codemode.Match
	for _, f := range found {
		if limit > 0 && len(out) == limit {
			break
		}
		out = append(out, f.m)
	}
	return out
}

// Describe returns the description and schemas for a visible tool by name.
func (t *Tool) Describe(ctx context.Context, name string) (string, json.RawMessage, json.RawMessage, bool, error) {
	for _, s := range t.candidates(name) {
		if es, ok := t.cachedEntries(s); ok {
			for _, e := range es {
				if e.mapped == name && e.exposure != Hidden {
					return e.info.Description, e.info.InputSchema, e.info.OutputSchema, true, nil
				}
			}
		}
	}
	e, ok, err := t.reachable(ctx, "", name, searchWait)
	if !ok {
		return "", nil, nil, false, err
	}
	return e.info.Description, e.info.InputSchema, e.info.OutputSchema, true, nil
}

// Namespace lists visible tools for the named server and reports whether the server exists.
func (t *Tool) Namespace(ctx context.Context, server string) ([]string, bool) {
	for _, s := range t.serverList() {
		if s.cfg.Name != server {
			continue
		}
		es, ok := t.cachedEntries(s)
		if !ok {
			var err error
			es, err = t.entriesWithin(ctx, s, "", searchWait)
			if err != nil {
				return []string{t.unanswered(s, err)}, true
			}
		}
		var lines []string
		for _, e := range es {
			if e.exposure != Hidden {
				lines = append(lines, e.mapped+": "+oneLine(e.info.Description))
			}
		}
		return lines, true
	}
	return nil, false
}

// HasOutputSchema reports whether the tool was listed with an output schema.
func (t *Tool) HasOutputSchema(name string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byMapped[name]
	return ok && len(e.info.OutputSchema) > 0
}

// Call runs a tool by mapped name as a nested call of the agent, so hooks see
// it, or directly when there is no agent.
func (t *Tool) Call(ctx context.Context, env core.ToolEnv, name string, args json.RawMessage) core.ToolResult {
	e, err := t.callable(ctx, env.Cwd, name)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	return t.run(ctx, env, e, args)
}

// EnsureCallable lists the server of name when Call would, so that Resolve
// finds the tool, without calling it.
func (t *Tool) EnsureCallable(ctx context.Context, cwd, name string) error {
	_, err := t.callable(ctx, cwd, name)
	return err
}

func (t *Tool) callable(ctx context.Context, cwd, name string) (entry, error) {
	e, ok, err := t.reachable(ctx, cwd, name, 0)
	switch {
	case ok:
		return e, nil
	case err != nil:
		return entry{}, fmt.Errorf("Tool %s not found: %v", name, err)
	}
	return entry{}, fmt.Errorf("Tool %s not found", name)
}

// pinKey carries the server a nested call was looked up on, so that the
// agent's resolution of its name cannot land on a replacement.
type pinKey struct{}

func (t *Tool) run(ctx context.Context, env core.ToolEnv, e entry, args json.RawMessage) core.ToolResult {
	if env.Nested != nil {
		return env.Nested.Call(context.WithValue(ctx, pinKey{}, e.srv), e.mapped, args)
	}
	return t.callEntry(ctx, env, e, args)
}

func (t *Tool) callEntry(ctx context.Context, env core.ToolEnv, e entry, args json.RawMessage) core.ToolResult {
	res, err := e.srv.call(ctx, t.dir(env.Cwd), e.info.Name, args)
	if err != nil {
		var rpc *RPCError
		if errors.As(err, &rpc) {
			return core.ErrorResult(fmt.Sprintf("Server %q rejected the call to %q: %s", e.srv.cfg.Name, e.info.Name, rpc.Message))
		}
		return core.ErrorResult(t.failure(e.srv, err))
	}
	r := convert(env, res)
	r.IsError = res.IsError
	if !res.IsError && len(e.info.OutputSchema) > 0 && len(res.StructuredContent) > 0 && len(r.Blocks) > 0 && r.Blocks[0].Type == core.BlockText {
		r.Blocks[0].Opaque = res.StructuredContent
	}
	return r
}

// Resolve returns the tool for the mapped name of a tool that was listed and
// is not hidden. The agent runs it for nested calls without declaring it.
func (t *Tool) Resolve(name string) (core.Tool, bool) {
	t.mu.Lock()
	e, ok := t.byMapped[name]
	t.mu.Unlock()
	if !ok || e.exposure == Hidden {
		return nil, false
	}
	return &remoteTool{t, e}, true
}

type remoteTool struct {
	t *Tool
	e entry
}

func (r *remoteTool) Spec() core.ToolSpec {
	return core.ToolSpec{Name: r.e.mapped, Description: r.e.info.Description, Schema: json.RawMessage(`{"type":"object"}`)}
}

func (r *remoteTool) Run(ctx context.Context, env core.ToolEnv, args json.RawMessage) core.ToolResult {
	if pinned, ok := ctx.Value(pinKey{}).(*server); ok && pinned != r.e.srv {
		return core.ErrorResult(fmt.Sprintf("MCP server %q was replaced during the call; call the tool again.", r.e.srv.cfg.Name))
	}
	return r.t.callEntry(ctx, env, r.e, args)
}
