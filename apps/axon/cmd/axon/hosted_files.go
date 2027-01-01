package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/tui"
)

type hostedFileMenu struct {
	queue  fileQueue
	source func(ctx context.Context, query string) ([]string, error)
	dir    string
	query  string
	picker *tui.Picker
	cancel context.CancelFunc
	shut   menuState
}

func (a *attachUI) hostedFileToken() (tok tui.CompleteToken, ok bool) {
	if a.state.Cwd == "" || a.picker != nil || a.choice != nil || a.tasks != nil ||
		a.help != nil || a.result != nil || a.agentPanel != nil || a.screen != nil && a.screen.Searching() {
		return tui.CompleteToken{}, false
	}
	text, cur := a.editor.Text(), a.editor.Cursor()
	if shut := a.hostedFiles.shut; shut.on && shut.text == text && shut.cur == cur {
		return tui.CompleteToken{}, false
	}
	if a.cdArgument(text, cur) {
		return tui.CompleteToken{}, false
	}
	return tui.FindAtToken(text, cur)
}

func (a *attachUI) updateHostedFiles(tok tui.CompleteToken) {
	f := &a.hostedFiles
	if f.source != nil && f.dir != a.state.Cwd {
		a.resetHostedFiles()
	}
	if f.source == nil || f.query != tok.Typed {
		if f.source == nil {
			f.dir = a.state.Cwd
			f.source = (&hostedFileSource{fd: fdSource{dir: f.dir}}).find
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
	f.source, f.picker = nil, nil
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
	tok, ok := a.hostedFileToken()
	repaint := false
	if f.source != nil && (!ok || f.dir != a.state.Cwd || tok != a.menuTok) {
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
	if r.err != nil {
		items = append(items, tui.Item{Label: "File search failed: " + cleanLine(r.err.Error()), Note: true})
	}
	for _, path := range r.paths {
		items = append(items, tui.Item{Label: cleanLine(path), Value: tui.AtValue(path), Args: true})
	}
	f.picker = nil
	if len(items) != 0 {
		f.picker = tui.NewFileMenu(items)
	}
	a.menu = f.picker
	return true
}

type hostedFileSource struct {
	fd       fdSource
	fallback bool
	paths    []string
}

func (s *hostedFileSource) find(ctx context.Context, query string) ([]string, error) {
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
