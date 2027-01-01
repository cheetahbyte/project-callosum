package main

import (
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// openQuestion shows q below the editor. Keys go to the question until it is
// answered, so open panels and a side question close. The run's ticker stops
// while it waits, since waiting for an answer is waiting for input.
func (a *attachUI) openQuestion(q *terminalapi.QuestionEvent) {
	if !offers[questionControls](a.client) {
		a.unsupported("Answering questions")
		return
	}
	a.stopTick()
	a.mcpPanel = nil
	a.closeHostedBtw()
	a.resetHostedFiles()
	a.resultSeq++ // a pending tool result must not cover the question
	a.picker, a.pick, a.menu, a.help, a.result, a.tasks, a.agentPanel = nil, nil, nil, nil, nil, nil, nil
	a.question, a.choice = q, tui.NewChoice(q.Prompt())
}

// closeQuestion drops the open question and restarts the ticker of a run.
func (a *attachUI) closeQuestion() {
	a.question, a.choice = nil, nil
	if a.running {
		a.startTick()
	}
}
