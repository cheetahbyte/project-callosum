package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/fsearch"
	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedFileMenu completes the token at the cursor of a local session from
// the filesystem: files and agents for an @ token, directories for the
// argument of /cd. Only the attach loop touches this state. The worker owns
// the source while its one job is in flight, and hands the result back
// through a channel.
type hostedFileMenu struct {
	queue  fileQueue
	files  *hostedFileSource // for an @ token
	dirs   *hostedDirSource  // for the argument of /cd
	source func(ctx context.Context, query string) ([]string, error)
	cd     bool
	dir    string
	query  string
	picker *tui.Picker
	cancel context.CancelFunc
	shut   menuState
}

// hostedFileToken is the token at the cursor that the filesystem completes,
// with cd telling a /cd argument from an @ token.
func (a *attachUI) hostedFileToken() (tok tui.CompleteToken, cd, ok bool) {
	if !a.localHost || a.state.Cwd == "" || a.picker != nil || a.choice != nil || a.tasks != nil ||
		a.help != nil || a.result != nil || a.agentPanel != nil || a.screen != nil && a.screen.Searching() {
		return tui.CompleteToken{}, false, false
	}
	text, cur := a.editor.Text(), a.editor.Cursor()
	if shut := a.hostedFiles.shut; shut.on && shut.text == text && shut.cur == cur {
		return tui.CompleteToken{}, false, false
	}
	if a.cdArgument(text, cur) {
		tok, ok = tui.FindCDToken(text, cur)
		return tok, true, ok
	}
	tok, ok = tui.FindAtToken(text, cur)
	return tok, false, ok
}

func (a *attachUI) updateHostedFiles(tok tui.CompleteToken, cd bool) {
	f := &a.hostedFiles
	if f.source != nil && (f.cd != cd || f.dir != a.state.Cwd) {
		a.resetHostedFiles()
	}
	if f.source == nil || f.query != tok.Typed {
		if f.source == nil {
			f.cd, f.dir = cd, a.state.Cwd
			if cd {
				f.dirs = &hostedDirSource{home: config.Root(), mode: a.localSettings.Search, cwd: f.dir, root: a.localSettings.CDSearchRoot}
				f.source = f.dirs.find
			} else {
				f.files = &hostedFileSource{fd: fdSource{dir: f.dir}, agentDirs: a.agentDirs()}
				f.source = f.files.find
			}
		}
		f.query = tok.Typed
		if job, ok := f.queue.Submit(tok.Typed); ok {
			a.startHostedFiles(job)
		}
	}
	a.menuTok, a.menu = tok, f.picker
}

func (a *attachUI) resetHostedFiles() {
	f := &a.hostedFiles
	if f.source == nil {
		return
	}
	if a.menu == f.picker {
		a.menu = nil
	}
	if f.dirs != nil {
		f.dirs.close()
	}
	f.source, f.files, f.dirs, f.picker = nil, nil, nil, nil
	f.queue.Invalidate()
	if f.cancel != nil {
		f.cancel()
	}
}

func (a *attachUI) dismissHostedFiles() {
	a.hostedFiles.shut = menuState{a.editor.Text(), a.editor.Cursor(), true}
	a.resetHostedFiles()
}

func (a *attachUI) startHostedFiles(job fileJob) {
	if a.hostedFileResults == nil {
		a.hostedFileResults = make(chan fileResult, 1)
	}
	f := &a.hostedFiles
	find, results := f.source, a.hostedFileResults
	ctx, cancel := context.WithTimeout(context.Background(), fileTimeout)
	f.cancel = cancel
	go func() {
		paths, err := find(ctx, job.query)
		cancel()
		// With only one in flight, the buffer has room even after detach.
		results <- fileResult{job.seq, paths, err}
	}()
}

// hostedFilesDone reports whether the prompt needs repainting.
func (a *attachUI) hostedFilesDone(r fileResult) bool {
	f := &a.hostedFiles
	f.cancel = nil
	tok, cd, ok := a.hostedFileToken()
	repaint := false
	if f.source != nil && (!ok || cd != f.cd || f.dir != a.state.Cwd || tok != a.menuTok) {
		repaint = f.picker != nil && a.menu == f.picker
		a.resetHostedFiles()
	}
	fresh, next, more := f.queue.Finish(r.seq)
	if more {
		a.startHostedFiles(next)
	}
	if !fresh || f.source == nil {
		return repaint
	}
	var items []tui.Item
	if f.files != nil {
		// The worker is done with the source until the next job starts.
		items = agentItems(f.files.agents, f.query)
	}
	what := "File"
	if f.cd {
		what = "Directory"
	}
	switch {
	case errors.Is(r.err, errNoDirSearch):
		items = append(items, tui.Item{Label: noDirSearch, Note: true})
	case r.err != nil:
		items = append(items, tui.Item{Label: what + " search failed: " + cleanLine(r.err.Error()), Note: true})
	}
	for _, path := range r.paths {
		if f.cd {
			items = append(items, dirItem(path))
		} else {
			items = append(items, tui.Item{Label: cleanLine(path), Value: tui.AtValue(path), Args: true})
		}
	}
	f.picker = nil
	if len(items) != 0 {
		f.picker = tui.NewFileMenu(items)
	}
	a.menu = f.picker
	return true
}

// agentDirs are the directories of agent definitions, as the host reads
// them, or nil when subagents are off.
func (a *attachUI) agentDirs() []string {
	st := a.localSettings
	if st.Subagents != nil && !*st.Subagents {
		return nil
	}
	dirs := []string{filepath.Join(config.Root(), "agents")}
	home, _ := os.UserHomeDir()
	for _, d := range st.Paths.Agents {
		if home != "" && (d == "~" || strings.HasPrefix(d, "~/")) {
			d = filepath.Join(home, d[1:])
		}
		dirs = append(dirs, d)
	}
	return dirs
}

// hostedFileSource uses the same ranked fd listing as standalone mode. Local
// hosted sessions also work without fd, using a bounded filesystem listing.
// It reads the enabled agents once, for mentions.
type hostedFileSource struct {
	fd         fdSource
	fallback   bool
	paths      []string
	agentDirs  []string
	agentsRead bool
	agents     []agentdef.Definition
}

func (s *hostedFileSource) find(ctx context.Context, query string) ([]string, error) {
	if !s.agentsRead && s.agentDirs != nil {
		s.agentsRead = true
		defs, _ := agentdef.LoadDefinitions(s.agentDirs)
		for _, d := range defs {
			if d.Enabled {
				s.agents = append(s.agents, d)
			}
		}
	}
	if !s.fallback {
		paths, err := s.fd.Find(ctx, query)
		if !errors.Is(err, errNoFileSearch) {
			return paths, err
		}
		paths, err = walkHostedFiles(ctx, s.fd.dir)
		if err != nil {
			return nil, err
		}
		s.paths, s.fallback = paths, true
	}
	return rankPaths(s.paths, query, fileFetch), nil
}

// hostedDirSource finds directories through fsearch, started on the first
// query of a /cd argument and closed with the menu.
type hostedDirSource struct {
	home, mode, cwd, root string

	mu      sync.Mutex
	started bool
	closed  bool
	client  *fsearch.Client
}

func (s *hostedDirSource) find(ctx context.Context, path string) ([]string, error) {
	c := s.open()
	if c == nil {
		return nil, errNoDirSearch
	}
	return c.FindDirectories(ctx, path, s.cwd, s.root, fileFetch)
}

// open starts the client once. Only the worker calls it, one job at a time;
// close may run meanwhile on the loop.
func (s *hostedDirSource) open() *fsearch.Client {
	s.mu.Lock()
	if s.started || s.closed {
		defer s.mu.Unlock()
		return s.client
	}
	s.started = true
	s.mu.Unlock()
	// The client outlives this query, so its start is not tied to the query's
	// deadline; the handshake has its own bound.
	c, _ := fsearch.Start(context.Background(), s.home, s.mode, s.cwd)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed && c != nil {
		c.Close()
		return nil
	}
	s.client = c
	return c
}

func (s *hostedDirSource) close() {
	s.mu.Lock()
	c := s.client
	s.closed, s.client = true, nil
	s.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

func walkHostedFiles(ctx context.Context, cwd string) ([]string, error) {
	var paths []string
	visited := 0
	err := fs.WalkDir(os.DirFS(cwd), ".", func(path string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if path != "." && errors.Is(err, fs.ErrPermission) {
				return nil
			}
			return err
		}
		visited++
		if visited > fdMaxPaths {
			return fs.SkipAll
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !strings.ContainsAny(path, "\r\n") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}
