package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func openHistory(ctx context.Context) (*history.Store, string, error) {
	dir := os.Getenv("CALLOSUM_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", errors.New("set CALLOSUM_HOME to a private directory")
		}
		dir = filepath.Join(home, ".callosum")
	}
	if !filepath.IsAbs(dir) {
		return nil, "", errors.New("CALLOSUM_HOME must be absolute")
	}
	cwd, err := os.Getwd()
	if err == nil {
		cwd, err = filepath.EvalSymlinks(cwd)
	}
	if err != nil {
		return nil, "", errors.New("cannot resolve workspace")
	}
	store, err := history.Open(ctx, dir)
	return store, cwd, err
}

func inspect(id string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, cwd, err := openHistory(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	if id == "" {
		rows, listErr := store.List(ctx, cwd)
		if listErr != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", listErr)
			return 1
		}
		for _, row := range rows {
			if _, writeErr := fmt.Fprintf(out, "%s\t%s\t%s\n", row.ID, row.Updated.Format(time.RFC3339), row.State); writeErr != nil {
				return 1
			}
		}
		if len(rows) == 0 {
			_, _ = fmt.Fprintln(errOut, "No saved conversations in this workspace.")
		}
		return 0
	}
	turns, err := store.Show(ctx, cwd, id)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	for _, turn := range turns {
		if _, writeErr := fmt.Fprintf(out, "user: %s\nassistant [%s]: %s\n", turn.Prompt, turn.Outcome, turn.Answer); writeErr != nil {
			return 1
		}
	}
	return 0
}

func savedInvocation(id string, diagnostics io.Writer) invocation {
	return func(ctx context.Context, cfg inference.Config, prompt string, obs inference.Observer) (inference.Result, error) {
		if err := inference.Validate(ctx, cfg, prompt); err != nil {
			return inference.Result{}, err
		}
		store, cwd, err := openHistory(ctx)
		if err != nil {
			return inference.Result{}, err
		}
		defer func() { _ = store.Close() }()
		binding := history.Binding{Workspace: cwd, Endpoint: cfg.Endpoint, Upstream: cfg.Upstream, Model: cfg.Model}
		pending, err := store.Begin(ctx, binding, id, prompt)
		if err != nil {
			return inference.Result{}, err
		}
		defer func() { _ = pending.Close() }()
		_, _ = fmt.Fprintf(diagnostics, "conversation=%s\n", pending.ID)
		prior := make([]inference.Turn, len(pending.Prior))
		for i, t := range pending.Prior {
			prior[i] = inference.Turn{Prompt: t.Prompt, Answer: t.Answer, Outcome: t.Outcome}
		}
		result, runErr := inference.RunConversation(ctx, cfg, pending.RunID, prior, prompt, obs)
		outcome := string(result.Outcome)
		if runErr != nil {
			outcome = "failed"
		}
		// Even an interrupted turn needs a terminal record before release.
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := pending.Finish(finish, result.Text, outcome); err != nil {
			return result, fmt.Errorf("could not confirm saved response; inspect history before retrying: %w", err)
		}
		return result, runErr
	}
}
