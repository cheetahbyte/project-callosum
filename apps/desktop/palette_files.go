package main

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/review"
	"github.com/egoist/mygo/ui"
)

type fileIndex struct {
	dir    string
	paths  *ui.Signal[[]string]
	cancel context.CancelFunc
}

func (a *app) paletteWorkspace() string {
	c := a.current.Peek()
	if c.host != "" || c.assistant != "" || c.workRun != "" {
		return ""
	}
	return a.workspace()
}

func (a *app) loadPaletteFiles() {
	if a.filesIndex.cancel != nil {
		a.filesIndex.cancel()
	}
	dir := a.paletteWorkspace()
	if dir == "" {
		a.filesIndex = fileIndex{}
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Second)
	names := ui.NewSignalFunc[[]string](nil, nil)
	a.filesIndex = fileIndex{dir: dir, paths: names, cancel: cancel}
	window := a.ui
	go func() {
		defer cancel()
		paths, err := review.Paths(ctx, dir)
		if err == nil {
			window.Post(func() { names.Set(paths) })
		}
	}()
}

func (a *app) paletteFiles(query string) []paletteItem {
	index := a.filesIndex
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" || index.paths == nil || index.dir != a.paletteWorkspace() {
		return nil
	}
	var items []paletteItem
	for _, path := range index.paths.Get() {
		if !strings.Contains(strings.ToLower(path), query) {
			continue
		}
		items = append(items, paletteItem{title: filepath.Base(path), detail: path, run: func() {
			if a.system.reveal != nil && index.dir == a.paletteWorkspace() {
				a.system.reveal(filepath.Join(index.dir, path))
			}
		}})
		if len(items) == 20 {
			break
		}
	}
	return items
}
