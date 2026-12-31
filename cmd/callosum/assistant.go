package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantTrigger(sub string, c assistantScheduleArgs, out, errOut io.Writer) int {
	rt := hostRuntime()
	timeout := assistantValue(c.Timeout)
	opt := runtime.TriggerOptions{TriggerID: c.TriggerID, Model: choice{model: assistantValue(c.Model), effort: assistantValue(c.Effort)}.request(inference.Budget{})}
	if sub == "trigger" {
		return runAssistantWork(func(ctx context.Context, observe func(runtime.Event)) (runtime.AssistantWork, inference.Result, error) {
			opt.Observe = observe
			ctx, cancel := runtime.RunContext(ctx, timeout)
			defer cancel()
			return rt.Trigger(ctx, c.ID, opt)
		}, out, errOut)
	}
	return scheduleAssistantWork(rt, c.ID, c.At, runtime.CheckInOptions{TriggerOptions: opt, StartWithin: c.StartWithin, Timeout: timeout}, out, errOut)
}

func assistantAction(sub string, pos []string, out, errOut io.Writer) int {
	rt := hostRuntime()
	var err error
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	var lines []string
	switch sub {
	case "create":
		lines, err = created(rt.CreateAssistant(ctx, pos[0]))
	case "remove":
		var a runtime.Assistant
		a, err = rt.RemoveAssistant(ctx, pos[0])
		lines = []string{fmt.Sprintf("archived=%s name=%q", a.ID, a.Name)}
	case "avatar":
		lines, err = assistantAvatar(ctx, rt, pos)
	case "remember":
		lines, err = remembered(ctx, rt, pos[0], pos[1])
	case "assign":
		lines, err = assigned(ctx, rt, pos[0], pos[1])
	case "end":
		lines, err = ended(rt.EndResponsibility(ctx, pos[0]))
	case "status":
		lines, err = assistantStatus(ctx, rt, pos[0])
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		if _, ok := errors.AsType[*inference.InputError](err); ok {
			return 2
		}
		return 1
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(out, l); err != nil {
			return 1
		}
	}
	return 0
}

func assistantAvatar(ctx context.Context, rt *runtime.Runtime, pos []string) ([]string, error) {
	if len(pos) == 2 {
		return []string{"avatar=" + pos[0]}, rt.SetAssistantAvatarJSON(ctx, pos[0], pos[1])
	}
	a := runtime.AssistantAvatar{Shape: pos[1], Material: pos[2], Color: strings.ToLower(pos[3])}
	return []string{fmt.Sprintf("avatar=%s shape=%s material=%s color=%s", pos[0], a.Shape, a.Material, a.Color)}, rt.SetAssistantAvatar(ctx, pos[0], a)
}

func blank(args []string) bool {
	for _, a := range args {
		if strings.TrimSpace(a) == "" {
			return true
		}
	}
	return false
}

func printText(out io.Writer, text string) int {
	if _, err := fmt.Fprintln(out, text); err != nil {
		return 1
	}
	return 0
}

func created(a runtime.Assistant, err error) ([]string, error) {
	return []string{fmt.Sprintf("assistant=%s name=%q", a.ID, a.Name)}, err
}

func remembered(ctx context.Context, rt *runtime.Runtime, name, text string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if err = rt.Remember(ctx, a.ID, text); err != nil {
		return nil, err
	}
	path, err := rt.MemoryPath(ctx, a.ID)
	return []string{fmt.Sprintf("remembered assistant=%s path=%q", a.ID, path)}, err
}

func assigned(ctx context.Context, rt *runtime.Runtime, name, objective string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	r, err := rt.Assign(ctx, a.ID, objective)
	return []string{fmt.Sprintf("responsibility=%s assistant=%s workspace=%q", r.ID, r.AssistantID, r.Workspace)}, err
}

func ended(r runtime.Responsibility, err error) ([]string, error) {
	return []string{fmt.Sprintf("responsibility=%s assistant=%s state=ended ended=%s", r.ID, r.AssistantID, stamp(r.EndedAt))}, err
}

func scheduleAssistantWork(rt *runtime.Runtime, responsibilityID, atText string, opt runtime.CheckInOptions, out, errOut io.Writer) int {
	at, err := time.Parse(time.RFC3339, atText)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: --at requires an RFC3339 time")
		return 2
	}
	opt.At = at
	opt.Waiting = func(w runtime.CheckInWindow) {
		_, _ = fmt.Fprintf(errOut, "check-in state=waiting due=%s deadline=%s\n", w.At.Format(time.RFC3339Nano), w.Deadline.Format(time.RFC3339Nano))
	}
	return runAssistantWork(func(ctx context.Context, observe func(runtime.Event)) (runtime.AssistantWork, inference.Result, error) {
		opt.Observe = observe
		return rt.ScheduleCheckIn(ctx, responsibilityID, opt)
	}, out, errOut)
}

// runAssistantWork owns the foreground call and renders the ordinary run
// stream followed by its work link, if the trigger reached history.
func runAssistantWork(start func(context.Context, func(runtime.Event)) (runtime.AssistantWork, inference.Result, error), out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var work runtime.AssistantWork
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := start(ctx, observe)
		work = w
		return result, err
	}, out, errOut)
	if work.ID != "" {
		_, _ = fmt.Fprintln(errOut, workLine("trigger="+work.ID, work))
	}
	return code
}

// assistantStatus shows everything recorded about the assistant called
// name. It reads the store only.
func assistantStatus(ctx context.Context, rt *runtime.Runtime, name string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	v, err := rt.InspectAssistant(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	lines := []string{fmt.Sprintf("assistant %s name=%q created=%s", v.Assistant.ID, v.Assistant.Name, stamp(v.Assistant.CreatedAt))}
	if v.MemoryProblem != "" {
		lines = append(lines, fmt.Sprintf("memory path=%q problem=%q", v.MemoryPath, v.MemoryProblem))
	} else {
		lines = append(lines, fmt.Sprintf("memory path=%q text=%q", v.MemoryPath, v.Memory))
	}
	for _, r := range v.Responsibilities {
		state := "active"
		if r.Ended() {
			state = "ended ended=" + stamp(r.EndedAt)
		}
		lines = append(lines, fmt.Sprintf("responsibility %s state=%s workspace=%q created=%s objective=%q", r.ID, state, r.Workspace, stamp(r.CreatedAt), r.Objective))
		for _, w := range r.Work {
			lines = append(lines, workLine("work "+w.ID, w))
		}
	}
	return lines, nil
}

// workLine shows a trigger with its run and the run's outcome; a trigger
// whose run was never accepted shows run=none outcome=not_accepted.
func workLine(head string, w runtime.AssistantWork) string {
	if w.RunID == "" {
		return fmt.Sprintf("%s responsibility=%s triggered=%s run=none outcome=not_accepted", head, w.ResponsibilityID, stamp(w.TriggeredAt))
	}
	return fmt.Sprintf("%s responsibility=%s triggered=%s run=%s conversation=%s outcome=%s live=%t",
		head, w.ResponsibilityID, stamp(w.TriggeredAt), w.RunID, w.ConversationID, w.Outcome, w.Live)
}

func stamp(t time.Time) string { return t.Format(time.RFC3339) }
