package main

import (
	"os"
	"path/filepath"
	"slices"
)

// looseDir is the folder that chats without a project work in. It is not the
// home directory: a chat may change every file of its folder without asking.
func (b *backend) looseDir() string {
	if b == nil || b.dataDir == "" {
		return ""
	}
	dir := filepath.Join(b.dataDir, "chats")
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved // as the runtime names it
	}
	return dir
}

func (a *app) isLoose(dir string) bool { return dir != "" && dir == a.back.looseDir() }

func (a *app) newLooseChat() {
	dir := a.back.looseDir()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.notice.Set("Could not create the folder for chats without a project: " + err.Error())
		return
	}
	a.selectProject(a.back.looseDir())
}

// readable are the folders whose chats are listed.
func (b *backend) readable(projects []string) []string {
	if info, err := os.Stat(b.looseDir()); err != nil || !info.IsDir() || slices.Contains(projects, b.looseDir()) {
		return projects
	}
	return append(slices.Clone(projects), b.looseDir())
}

func (a *app) projectName(dir string) string {
	switch {
	case dir == "":
		return "Choose project"
	case a.isLoose(dir):
		return "No project"
	default:
		return filepath.Base(dir)
	}
}
