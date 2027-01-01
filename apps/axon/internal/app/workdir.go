package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/tools"
)

var _ core.Workdir = (*Session)(nil)

// Dir returns the session's current working directory.
func (s *Session) Dir() string {
	s.workdirMu.Lock()
	defer s.workdirMu.Unlock()
	return s.dir
}

// Change sets the session's working directory and returns its new path.
func (s *Session) Change(path string, announce bool) (string, error) {
	dir, err := s.change(path, announce)
	if err == nil && s.onDirChange != nil {
		s.onDirChange()
	}
	return dir, err
}

func (s *Session) change(path string, announce bool) (string, error) {
	s.workdirMu.Lock()
	defer s.workdirMu.Unlock()
	dir := tools.ResolvePath(s.dir, path)
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no such directory: %s", dir)
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", dir)
	}
	s.dir = dir
	seen := s.Log.ContextPaths()
	s.clearDelivered(seen)
	if dir != s.Log.Cwd() {
		for path := range s.pendingPaths {
			seen = append(seen, path)
		}
		paths := s.instructionPaths(dir, seen)
		if text := prompt.InstructionBlocks(paths); text != "" {
			s.Agent.InjectFiles("cwd", text, paths)
			if s.pendingPaths == nil {
				s.pendingPaths = make(map[string]bool)
			}
			for _, path := range paths {
				s.pendingPaths[realInstructionPath(path)] = true
			}
		}
	}
	if announce {
		s.Agent.Inject("cwd", "Working directory is now "+dir+".")
	}
	return dir, nil
}

func realInstructionPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func (s *Session) instructionPaths(dir string, excluded []string) []string {
	seen := map[string]bool{}
	for _, path := range prompt.InstructionFiles(s.Config.Root, s.Log.Cwd()) {
		seen[realInstructionPath(path)] = true
	}
	for _, path := range excluded {
		seen[realInstructionPath(path)] = true
	}
	var paths []string
	for _, path := range prompt.InstructionFiles("", dir) {
		if !seen[realInstructionPath(path)] {
			paths = append(paths, path)
		}
	}
	return paths
}

func (s *Session) clearDelivered(paths []string) {
	for _, path := range paths {
		delete(s.pendingPaths, realInstructionPath(path))
	}
}

func (s *Session) carryWorkdir(kept []string) (context, paths []string) {
	s.workdirMu.Lock()
	defer s.workdirMu.Unlock()
	s.clearDelivered(s.Log.ContextPaths())
	if s.dir == s.Log.Cwd() {
		return nil, nil
	}
	for path := range s.pendingPaths {
		kept = append(kept, path)
	}
	context = []string{"The working directory is " + s.dir + "."}
	paths = s.instructionPaths(s.dir, kept)
	if text := prompt.InstructionBlocks(paths); text != "" {
		context = append(context, text)
	}
	return context, paths
}
