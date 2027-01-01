package inference

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/activity"
)

const activityInterval = 500 * time.Millisecond

type Activity struct {
	// Requests, Usage and UsagePartial are the run's totals so far, set when
	// Operation is nil. A nil Usage was not reported.
	Requests     int
	Usage        *Usage
	UsagePartial bool

	Operation *OperationActivity
}

// OperationActivity previews one tool operation. Each replaces the previous
// one with the same operation ID.
type OperationActivity struct {
	ToolInfo
	Action             string
	Command, Cwd, Path string
	Stdout, Stderr     string
	PreviewTruncated   bool
	Arguments          json.RawMessage
	Result             *PriorResult
}

type watcher struct {
	red    activity.Redactor
	detail bool
}

func newWatcher(cfg Config) *watcher {
	if !cfg.Activity {
		return nil
	}
	return &watcher{red: activity.NewRedactor(cfg.Token), detail: cfg.Detail}
}

// totals reports the requests and usage so far. r.mu is held.
func (r *run) totals(requests int) {
	if r.watch == nil {
		return
	}
	a := &Activity{Requests: requests, UsagePartial: r.res.UsagePartial}
	if r.res.Usage != nil {
		u := *r.res.Usage
		a.Usage = &u
	}
	r.emit(Event{Kind: EventActivity, Activity: a})
}

type watched struct {
	r          *run
	op         OperationActivity
	textCut    bool
	out        activity.Output
	begin      time.Time
	stop       func()
	done, idle chan struct{}
}

func (r *run) watchOperation(ctx context.Context, info ToolInfo, c toolCall, begin time.Time) (context.Context, *watched) {
	if r.watch == nil {
		return ctx, nil
	}
	w := &watched{r: r, op: OperationActivity{ToolInfo: info, Action: c.action()}, begin: begin, done: make(chan struct{}), idle: make(chan struct{})}
	w.stop = sync.OnceFunc(func() { close(w.done); <-w.idle })
	var a struct{ Command, Cwd, Path string }
	if _, known := toolFields[c.name]; known && c.args != nil {
		_ = json.Unmarshal(c.args, &a)
	}
	var cut [3]bool
	w.op.Command, cut[0] = r.watch.red.Text(a.Command)
	w.op.Cwd, cut[1] = r.watch.red.Text(a.Cwd)
	w.op.Path, cut[2] = r.watch.red.Text(a.Path)
	w.textCut = cut[0] || cut[1] || cut[2]
	if r.watch.detail && json.Valid(c.rawArgs) {
		w.op.Arguments = c.rawArgs
	}
	w.send(info, false)
	w.op.Arguments = nil
	go w.follow(info)
	return activity.WithOutput(ctx, &w.out), w
}

func (w *watched) follow(info ToolInfo) {
	defer close(w.idle)
	info.Phase = ToolRunning
	ticker := time.NewTicker(activityInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-ticker.C:
			info.Elapsed = time.Since(w.begin)
			w.send(info, true)
		}
	}
}

func (w *watched) send(info ToolInfo, onlyNew bool) {
	op := w.op
	op.ToolInfo = info
	var cut, changed bool
	op.Stdout, op.Stderr, cut, changed = w.out.Preview(w.r.watch.red)
	if onlyNew && !changed {
		return
	}
	op.PreviewTruncated = w.textCut || cut
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	if !w.r.closed {
		w.r.emit(Event{Kind: EventActivity, Activity: &Activity{Operation: &op}})
	}
}

func (w *watched) halt() {
	if w != nil {
		w.stop()
	}
}

func (w *watched) finish(info ToolInfo, res performed) {
	if w != nil {
		w.stop()
		if w.r.watch.detail {
			w.op.Result = &PriorResult{Content: res.text, IsError: res.isErr}
		}
		w.send(info, false)
	}
}
