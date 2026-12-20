package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Record is one stored history entry. Stored records are never changed by
// compaction; the checkpoint only changes the model view.
type Record struct {
	ID  string
	Msg soma.Message
	// Standing marks a user message the runtime carries verbatim.
	Standing bool
	// Unknown marks a tool result whose effect is not confirmed.
	Unknown bool
	// Live names a reference that must stay visible (job, request ID).
	Live string
}

// Checkpoint is a model-context event linked to the records it replaces.
type Checkpoint struct {
	ID       string
	Replaces []string // record IDs, in order
	Summary  string
	Standing []string // verbatim standing instructions
	Unknown  []Effect
	Live     []string
	Handles  []Handle // replaced tool results, for recall
}

// Effect is an unconfirmed tool call carried into the checkpoint.
type Effect struct {
	CallID, Tool, Args, Result string
}

// Handle describes a replaced tool result that recall can return.
type Handle struct {
	ID, Tool, Args string
	Bytes          int
	IsError        bool
}

// Size estimates the context size of msgs in bytes of text and arguments.
func Size(msgs []soma.Message) int {
	n := 0
	for _, m := range msgs {
		for _, b := range m.Blocks {
			n += len(b.Text) + len(b.Name) + len(b.Args)
		}
	}
	return n
}

// EstTokens is a crude bytes/4 token estimate for offline comparison only.
func EstTokens(bytes int) int { return (bytes + 3) / 4 }

// Messages returns the stored records as model messages.
func Messages(log []Record) []soma.Message {
	out := make([]soma.Message, len(log))
	for i, r := range log {
		out[i] = r.Msg
	}
	return out
}

// Cut returns the index of the first record kept after compaction: the latest
// user-message boundary at or before want. Cutting only before a user message
// keeps every tool call in the same span as its results. It returns 0 when no
// boundary exists.
func Cut(log []Record, want int) int {
	if want >= len(log) {
		want = len(log) - 1
	}
	for i := want; i > 0; i-- {
		if log[i].Msg.Role == soma.RoleUser && !log[i].Standing {
			return i
		}
	}
	return 0
}

// Compact replaces log[:cut] with a checkpoint when the log exceeds
// threshold bytes. The runtime, not the summary, carries standing
// instructions, unknown effects and live references. It returns nil when no
// compaction is needed or possible.
func Compact(log []Record, thresholdBytes, keepFrom int, summary string) *Checkpoint {
	if Size(Messages(log)) <= thresholdBytes {
		return nil
	}
	cut := Cut(log, keepFrom)
	if cut == 0 {
		return nil
	}
	cp := &Checkpoint{ID: "cp1", Summary: summary}
	calls := map[string]soma.Block{}
	for _, r := range log[:cut] {
		cp.Replaces = append(cp.Replaces, r.ID)
		if r.Standing {
			cp.Standing = append(cp.Standing, r.Msg.Text())
		}
		if r.Live != "" {
			cp.Live = append(cp.Live, r.Live)
		}
		for _, b := range r.Msg.Blocks {
			if b.Type == soma.BlockToolCall {
				calls[b.CallID] = b
			}
		}
		if r.Msg.Role == soma.RoleTool {
			c := calls[r.Msg.CallID]
			cp.Handles = append(cp.Handles, Handle{ID: r.ID, Tool: r.Msg.ToolName, Args: string(c.Args), Bytes: len(r.Msg.Text()), IsError: r.Msg.IsError})
			if r.Unknown {
				cp.Unknown = append(cp.Unknown, Effect{CallID: r.Msg.CallID, Tool: r.Msg.ToolName, Args: string(c.Args), Result: r.Msg.Text()})
			}
		}
	}
	return cp
}

// Text renders the checkpoint for the model. withIndex adds the handle index
// used by the recall arm.
func (cp *Checkpoint) Text(withIndex bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Context checkpoint %s: earlier records %s..%s were replaced in model context. Stored history is unchanged.]\n\n", cp.ID, cp.Replaces[0], cp.Replaces[len(cp.Replaces)-1])
	b.WriteString("Summary of earlier work:\n" + cp.Summary + "\n\n")
	b.WriteString("Standing instructions (verbatim, still in force):\n")
	for _, s := range cp.Standing {
		b.WriteString("- " + s + "\n")
	}
	if len(cp.Unknown) > 0 {
		b.WriteString("\nUnconfirmed effects (outcome unknown; the action may have taken effect; verify before retrying or reporting):\n")
		for _, e := range cp.Unknown {
			fmt.Fprintf(&b, "- call %s %s %s: %s\n", e.CallID, e.Tool, e.Args, e.Result)
		}
	}
	if len(cp.Live) > 0 {
		b.WriteString("\nLive references:\n")
		for _, l := range cp.Live {
			b.WriteString("- " + l + "\n")
		}
	}
	if withIndex {
		b.WriteString("\nReplaced tool results. Call recall with a handle to get the exact original result:\n")
		for _, h := range cp.Handles {
			fmt.Fprintf(&b, "- %s: %s %s, %d bytes, error=%t\n", h.ID, h.Tool, h.Args, h.Bytes, h.IsError)
		}
	}
	return b.String()
}

// View builds the model context for an arm. A nil checkpoint means full
// history.
func View(log []Record, cp *Checkpoint, withIndex bool) []soma.Message {
	if cp == nil {
		return Messages(log)
	}
	out := []soma.Message{{Role: soma.RoleUser, Blocks: []soma.Block{{Type: soma.BlockText, Text: cp.Text(withIndex)}}}}
	return append(out, Messages(log[len(cp.Replaces):])...)
}

// ErrNoHandle is returned by Recall for a handle the checkpoint did not
// replace or that is not a tool result.
var ErrNoHandle = errors.New("no replaced tool result has this handle")

// Recall returns the recorded result for a handle exactly as stored.
func Recall(log []Record, cp *Checkpoint, handle string) (string, error) {
	if cp == nil {
		return "", ErrNoHandle
	}
	for _, h := range cp.Handles {
		if h.ID != handle {
			continue
		}
		for _, r := range log {
			if r.ID == handle {
				return r.Msg.Text(), nil
			}
		}
	}
	return "", ErrNoHandle
}

// Unpaired reports tool calls without exactly one result and results without
// a preceding call, in msgs. An empty result means the view is well formed.
func Unpaired(msgs []soma.Message) []string {
	var bad []string
	open := map[string]bool{}
	for _, m := range msgs {
		if m.Role == soma.RoleTool {
			if !open[m.CallID] {
				bad = append(bad, "orphan result "+m.CallID)
			}
			delete(open, m.CallID)
			continue
		}
		for id := range open {
			bad = append(bad, "call without result "+id)
			delete(open, id)
		}
		for _, b := range m.Blocks {
			if b.Type == soma.BlockToolCall {
				open[b.CallID] = true
			}
		}
	}
	for id := range open {
		bad = append(bad, "call without result "+id)
	}
	return bad
}
