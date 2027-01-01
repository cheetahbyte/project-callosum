package compact

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// imageChars is what an image counts in the estimates, as in Pi.
const imageChars = 4800

// EstimateMessage is ceil(chars/4) of a message: text, thinking, tool call
// names and arguments, and 4,800 characters per image.
func EstimateMessage(m core.Message) int {
	chars := 0
	for _, b := range m.Blocks {
		switch b.Type {
		case core.BlockText, core.BlockThinking:
			chars += utf8.RuneCountInString(b.Text)
		case core.BlockToolCall:
			chars += utf8.RuneCountInString(b.Name) + utf8.RuneCount(b.Args)
		case core.BlockImage:
			chars += imageChars
		}
	}
	return ceil4(chars)
}

func ceil4(chars int) int { return (chars + 3) / 4 }

func sumMessages(msgs []core.Message) int {
	n := 0
	for _, m := range msgs {
		n += EstimateMessage(m)
	}
	return n
}

// fixedTokens is the estimate of the system prompt and the tool specs' JSON.
func fixedTokens(system string, specs []core.ToolSpec) int {
	n := ceil4(utf8.RuneCountInString(system))
	if data, err := json.Marshal(specs); err == nil {
		n += ceil4(len(data))
	}
	return n
}

// lastUsage finds the last assistant message at or after lo whose usage
// can be trusted, as Pi's getAssistantUsage does, walking back from the end.
func lastUsage(msgs []core.Message, lo int) (int, int, bool) {
	for i := len(msgs) - 1; i >= max(lo, 0); i-- {
		m := msgs[i]
		if m.Role != core.RoleAssistant || m.Usage == nil || m.StopReason == core.StopAborted || m.StopReason == core.StopError {
			continue
		}
		if total := m.Usage.Input + m.Usage.CacheRead + m.Usage.CacheWrite + m.Usage.Output; total > 0 {
			return i, total, true
		}
	}
	return 0, 0, false
}

// KeepRecent is how many tokens compaction keeps verbatim: the setting, or
// 40 percent of the window above the reserve when that is smaller, so that
// the kept part alone never reaches the compaction threshold.
func KeepRecent(s config.ContextSettings, window int) int {
	return max(0, min(s.KeepRecentTokens, (window-s.ReserveTokens)*2/5))
}

func validCut(m core.Message) bool { return m.Role != core.RoleTool }

// CutPoint returns the index of the first kept message, or start when there
// is nothing to compact. Walking back from the last message and summing
// estimates, at the first index where the sum reaches keepRecent the cut is
// the first valid cut point at or after it, else the last one before it.
func CutPoint(msgs []core.Message, start, keepRecent int) int {
	sum := 0
	for i := len(msgs) - 1; i >= start; i-- {
		t := EstimateMessage(msgs[i])
		if t == 0 {
			continue
		}
		sum += t
		if sum < keepRecent {
			continue
		}
		for j := i; j < len(msgs); j++ {
			if validCut(msgs[j]) {
				return j
			}
		}
		for j := i - 1; j > start; j-- {
			if validCut(msgs[j]) {
				return j
			}
		}
		return start
	}
	return start
}

// SelectCollapse returns the indexes, at or after start, of the tool
// results larger than minBytes that are not collapsed yet and belong to a
// reply older than the last keepTurns replies.
func SelectCollapse(msgs []core.Message, collapsed func(i int) bool, start, keepTurns, minBytes int) []int {
	boundary, seen := -1, 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == core.RoleAssistant {
			seen++
			if seen == max(keepTurns, 1) {
				boundary = i
				break
			}
		}
	}
	var out []int
	for i := max(start, 0); i < boundary; i++ {
		if msgs[i].Role == core.RoleTool && session.ResultSize(msgs[i]) > minBytes && !collapsed(i) {
			out = append(out, i)
		}
	}
	return out
}
