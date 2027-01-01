package rpc

import (
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

// liveReply is the active root operation's work in progress: the reply
// streamed so far and the tool calls started but not ended. It holds one reply
// and the calls running at once, never finished output. The driver folds each
// root event into it under the lock that publishes the event, so a snapshot
// taken under that lock is exactly the state the following frames advance.
type liveReply struct {
	text, thinking strings.Builder
	truncated      bool            // text or thinking reached maxLiveBytes and stopped growing
	streaming      []string        // tool names from tool_call deltas, in order
	running        []toolStartData // tool_start without its tool_end, in order
}

// maxLiveBytes caps text and thinking together. Escaped, a snapshot stays
// well inside the output queue's 64 MiB, so state cannot overflow it on its
// own; the reply's assistant event still carries the whole message.
const maxLiveBytes = 4 << 20

// liveState is the wire form of liveReply in the state result.
type liveState struct {
	Text           string          `json:"text"`
	Thinking       string          `json:"thinking"`
	StreamingCalls []string        `json:"streaming_calls"`
	RunningCalls   []toolStartData `json:"running_calls"`
	Truncated      bool            `json:"truncated"`
}

// fold applies one root event, with the same rules a client applies to the
// events that follow a state result.
func (l *liveReply) fold(e core.Event) {
	switch e.Kind {
	case core.EvDelta:
		switch e.Delta.Kind {
		case core.DeltaText, core.DeltaThinking:
			switch {
			case l.truncated || l.text.Len()+l.thinking.Len()+len(e.Delta.Text) > maxLiveBytes:
				l.truncated = true
			case e.Delta.Kind == core.DeltaText:
				l.text.WriteString(e.Delta.Text)
			default:
				l.thinking.WriteString(e.Delta.Text)
			}
		case core.DeltaToolCall:
			l.streaming = append(l.streaming, e.Delta.Text)
		case core.DeltaNotice:
			// Notices do not change the live reply.
		}
	case core.EvAssistant, core.EvRetry:
		// The reply is complete, or restarts from the beginning.
		l.clearReply()
	case core.EvRunStart, core.EvRunEnd:
		l.clear()
	case core.EvToolStart:
		if e.Call != nil {
			call := wireBlock(*e.Call) // a copy: the core payload stays the agent's
			l.running = append(l.running, toolStartData{Call: &call, ParentCallID: e.Parent})
		}
	case core.EvToolEnd:
		if e.Call != nil {
			for i, c := range l.running {
				if *c.Call.CallID == e.Call.CallID {
					l.running = append(l.running[:i], l.running[i+1:]...)
					break
				}
			}
		}
	case core.EvNotice, core.EvCheckStart, core.EvCheckEnd, core.EvDelivered, core.EvRunRecord:
		// Events that do not affect the live reply.
	}
}
func (l *liveReply) clearReply() {
	l.text.Reset()
	l.thinking.Reset()
	l.streaming = nil
	l.truncated = false
}

func (l *liveReply) clear() {
	l.clearReply()
	l.running = nil
}

func (l *liveReply) snapshot() *liveState {
	return &liveState{
		Text: l.text.String(), Thinking: l.thinking.String(),
		StreamingCalls: append([]string{}, l.streaming...),
		RunningCalls:   append([]toolStartData{}, l.running...),
		Truncated:      l.truncated,
	}
}
