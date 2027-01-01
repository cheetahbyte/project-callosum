package main

import (
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/session"
)

func (axonSession) Sessions(dir string) ([]resumeSummary, error) {
	logs, err := session.List(config.Root(), dir)
	if err != nil {
		return nil, err
	}
	rows := make([]resumeSummary, len(logs))
	for i, log := range logs {
		rows[i] = resumeSummary{ID: log.ID, FirstUser: log.FirstUser, Modified: log.Modified}
	}
	return rows, nil
}

func (axonSession) Saved(dir, id string) bool {
	_, err := app.ResolveResume(config.Root(), dir, id)
	return err == nil
}
