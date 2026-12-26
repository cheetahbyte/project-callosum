package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

func TestContinuedSideChatIsNotReportedAsANewFollowUp(t *testing.T) {
	turn := runtime.Accepted{ConversationID: "side", RunID: "second", FollowsRunID: "first", SideOf: "parent", SideKind: runtime.SideFollowUp}
	var b strings.Builder
	accepted(&b, turn, "")
	if got := b.String(); !strings.Contains(got, "side_of=parent") || !strings.Contains(got, "follows=first") || strings.Contains(got, "is working") {
		t.Errorf("report = %q", got)
	}
	view := &turnView{observe: func(terminal.Event) {}}
	view.accepted(turn)
	if view.res.Conversation != "side" || view.res.Run != "second" {
		t.Errorf("terminal turn = %+v", view.res)
	}
}
