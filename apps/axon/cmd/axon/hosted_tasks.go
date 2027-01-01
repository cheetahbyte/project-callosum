package main

import (
	"context"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

type hostedTaskPanel struct {
	*tui.Tasks
	loading bool
}

func (a *attachUI) hostedTasks(args string) {
	f := strings.Fields(args)
	switch {
	case len(f) == 0:
		a.closeHostedBtw()
		a.resultSeq++
		a.help, a.menu, a.result = nil, nil, nil
		a.tasks = &hostedTaskPanel{Tasks: tui.NewTasks()}
		a.refreshHostedTasks()
	case len(f) == 2 && f[0] == "stop":
		a.stopHostedTask(f[1])
	case len(f) == 2 && f[0] == "output":
		a.openHostedTaskOutput(f[1])
	default:
		a.notice(tui.StyleWarn, "Usage: /tasks [stop <id> | output <id>]")
	}
}

func (a *attachUI) refreshHostedTasks() {
	p := a.tasks
	if p == nil || p.loading {
		return
	}
	tasks, ok := capability[taskControls](a, "/tasks")
	if !ok {
		return
	}
	p.loading = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		jobs, err := tasks.Tasks(ctx)
		return func() {
			if a.tasks != p {
				return
			}
			p.loading = false
			if err != nil {
				a.notice(tui.StyleError, err.Error())
			} else {
				p.Update(taskRows(jobs, time.Now()))
			}
			a.drawAll()
		}, nil
	})
}

func (a *attachUI) hostedTasksKeys() string {
	p := a.tasks
	if p.loading {
		return "loading tasks… · esc close"
	}
	keys := ""
	if row, ok := p.Selected(); ok {
		keys = "↑↓ select · enter output · "
		if row.State == tui.TaskRunning {
			keys += "ctrl+x stop · "
		}
	}
	return keys + "r refresh · esc close"
}

func (a *attachUI) hostedTasksKey(k tui.Key) {
	p := a.tasks
	switch {
	case k.Name == "esc" || k.Name == "ctrl+c":
		a.tasks = nil
	case k.Name == "up" || k.Name == "ctrl+p":
		p.Move(-1)
	case k.Name == "down" || k.Name == "ctrl+n":
		p.Move(1)
	case k.Name == "enter":
		if row, ok := p.Selected(); ok {
			a.openHostedTaskOutput(row.ID)
		}
	case k.Name == "ctrl+x":
		if row, ok := p.Selected(); ok && row.State == tui.TaskRunning && !p.loading {
			a.stopHostedTask(row.ID)
		}
	case k.Rune == 'r' && !k.Alt:
		a.refreshHostedTasks()
	}
	a.drawAll()
}

func (a *attachUI) stopHostedTask(id string) {
	tasks, ok := capability[taskControls](a, "/tasks")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		err := tasks.StopTask(ctx, id)
		return func() {
			if err != nil {
				a.notice(tui.StyleWarn, err.Error())
			} else {
				a.notice(tui.StyleDim, "Stop requested for "+id+".")
			}
			a.refreshHostedTasks()
			a.drawAll()
		}, nil
	})
}

func (a *attachUI) openHostedTaskOutput(id string) {
	tasks, ok := capability[taskControls](a, "/tasks")
	if !ok {
		return
	}
	a.resultSeq++
	seq, panel := a.resultSeq, a.tasks
	a.doRPC(func(ctx context.Context) (func(), error) {
		res, err := tasks.TaskOutput(ctx, id)
		return func() {
			if seq != a.resultSeq || panel != a.tasks {
				return
			}
			if err != nil {
				a.notice(tui.StyleError, err.Error())
			} else {
				title := cleanLine(id) + " · $ " + cleanLine(res.Command)
				if res.LogPath != "" {
					title = cleanLine(id) + " · " + cleanLine(res.LogPath)
				}
				a.help, a.menu = nil, nil
				a.result = tui.NewResultView(title, res.Text)
			}
			a.drawAll()
		}, nil
	})
}
