package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

func (s *callosumSession) ModelCatalog(ctx context.Context) (terminalapi.ModelCatalog, error) {
	view, err := s.c.Models(ctx)
	if err != nil {
		return terminalapi.ModelCatalog{}, err
	}
	catalog := terminalapi.ModelCatalog{Details: make(map[string]terminalapi.ModelDetail)}
	for _, m := range view.Models {
		if m.Upstream == "" || m.ID == "" {
			continue
		}
		ref := callosumModelRef(m.Upstream, m.ID)
		catalog.Models = append(catalog.Models, ref)
		catalog.Details[ref] = terminalapi.ModelDetail{Levels: m.Efforts, Images: m.Images, Window: m.Window}
	}
	if len(catalog.Models) == 0 {
		if view.Error != "" {
			return catalog, errors.New(view.Error)
		}
		if len(view.Failures) > 0 {
			return catalog, errors.New(view.Failures[0].Message)
		}
	}
	if catalog.Scoped, err = s.scopedModels(); err != nil {
		return catalog, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.details = catalog.Details
	s.state.Levels = s.details[s.state.Model].Levels
	return catalog, nil
}

// Callosum takes model settings on Start, not on a running turn.
func (s *callosumSession) canSelectModel() error {
	if s.closed {
		return errCallosumClosed
	}
	if s.starting || s.state.Running || s.unsure != nil {
		return errors.New("wait for the Callosum turn to finish before changing settings")
	}
	return nil
}

func (s *callosumSession) SetModel(_ context.Context, ref string) (terminalapi.ModelResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.canSelectModel(); err != nil {
		return terminalapi.ModelResult{}, err
	}
	detail, ok := s.details[ref]
	if !ok {
		return terminalapi.ModelResult{}, fmt.Errorf("unknown Callosum model %q", ref)
	}
	up, model, err := callosumModel(ref)
	if err != nil {
		return terminalapi.ModelResult{}, err
	}
	s.upstream, s.model = up, model
	if !slices.Contains(detail.Levels, s.effort) {
		s.effort = ""
	}
	s.state.Model, s.state.Levels, s.state.Thinking = ref, detail.Levels, s.effort
	return terminalapi.ModelResult{Model: ref, Levels: detail.Levels, Thinking: s.effort}, nil
}

func (s *callosumSession) SetThinking(_ context.Context, level string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.canSelectModel(); err != nil {
		return err
	}
	if !slices.Contains(s.details[s.state.Model].Levels, level) {
		return fmt.Errorf("unsupported effort %q for %s", level, s.state.Model)
	}
	up, model, err := callosumModel(s.state.Model)
	if err != nil {
		return err
	}
	s.upstream, s.model = up, model
	s.state.Thinking, s.effort = level, level
	return nil
}
