package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

var _ terminal.PickerSource = (*inProcess)(nil)

// PickerModels discovers targets from Soma, preserving qualified model IDs as
// command arguments. Choice and conversation do not filter the available targets.
func (p *inProcess) PickerModels(ctx context.Context, workspace, _ string, _ terminal.Choice) ([]terminal.PickerEntry, error) {
	catalog := p.runtime(workspace).ModelCatalog(ctx)
	entries := make([]terminal.PickerEntry, 0, len(catalog.Models))
	for _, model := range catalog.Models {
		value := model.Upstream + "/" + model.ID
		entries = append(entries, terminal.PickerEntry{Label: value, Detail: strings.Join(model.Efforts, ", "), Value: value})
	}
	var problems []error
	if catalog.Error != "" {
		problems = append(problems, errors.New(catalog.Error))
	}
	for _, failure := range catalog.Failures {
		problems = append(problems, fmt.Errorf("%s: %s", failure.Upstream, failure.Message))
	}
	if ctx.Err() != nil {
		problems = append(problems, ctx.Err())
	}
	return entries, errors.Join(problems...)
}

// PickerConversations returns only conversations in the requested workspace.
func (p *inProcess) PickerConversations(ctx context.Context, workspace string) ([]terminal.PickerEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	rows, err := p.runtime(workspace).Conversations(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]terminal.PickerEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, terminal.PickerEntry{Label: row.ID, Detail: row.Updated.Format(time.RFC3339) + " · " + row.State, Value: row.ID})
	}
	return entries, nil
}
