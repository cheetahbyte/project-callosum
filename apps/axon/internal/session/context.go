package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

// SummaryPrefix introduces the summary that replaces compacted conversation history.
const SummaryPrefix = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n"

// SummarySuffix closes the compacted conversation summary.
const SummarySuffix = "\n</summary>"

// imageBytes is what an image counts toward a tool result's size.
const imageBytes = 4800

// ResultSize is a tool result's text bytes plus 4,800 per image, the size
// a stub names and collapsing compares with collapseMinBytes.
func ResultSize(m core.Message) int {
	size := 0
	for _, b := range m.Blocks {
		switch b.Type {
		case core.BlockText:
			size += len(b.Text)
		case core.BlockImage:
			size += imageBytes
		case core.BlockThinking, core.BlockToolCall:
			// Thinking and tool-call blocks are not counted.
		}
	}
	return size
}

// Stub is what the model sees in place of a collapsed tool result. It is
// built from the original only, so a live session and its replay agree.
func Stub(m core.Message, handle string) string {
	size := ResultSize(m)
	s := fmt.Sprintf("[Tool result collapsed to save context: %s, %s. Call context_recall with handle \"%s\" to see the full output.]",
		m.ToolName, truncate.FormatSize(int64(size)), handle)
	if line, _, _ := strings.Cut(m.Text(), "\n"); line != "" {
		s += "\n" + cut(line, 200)
	}
	return s
}

// applyCollapse replaces each named tool result by its stub in a new slice.
func (l *Log) applyCollapse(e Entry) {
	want := make(map[string]bool, len(e.Handles))
	for _, h := range e.Handles {
		if h != "" {
			want[h] = true
		}
	}
	var msgs []core.Message
	for i, mm := range l.meta {
		if !want[mm.id] || mm.collapsed || l.messages[i].Role != core.RoleTool {
			continue
		}
		if msgs == nil {
			msgs = make([]core.Message, len(l.messages), cap(l.messages))
			copy(msgs, l.messages)
		}
		stub := msgs[i]
		stub.Blocks = []core.Block{{Type: core.BlockText, Text: Stub(stub, mm.id)}}
		msgs[i] = stub
		l.meta[i].collapsed = true
	}
	if msgs != nil {
		l.messages = msgs
	}
	c := e
	l.collapse = &c
	l.afterCollapse = len(l.messages)
}

// applyCompaction rebuilds messages as the summary, its hook context, and
// the messages from FirstKept on, in a new slice, so the dropped messages
// are no longer referenced by the log.
func (l *Log) applyCompaction(e Entry) {
	start := 0
	if l.compaction != nil {
		start = min(1+len(l.compaction.HookContext)+len(l.compaction.WorkdirContext), len(l.messages))
	}
	keep := start
	if e.FirstKept != "" {
		for i := start; i < len(l.meta); i++ {
			if l.meta[i].id == e.FirstKept {
				keep = i
				break
			}
		}
	}
	n := 1 + len(e.HookContext) + len(e.WorkdirContext) + len(l.messages) - keep
	msgs := make([]core.Message, 0, n)
	meta := make([]msgMeta, 0, n)
	msgs = append(msgs, textMessage(SummaryPrefix+e.Summary+SummarySuffix))
	meta = append(meta, msgMeta{injected: true})
	for _, h := range e.HookContext {
		msgs = append(msgs, textMessage(h))
		meta = append(meta, msgMeta{injected: true})
	}
	for _, text := range e.WorkdirContext {
		msgs = append(msgs, textMessage(text))
		meta = append(meta, msgMeta{injected: true})
	}
	msgs = append(msgs, l.messages[keep:]...)
	meta = append(meta, l.meta[keep:]...)
	l.messages, l.meta = msgs, meta
	c := e
	l.compaction = &c
	l.collapse = nil
	l.since = len(msgs)
	l.afterCollapse = 0
}

// EntryID is the entry id of message i of Messages; "" for an in-memory
// synthetic result, the summary, or hook context.
func (l *Log) EntryID(i int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < 0 || i >= len(l.meta) {
		return ""
	}
	return l.meta[i].id
}

// Collapsed reports whether message i of Messages is a collapse stub.
func (l *Log) Collapsed(i int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return i >= 0 && i < len(l.meta) && l.meta[i].collapsed
}

// SinceCompaction is the index in Messages of the first message appended
// after the latest compaction; 0 when there is none.
func (l *Log) SinceCompaction() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.since
}

// SinceCollapse is the index in Messages of the first message appended
// after the latest collapse that follows the latest compaction; 0 when
// there is none.
func (l *Log) SinceCollapse() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.afterCollapse
}

// LastCompaction returns the most recent compaction entry, if any.
func (l *Log) LastCompaction() (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.compaction == nil {
		return Entry{}, false
	}
	return *l.compaction, true
}

// LastCollapse is the latest collapse entry after the latest compaction.
func (l *Log) LastCollapse() (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.collapse == nil {
		return Entry{}, false
	}
	return *l.collapse, true
}

// Recall reads the original tool result whose entry id is handle from the
// file, decoding only the line that carries that id.
func (l *Log) Recall(handle string) (core.Message, bool, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if handle == "" {
		return core.Message{}, false, nil
	}
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return core.Message{}, false, nil
	}
	if err != nil {
		return core.Message{}, false, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	_, off, err := readHeader(r)
	if err != nil {
		return core.Message{}, false, fmt.Errorf("%s: %w", l.path, err)
	}
	// A derived legacy ID is not in the file; find its line by offset instead.
	legacy := strings.HasPrefix(handle, "legacy-")
	quoted, err := json.Marshal(handle)
	if err != nil {
		return core.Message{}, false, err
	}
	needle := append([]byte(`"id":`), quoted...)
	var line []byte
	for {
		line, err = readLine(r, line[:0])
		if errors.Is(err, io.EOF) {
			return core.Message{}, false, nil
		}
		if err != nil {
			return core.Message{}, false, err
		}
		lineOff := off
		off += int64(len(line))
		if legacy {
			var probe Entry
			if probe.ensureID(l.head.ID, lineOff); probe.ID != handle {
				continue
			}
		} else if !bytes.Contains(line, needle) {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.ensureID(l.head.ID, lineOff); e.ID != handle {
			continue
		}
		if e.Kind != KindMessage || e.Message == nil || e.Message.Role != core.RoleTool {
			return core.Message{}, false, nil
		}
		return *e.Message, true, nil
	}
}
