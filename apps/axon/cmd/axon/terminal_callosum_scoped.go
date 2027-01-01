package main

import (
	"context"
	"errors"
	"slices"

	"github.com/cheetahbyte/axon/internal/config"
)

func (s *callosumSession) scopedModels() ([]string, error) {
	if s.settingsHome == "" {
		return nil, nil
	}
	return config.EnabledModels(s.settingsHome)
}

func (s *callosumSession) SetScopedModels(ctx context.Context, marked []string) ([]string, error) {
	if s.settingsHome == "" {
		return nil, errors.New("this session has no settings to save scoped models in")
	}
	saved, err := s.scopedModels()
	if err != nil {
		return nil, err
	}
	var next []string
	for _, ref := range slices.Concat(saved, marked) {
		if slices.Contains(marked, ref) && !slices.Contains(next, ref) {
			next = append(next, ref)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return next, config.SetEnabledModels(s.settingsHome, next)
}
