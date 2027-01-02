package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var (
	errCheckoutMissing = errors.New("the project's folder no longer exists")
	errHostNotStarted  = errors.New("the project could not be started")
	errElsewhere       = refused(http.StatusConflict, wire.CodeNotOwner, "the run is live in another process")
)

type Source interface {
	Assistants(ctx context.Context) (runtime.AssistantsView, error)
	AssistantChat(ctx context.Context, id string) (runtime.ConversationView, error)
	LocalChat(ctx context.Context, req wire.LocalChatRequest) (wire.StartResponse, error)
	ProjectThreads(ctx context.Context) (runtime.ProjectThreadsView, error)
	Thread(ctx context.Context, id string) (runtime.ConversationView, error)
	Conversation(ctx context.Context, id string) (wire.Snapshot, error)
	Observe(ctx context.Context, runID string, from client.Position, fn func(wire.Frame) error) error
	Start(ctx context.Context, req wire.StartRequest) (wire.StartResponse, error)
	Steer(ctx context.Context, runID string, req wire.SteerRequest) (wire.SteerResponse, error)
	Cancel(ctx context.Context, runID string) (wire.Snapshot, error)
	Questions(ctx context.Context) (runtime.UserQuestionsView, error)
	Answer(ctx context.Context, id string, answer runtime.UserAnswer) error
	Models(ctx context.Context) (runtime.ModelCatalog, error)
}

type Launch func(ctx context.Context, workspace string) error

type local struct {
	dataDir string
	launch  Launch
	rt      *runtime.Runtime
}

func Local(dataDir string, launch Launch) Source {
	return local{dataDir: dataDir, launch: launch, rt: runtime.New(runtime.Options{DataDir: dataDir, Workspace: dataDir})}
}

func (l local) ProjectThreads(ctx context.Context) (runtime.ProjectThreadsView, error) {
	return l.rt.ReadProjectThreads(ctx)
}

func (l local) Thread(ctx context.Context, id string) (runtime.ConversationView, error) {
	view, err := l.rt.ReadAnyConversation(ctx, id)
	if errors.Is(err, runtime.ErrConversationNotFound) {
		err = refused(http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
	}
	return view, err
}

func (l local) Conversation(ctx context.Context, id string) (wire.Snapshot, error) {
	var snap wire.Snapshot
	err := l.withHost(ctx, id, func(_ *client.Client, latest wire.Snapshot) error {
		snap = latest
		return nil
	})
	return snap, err
}

func (l local) Start(ctx context.Context, req wire.StartRequest) (wire.StartResponse, error) {
	var resp wire.StartResponse
	c, workspace, err := l.target(ctx, req)
	if err != nil {
		return resp, err
	}
	defer c.CloseIdleConnections()
	if _, err = c.Host(ctx); errors.Is(err, client.ErrUnavailable) {
		err = l.start(ctx, workspace)
	}
	if err != nil {
		return resp, err
	}
	req.Workspace = workspace
	return c.Start(ctx, req)
}

func (l local) target(ctx context.Context, req wire.StartRequest) (*client.Client, string, error) {
	workspace := req.Workspace
	if req.ConversationID != "" {
		rec, err := l.record(ctx, req.ExpectedRunID)
		if err != nil {
			return nil, "", err
		}
		if rec.ConversationID != req.ConversationID {
			return nil, "", refused(http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
		}
		workspace = rec.Workspace
	}
	if _, err := os.Stat(workspace); errors.Is(err, fs.ErrNotExist) {
		return nil, "", errCheckoutMissing
	}
	rt := runtime.New(runtime.Options{DataDir: l.dataDir, Workspace: workspace})
	return client.ForConversation(ctx, rt, l.dataDir, req.ConversationID)
}

func (l local) start(ctx context.Context, workspace string) error {
	if _, err := os.Stat(workspace); errors.Is(err, fs.ErrNotExist) {
		return errCheckoutMissing
	}
	if l.launch == nil {
		return client.ErrUnavailable
	}
	if err := l.launch(ctx, workspace); err != nil {
		return fmt.Errorf("%w: %w", errHostNotStarted, err)
	}
	return nil
}

func (l local) Steer(ctx context.Context, runID string, req wire.SteerRequest) (wire.SteerResponse, error) {
	var resp wire.SteerResponse
	rec, err := l.record(ctx, runID)
	if err != nil {
		return resp, err
	}
	err = l.owner(ctx, rec, func(c *client.Client) error {
		resp, err = c.Steer(ctx, runID, req)
		return err
	})
	return resp, err
}

func (l local) Cancel(ctx context.Context, runID string) (wire.Snapshot, error) {
	var snap wire.Snapshot
	rec, err := l.record(ctx, runID)
	if err != nil {
		return snap, err
	}
	err = l.owner(ctx, rec, func(c *client.Client) error {
		snap, err = c.Cancel(ctx, runID)
		return err
	})
	return snap, err
}

func (l local) Questions(ctx context.Context) (runtime.UserQuestionsView, error) {
	return l.rt.ReadUserQuestions(ctx)
}

func (l local) Models(ctx context.Context) (runtime.ModelCatalog, error) {
	return l.rt.ModelCatalog(ctx), nil
}

func (l local) Answer(ctx context.Context, id string, answer runtime.UserAnswer) error {
	err := l.rt.AnswerUserQuestion(ctx, id, answer)
	if errors.Is(err, runtime.ErrQuestionUnavailable) {
		return refused(http.StatusConflict, wire.CodeQuestionUnavailable, err.Error())
	}
	if invalid, ok := errors.AsType[*inference.InputError](err); ok {
		return refused(http.StatusBadRequest, wire.CodeInvalidRequest, invalid.Message)
	}
	return err
}

func (l local) withHost(ctx context.Context, id string, use func(*client.Client, wire.Snapshot) error) error {
	for _, host := range client.LocalHosts(ctx, l.dataDir) {
		c, err := l.connect(host.Workspace)
		if err != nil {
			return err
		}
		snap, err := c.Conversation(ctx, id)
		if err == nil {
			err = use(c, snap)
			c.CloseIdleConnections()
			return err
		}
		c.CloseIdleConnections()
		if !client.IsCode(err, wire.CodeUnknownConversation) && !errors.Is(err, client.ErrUnavailable) {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := l.Thread(ctx, id); err != nil {
		return err
	}
	return client.ErrUnavailable
}

func (l local) Observe(ctx context.Context, runID string, from client.Position, fn func(wire.Frame) error) error {
	rec, err := l.record(ctx, runID)
	if err != nil {
		return err
	}
	if rec.Live {
		err = l.owner(ctx, rec, func(c *client.Client) error { return c.Observe(ctx, runID, from, fn) })
		if !client.IsCode(err, wire.CodeNotOwner) {
			return err
		}
		if rec, err = l.record(ctx, runID); err != nil {
			return err
		}
		if rec.Live {
			return errElsewhere
		}
	}
	return l.saved(ctx, rec, fn)
}

func (l local) owner(ctx context.Context, rec runtime.RunRecord, use func(*client.Client) error) error {
	hosts := client.LocalHosts(ctx, l.dataDir)
	slices.SortStableFunc(hosts, func(a, b wire.HostInfo) int {
		return cmp.Compare(distance(a, rec), distance(b, rec))
	})
	for _, host := range hosts {
		c, err := l.connect(host.Workspace)
		if err != nil {
			return err
		}
		err = use(c)
		c.CloseIdleConnections()
		if !client.IsCode(err, wire.CodeNotOwner) && !client.IsCode(err, wire.CodeUnknownRun) && !errors.Is(err, client.ErrUnavailable) {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !rec.Live {
		return refused(http.StatusConflict, wire.CodeNotSteerable, "the run already ended")
	}
	return errElsewhere
}

func distance(host wire.HostInfo, rec runtime.RunRecord) int {
	if host.Workspace == rec.Workspace {
		return 0
	}
	return 1
}

func (l local) record(ctx context.Context, runID string) (runtime.RunRecord, error) {
	rec, err := l.rt.RunRecord(ctx, runID)
	if errors.Is(err, runtime.ErrRunNotFound) || err == nil && (rec.RunID != runID || rec.DelegatedBy != "") {
		err = refused(http.StatusNotFound, wire.CodeUnknownRun, "no such run")
	}
	return rec, err
}

func (l local) saved(ctx context.Context, rec runtime.RunRecord, fn func(wire.Frame) error) error {
	if rec.Outcome == "" {
		if err := l.rt.Recover(ctx, nil); err != nil {
			return err
		}
	}
	view, err := l.rt.ReadAnyConversation(ctx, rec.ConversationID)
	if err != nil {
		return err
	}
	for _, turn := range view.Turns {
		if turn.RunID == rec.RunID && turn.Outcome != runtime.OutcomeUnfinished {
			return fn(wire.Frame{Snapshot: &wire.Snapshot{
				RunID: rec.RunID, ConversationID: rec.ConversationID, Saved: true, Status: wire.StatusEnded,
				Text: turn.Answer, Result: &wire.Result{Outcome: turn.Outcome, CommentaryEnds: turn.CommentaryEnds},
			}})
		}
	}
	return refused(http.StatusNotFound, wire.CodeUnknownRun, "the run has no saved result")
}

func (l local) connect(workspace string) (*client.Client, error) {
	path, err := client.SocketPath(l.dataDir, workspace)
	if err != nil {
		return nil, err
	}
	return client.New(path), nil
}

func refused(status int, code wire.ErrorCode, message string) error {
	return &client.Error{Status: status, Code: code, Message: message}
}
