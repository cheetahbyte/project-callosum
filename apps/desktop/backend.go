package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/review"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	readTimeout = 15 * time.Second
	callTimeout = 30 * time.Second
)

type backend struct {
	dataDir     string
	home        string
	environment func(string) string
}

func newBackend() *backend {
	home, _ := os.UserHomeDir()
	return &backend{dataDir: runtime.DefaultDataDir(os.Getenv("CALLOSUM_HOME"), home), home: home, environment: os.Getenv}
}

func (b *backend) runtime(workspace string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: b.dataDir, Workspace: workspace, UserHome: b.home, Environment: b.environment})
}

func (b *backend) threads(ctx context.Context, projects []string) (all []projectThread, read []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var failures []error
	seen := map[string]bool{}
	for _, project := range b.readable(projects) {
		view, err := b.runtime(project).ReadThreads(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", filepath.Base(project), err))
			continue
		}
		read = append(read, project)
		var events map[string]string
		if slices.ContainsFunc(view.Threads, func(t runtime.ThreadItem) bool { return t.Title == untitledChat }) {
			events = b.eventTitles(ctx, project)
		}
		for _, t := range view.Threads {
			if !seen[t.ID] {
				seen[t.ID] = true
				if t.Title == untitledChat {
					t.Title = cmp.Or(events[t.ID], t.Title)
				}
				all = append(all, projectThread{ThreadItem: t, Project: project})
			}
		}
	}
	all = slices.DeleteFunc(all, func(t projectThread) bool { return seen[t.SideOf] }) // listed beside their parent
	slices.SortStableFunc(all, func(x, y projectThread) int {
		return cmp.Or(y.Updated.Compare(x.Updated), cmp.Compare(x.ID, y.ID))
	})
	return all, read, errors.Join(failures...)
}

func (b *backend) conversation(ctx context.Context, workspace, id string) (runtime.ConversationView, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(workspace).ReadConversation(ctx, id)
}

func (b *backend) assistants(ctx context.Context) ([]runtime.AssistantItem, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	view, err := b.runtime(b.home).ReadAssistants(ctx)
	return view.Assistants, err
}

func (b *backend) assistantConversation(ctx context.Context, assistant string) (runtime.ConversationView, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(b.home).ReadAssistantChat(ctx, assistant)
}

func (b *backend) questions(ctx context.Context) ([]runtime.UserQuestion, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	view, err := b.runtime(b.home).ReadUserQuestions(ctx)
	return view.Questions, err
}

func (b *backend) answer(ctx context.Context, id string, answer runtime.UserAnswer) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return b.runtime(b.home).AnswerUserQuestion(ctx, id, answer)
}

func (b *backend) models(ctx context.Context, workspace string) runtime.ModelCatalog {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return b.runtime(workspace).ModelCatalog(ctx)
}

func (b *backend) review(ctx context.Context, workspace string) (review.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return review.Inspect(ctx, workspace, review.Options{Untracked: true})
}

func (b *backend) host(ctx context.Context, workspace, conversation string) (*client.Client, string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return client.ForConversation(ctx, b.runtime(workspace), b.dataDir, conversation)
}

// ready returns a client for a host that answers, starting the private host of
// the workspace when none does.
func (b *backend) ready(ctx context.Context, workspace, conversation string) (*client.Client, string, error) {
	c, owner, err := b.host(ctx, workspace, conversation)
	if err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err = c.Host(ctx)
	if errors.Is(err, client.ErrUnavailable) {
		err = b.startHost(ctx, owner)
	}
	if err != nil {
		c.CloseIdleConnections()
		return nil, "", err
	}
	return c, owner, nil
}

func (b *backend) startHost(ctx context.Context, workspace string) error {
	command, err := callosumCommand()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, command, "runtime", "ensure") //nolint:gosec // The bundled or explicitly configured Callosum command with fixed arguments.
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), "CALLOSUM_HOME="+b.dataDir)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Errorf("start the local runtime: %s", cmp.Or(strings.TrimSpace(string(out)), runErr.Error()))
	}
	return nil
}

func callosumCommand() (string, error) {
	if path := os.Getenv("CALLOSUM_BIN"); path != "" {
		return path, nil
	}
	if exe, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(exe), "callosum")
		if info, statErr := os.Stat(beside); statErr == nil && info.Mode().IsRegular() {
			return beside, nil
		}
	}
	path, err := exec.LookPath("callosum")
	if err != nil {
		return "", errors.New("cannot find the callosum command; set CALLOSUM_BIN")
	}
	return path, nil
}

var errNothingSent = errors.New("nothing was sent")

// refused reports whether the host answered a request with a refusal, so that
// nothing was started. Any other error leaves the outcome unknown.
func refused(err error) bool {
	var refusal *client.Error
	return errors.As(err, &refusal) || errors.Is(err, client.ErrUnavailable) || errors.Is(err, errNothingSent) ||
		errors.Is(err, client.ErrNoAttachments) || errors.Is(err, client.ErrNoSkills) ||
		errors.Is(err, client.ErrNoMCPDefinitions)
}

func liveSnapshot(ctx context.Context, c *client.Client, run string) (wire.Snapshot, bool) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	snap, err := c.Snapshot(ctx, run)
	return snap, err == nil && snap.Status != wire.StatusEnded && !snap.NotOwned
}
