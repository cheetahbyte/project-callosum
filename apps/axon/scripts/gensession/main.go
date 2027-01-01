// Command gensession writes a synthetic long session for the budget script.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

const (
	defaultEntries = 2000
	provider       = "test"
	model          = "m"
)

func main() {
	root := flag.String("root", "", "config root to write the session under")
	cwd := flag.String("cwd", "", "working directory the session belongs to")
	n := flag.Int("entries", defaultEntries, "number of entries to write")
	scale := flag.Int("scale", 1, "factor multiplying the paragraphs of every entry")
	tail := flag.String("tail", "", "when set, text of a final user message")
	flag.Parse()
	if *root == "" || *cwd == "" || *n < 1 || *scale < 1 {
		fmt.Fprintln(os.Stderr, "usage: gensession -root <config root> -cwd <working directory> [-entries N>0] [-scale N>0] [-tail TEXT]")
		os.Exit(2)
	}
	if err := generateWithOptions(*root, *cwd, *n, *scale, *tail); err != nil {
		fmt.Fprintln(os.Stderr, "gensession:", err)
		os.Exit(1)
	}
}

// generateWithOptions writes a log of entries entries (the model change
// included), each message holding scale times the default paragraphs. A
// non-empty tail replaces the last entry with a user message of that text.
func generateWithOptions(root, cwd string, entries, scale int, tail string) error {
	log := session.Create(root, cwd, "")
	if err := log.Append(session.Entry{
		Kind:     session.KindModelChange,
		Provider: provider,
		Model:    model,
		Thinking: "medium",
	}); err != nil {
		return err
	}
	for i := 0; i < entries-1; i++ {
		m := message(i, scale)
		if tail != "" && i == entries-2 {
			m = text(core.RoleUser, tail)
		}
		if err := log.Append(session.Entry{Kind: session.KindMessage, Message: m}); err != nil {
			return err
		}
	}
	fmt.Println(log.Path())
	return nil
}

func text(role core.Role, s string) *core.Message {
	return &core.Message{Role: role, Blocks: []core.Block{{Type: core.BlockText, Text: s}}}
}

func paragraphs(seed, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "Line %d of entry %d: the parser reads the buffer, checks the header, and returns the remaining bytes to the caller without copying them.\n", i, seed)
	}
	return b.String()
}

func message(i, scale int) *core.Message {
	callID := fmt.Sprintf("call_%d", i/3)
	switch i % 3 {
	case 0:
		return text(core.RoleUser, fmt.Sprintf("Please look at module %d and explain what it does.\n", i/3)+paragraphs(i, 4*scale))
	case 1:
		m := text(core.RoleAssistant, "I will read the file first.\n"+paragraphs(i, 20*scale))
		m.Blocks = append(m.Blocks, core.Block{
			Type:   core.BlockToolCall,
			CallID: callID,
			Name:   "read",
			Args:   []byte(fmt.Sprintf(`{"path":"src/module%d.go"}`, i/3)),
		})
		m.Provider, m.Model, m.StopReason = provider, model, core.StopToolCalls
		m.Usage = &core.Usage{Input: 1200, Output: 300, CacheRead: 8000}
		return m
	default:
		m := text(core.RoleTool, paragraphs(i, 30*scale))
		m.CallID, m.ToolName = callID, "read"
		return m
	}
}
