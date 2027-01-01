package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/cheetahbyte/axon/internal/tui"
)

// Glia accepts custom task names. Only pass simple IDs back as positional
// arguments, never flags, paths or picker sentinels.
var sandboxID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func runOnItems(data []byte) ([]tui.Item, error) {
	var tasks []struct {
		ID       string `json:"id"`
		Worktree string `json:"worktree"`
		Path     string `json:"path"`
		Stopped  bool   `json:"stopped"`
	}
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, fmt.Errorf("glia list: %w", err)
	}
	if tasks == nil {
		return nil, errors.New("glia list: expected a task list")
	}
	items := []tui.Item{
		{Label: "Local", Mark: true},
		{Label: "New sandbox", Value: ":new"},
	}
	for _, task := range tasks {
		if task.Stopped {
			continue
		}
		if !sandboxID.MatchString(task.ID) {
			return nil, errors.New("glia list: invalid task ID")
		}
		it := tui.Item{Label: task.ID, Detail: task.Path, Value: task.ID}
		if task.Worktree != "" {
			it.Label, it.Alias, it.Right = task.Worktree, task.ID, task.ID
		}
		items = append(items, it)
	}
	return items, nil
}

func newSandboxID(data []byte) (string, error) {
	var task struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &task); err != nil {
		return "", fmt.Errorf("glia start: %w", err)
	}
	if !sandboxID.MatchString(task.ID) {
		return "", errors.New("glia start: invalid task ID")
	}
	return task.ID, nil
}
