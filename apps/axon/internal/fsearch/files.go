package fsearch

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var gitStatus = regexp.MustCompile(` \([a-z-]+\)$`)

// Filter before ranking so duplicate checkouts don't consume the first page.
// Keep .claude/skills and explicit searches inside the copies available.
func fileQuery(dir, query string) string {
	if dir == "/" || strings.TrimSpace(query) == "" || strings.Contains(query, ".claude") || strings.HasSuffix(query, "/") {
		return query
	}
	var filters string
	for _, name := range []string{".claude/worktrees", ".claude/codex"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.IsDir() {
			filters += "!" + name + "/ "
		}
	}
	return filters + query
}

// FindFiles searches file names under dir with an fsearch query (words,
// fuzzy and typo-tolerant, with inline filters such as *.go or !test/) and
// returns up to max files, best first, as slash-separated paths relative to
// dir. An empty dir is the client's project. It uses the same child as the
// search tools and needs nothing of the tool layer.
func (c *Client) FindFiles(ctx context.Context, query, dir string, limit int) ([]string, error) {
	if dir == "" {
		dir = c.cwd
	}
	dir = scopeDir(c.cwd, dir)
	if limit <= 0 {
		limit = 20
	}
	args, _ := json.Marshal(map[string]any{"query": fileQuery(dir, query), "path": dir, "maxResults": limit})
	res, err := c.Call(ctx, "find_files", args)
	if err != nil {
		return nil, errors.New(failure(err))
	}
	if res.IsError {
		return nil, errors.New(text(res))
	}
	var out []string
	for _, line := range strings.Split(text(res), "\n") {
		if rel, ok := c.hit(dir, strings.TrimRight(line, "\r")); ok {
			out = append(out, rel)
		}
	}
	return out, nil
}

// hit turns one line of a find_files answer into a path relative to dir. The
// answer mixes file lines (relative to the project, or to dir when that lies
// outside it, with a trailing git status) with notes, so a line counts only
// when it names an existing file under dir.
func (c *Client) hit(dir, line string) (string, bool) {
	if line == "" {
		return "", false
	}
	base := dir
	if rel, err := filepath.Rel(c.cwd, dir); err == nil && !strings.HasPrefix(rel, "..") {
		base = c.cwd
	}
	for _, name := range []string{line, gitStatus.ReplaceAllString(line, "")} {
		abs := name
		if !filepath.IsAbs(name) {
			abs = filepath.Join(base, name)
		}
		if fi, err := os.Stat(abs); err != nil || fi.IsDir() {
			continue
		}
		if rel, err := filepath.Rel(dir, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

type findArgs struct {
	Query      string `json:"query"`
	Path       string `json:"path"`
	MaxResults int    `json:"maxResults"`
}

// FindDirectories returns directories matching the query under path, using
// cwd as the base for relative paths and root as the search root.
func (c *Client) FindDirectories(ctx context.Context, path, cwd, root string, limit int) ([]string, error) {
	scope, query, ok := c.dirQuery(path, cwd, root)
	if !ok {
		return nil, nil
	}
	what := "search directory"
	if !strings.Contains(path, "/") {
		what = "cdSearchRoot"
	}
	switch fi, err := os.Stat(scope); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errors.New(what + " " + scope + " does not exist")
	case err != nil:
		return nil, err
	case !fi.IsDir():
		return nil, errors.New(what + " " + scope + " is not a directory")
	}
	if limit <= 0 {
		limit = 20
	}
	args, _ := json.Marshal(findArgs{Query: query + "/", Path: scope, MaxResults: limit})
	res, err := c.Call(ctx, "find_files", args)
	if err != nil {
		return nil, errors.New(failure(err))
	}
	if res.IsError {
		return nil, errors.New(text(res))
	}
	return dirHits(c.cwd, scope, text(res), limit), nil
}

func (c *Client) dirQuery(path, cwd, root string) (scope, query string, ok bool) {
	i := strings.LastIndexByte(path, '/')
	query = path[i+1:]
	// fsearch matches folders only for one word followed by "/"; a query with
	// whitespace falls back to a content search.
	if query == "" || query == "." || query == ".." || query == "~" || strings.ContainsAny(query, " \t\r\n") {
		return "", "", false
	}
	if i < 0 {
		if root == "" {
			root = "/"
		}
		return scopeDir(c.cwd, root), query, true
	}
	parent := path[:i]
	if parent == "" {
		parent = "/"
	}
	return scopeDir(cwd, parent), query, true
}

func dirHits(project, scope, out string, limit int) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	base := scope
	if scope == project || inside(project, scope) {
		base = project
	}
	seen := map[string]bool{}
	var dirs []string
	for _, line := range strings.Split(out, "\n") {
		if len(dirs) >= limit {
			break
		}
		if line = strings.TrimRight(line, "\r"); line == "" {
			continue
		}
		for _, name := range []string{line, gitStatus.ReplaceAllString(line, "")} {
			abs := filepath.Clean(name)
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(base, abs)
			}
			if !inside(scope, abs) {
				continue
			}
			if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
				continue
			}
			if !seen[abs] {
				seen[abs] = true
				dirs = append(dirs, abs)
			}
			break
		}
	}
	return dirs
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Start opens the client the search setting asks for: "builtin" gives nil,
// "fsearch" and "auto" (or empty) use the fsearch found on PATH. It returns
// nil with a warning when fsearch was required but is missing, or when its
// handshake fails; "auto" without the binary is silent. The handshake of
// the same binary is cached under root; with it, the child starts in the
// background so that startup does not wait for it.
func Start(ctx context.Context, root, mode, cwd string) (*Client, []string) {
	var warnings []string
	switch mode {
	case "builtin":
		return nil, nil
	case "", "auto", "fsearch":
	default:
		warnings = append(warnings, `search must be "auto", "fsearch", or "builtin", not "`+mode+`"; using "auto"`)
		mode = "auto"
	}
	bin, ok := Lookup()
	if !ok {
		if mode == "fsearch" {
			warnings = append(warnings, `search is "fsearch" but fsearch is not on PATH; using the built-in grep and find`)
		}
		return nil, warnings
	}
	key, stamped := stamp(bin)
	if h, ok := readCache(root, key); stamped && ok {
		if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
			cwd = resolved
		}
		warmCtx, warmCancel := context.WithCancel(context.Background())
		c := &Client{command: bin, cwd: cwd, warmCancel: warmCancel, tools: h.Tools, guide: h.Instructions}
		go c.warm(warmCtx, root, key)
		return c, warnings
	}
	c, err := Open(ctx, bin, cwd)
	if err != nil {
		return nil, append(warnings, "fsearch could not be started ("+err.Error()+"); using the built-in grep and find")
	}
	if stamped {
		key.Tools, key.Instructions = c.tools, c.guide
		writeCache(root, key)
	}
	return c, warnings
}
