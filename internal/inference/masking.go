package inference

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Context masking and recall. When the context of a durable run exceeds its
// limit, older large tool results are replaced in the model context by a
// fixed line that names a handle, and the context_recall tool reads the
// original back in bounded pages. The originals are never changed: a mask
// only selects what a request sends. Nothing is masked below the limit.

const (
	// maskMinBytes is the smallest tool result that can be masked.
	maskMinBytes = 2048
	// recallPageBytes is the most original bytes one context_recall returns.
	recallPageBytes = 16 << 10
	// recallName is the tool that reads a masked result.
	recallName = "context_recall"
)

// lowWater is the context size a batch of masks aims for: three quarters
// of limit. Masking below the limit makes the next batch a later event, so
// a provider cache is invalidated once per batch, not once per request.
func lowWater(limit int) int { return limit - limit/4 }

// MaskedResult identifies a tool result that a request is the first to
// send masked.
type MaskedResult struct {
	// Handle is the operation ID of the result: OperationIntent.OperationID
	// for a result of this run, PriorCall.Handle for an earlier one.
	Handle string
	// Bytes is the size of the original result.
	Bytes int
}

// ContextInfo reports the tool results a request newly masked. Results and
// handles' contents never appear in it.
type ContextInfo struct {
	RequestID    string
	Masked       int // results newly masked by this request
	MaskedBytes  int // the original bytes they hide
	ContextBytes int // the context the request sends, after masking
	Limit        int
}

// recallPage names what a context_recall result re-reads.
type recallPage struct {
	handle string
	offset int
}

// maskSlot is one tool result that is or can be masked.
type maskSlot struct {
	index    int    // of its tool message
	handle   string // the result's operation ID
	tool     string // the name the model called
	detail   string // safe metadata, such as `changed "a.txt"`
	original string
	isError  bool
	masked   bool
	// payload is set for the result of a call the handler ran: workspace
	// output, recallable without running anything again. Only a payload
	// can be masked before the model has seen it.
	payload bool
	// page is set for a context_recall result. Its mask names the original
	// handle and offset; it has no handle of its own.
	page *recallPage
}

// mask is the text sent in place of the result.
func (s *maskSlot) mask() string {
	if s.page != nil {
		return fmt.Sprintf("[Callosum: this recalled page was masked to save context; it has no handle of its own. "+
			"To read it again, call %s with handle %q and offset %d.]", recallName, s.page.handle, s.page.offset)
	}
	meta := "tool=" + s.tool + " bytes=" + strconv.Itoa(len(s.original))
	if s.isError {
		meta += " error=true"
	}
	if s.detail != "" {
		meta += " (" + s.detail + ")"
	}
	return fmt.Sprintf("[Callosum: this tool result was masked to save context; the original is kept unchanged. %s. "+
		"To read it, call %s with handle %q; it returns pages of at most %d bytes.]", meta, recallName, s.handle, recallPageBytes)
}

// window tracks the maskable tool results of one run's messages. A nil
// window masks nothing.
type window struct {
	limit   int
	slots   []*maskSlot          // in message order
	masked  map[string]*maskSlot // recallable originals by handle
	pending []MaskedResult       // masked, not yet recorded with a request
	staged  map[string]*maskSlot // results of the batch being dispatched, by call ID
}

func newWindow(limit int) *window {
	return &window{limit: limit, masked: map[string]*maskSlot{}, staged: map[string]*maskSlot{}}
}

// active reports whether the context holds a mask, so that context_recall
// is offered.
func (w *window) active() bool {
	if w == nil {
		return false
	}
	for _, s := range w.slots {
		if s.masked {
			return true
		}
	}
	return false
}

// add registers the tool message at s.index of msgs and, when s is already
// masked, replaces its text.
func (w *window) add(msgs []soma.Message, s *maskSlot) {
	if w == nil || s.handle == "" {
		return
	}
	w.slots = append(w.slots, s)
	if s.masked {
		w.apply(msgs, s)
	}
}

// apply sends s masked from now on.
func (w *window) apply(msgs []soma.Message, s *maskSlot) {
	s.masked = true
	m := msgs[s.index]
	m.Blocks = []soma.Block{{Type: soma.BlockText, Text: s.mask()}}
	msgs[s.index] = m
	if s.page == nil {
		w.masked[s.handle] = s
	}
}

// relieve masks eligible results of msgs, oldest first, when size exceeds
// the limit, until it is at most the low-water mark or none is left, and
// returns the new size. Results after the latest assistant message have not
// been answered by the model yet and stay in full.
func (w *window) relieve(msgs []soma.Message, size int) int {
	if w == nil || w.limit == 0 || size <= w.limit {
		return size
	}
	answered := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == soma.RoleAssistant {
			answered = i
			break
		}
	}
	target := lowWater(w.limit)
	for _, s := range w.slots {
		if size <= target {
			break
		}
		if s.masked || s.index > answered || len(s.original) < maskMinBytes {
			continue
		}
		size = w.maskNow(msgs, s, size)
	}
	return size
}

// maskNow masks s, notes it for the next request and returns the new size.
func (w *window) maskNow(msgs []soma.Message, s *maskSlot, size int) int {
	w.apply(msgs, s)
	w.pending = append(w.pending, MaskedResult{Handle: s.handle, Bytes: len(s.original)})
	return size - (len(s.original) - len(s.mask()))
}

// fitNewest masks payloads of the newest batch, the results the model has
// not seen, in call order while size exceeds the limit, and returns the new
// size. It runs only when masking what the model has seen was not enough.
// Recalled pages, delegation results and refusal or not-started markers
// are never masked here, so the size can stay over the limit.
func (w *window) fitNewest(msgs []soma.Message, size int) int {
	if w == nil || w.limit == 0 {
		return size
	}
	for _, s := range w.slots {
		if size <= w.limit {
			break
		}
		if s.masked || len(s.original) < maskMinBytes || !s.payload || msgs[s.index].Role != soma.RoleTool || answeredBefore(msgs, s.index) {
			continue
		}
		size = w.maskNow(msgs, s, size)
	}
	return size
}

// answeredBefore reports whether an assistant message follows index i.
func answeredBefore(msgs []soma.Message, i int) bool {
	for _, m := range msgs[i+1:] {
		if m.Role == soma.RoleAssistant {
			return true
		}
	}
	return false
}

// manage masks older results of messages if the context outgrew its limit,
// notes in d what the next request is the first to send masked, and
// returns tools with context_recall once a mask exists.
func (s runInput) manage(messages []soma.Message, d *delivery, tools toolset) ([]soma.Message, toolset) {
	if s.win == nil {
		return messages, tools
	}
	d.contextBytes = s.win.relieve(messages, messageBytes(messages)+len(s.system))
	if d.contextBytes > s.limit {
		d.contextBytes = s.win.fitNewest(messages, d.contextBytes)
	}
	if d.contextBytes > s.limit {
		messages = s.win.compact(messages, len(s.msgs))
		d.contextBytes = messageBytes(messages) + len(s.system)
	}
	d.masked = s.win.take()
	if s.win.active() && !tools.offers(recallName) {
		tools = withRecall(tools)
	}
	return messages, tools
}

// addPrior registers the result of earlier call c, the last of msgs. Only
// a confirmed, retained result can be masked: the markers of unknown,
// unstarted and refused calls always stay.
func (w *window) addPrior(msgs []soma.Message, c PriorCall, text string, isErr bool) {
	if c.State != CallConfirmed || c.Result == nil {
		return
	}
	s := &maskSlot{index: len(msgs) - 1, handle: c.Handle, tool: c.Name, detail: c.Detail, original: text, isError: isErr, masked: c.Result.Masked}
	if c.Name == recallName {
		s.page = pageOf(c.Arguments)
	}
	w.add(msgs, s)
}

// take returns the masks not yet recorded with a request.
func (w *window) take() []MaskedResult {
	if w == nil {
		return nil
	}
	out := w.pending
	w.pending = nil
	return out
}

// stage notes the settled result text of call c of the batch being
// dispatched, so that place can register it once it has a message.
func (w *window) stage(c toolCall, info ToolInfo, text string, isErr bool) {
	if w == nil || c.parent != "" || mcpEffect(info.MCPStatus) == EffectUnknown || remoteEffect(c, info.RemoteStatus) == EffectUnknown {
		return
	}
	s := &maskSlot{handle: info.OperationID, tool: c.name, detail: toolDetail(info), original: text, isError: isErr,
		payload: c.decision == DecisionAllowed && c.name != recallName && !isDelegation(c.name) && info.Outcome != ToolCancelled}
	if c.name == recallName && c.offered {
		s.page = pageOf(c.args)
	}
	w.staged[c.id] = s
}

// place registers the staged results among msgs[from:], the tool messages
// of the dispatched batch.
func (w *window) place(msgs []soma.Message, from int) {
	if w == nil {
		return
	}
	for i := from; i < len(msgs); i++ {
		if s, ok := w.staged[msgs[i].CallID]; ok && msgs[i].Role == soma.RoleTool {
			s.index = i
			w.add(msgs, s)
		}
	}
	clear(w.staged)
}

// pageOf reads the handle and offset of context_recall arguments.
func pageOf(args json.RawMessage) *recallPage {
	var a struct {
		Handle string `json:"handle"`
		Offset int    `json:"offset"`
	}
	_ = json.Unmarshal(args, &a)
	return &recallPage{handle: a.Handle, offset: a.Offset}
}

// toolDetail is the safe metadata of a finished operation, worded like the
// record of an earlier call.
func toolDetail(info ToolInfo) string {
	switch {
	case info.ChangedPath != "":
		return "changed " + strconv.Quote(info.ChangedPath)
	case info.ExitCode != nil:
		return "exit_code=" + strconv.Itoa(*info.ExitCode) + ", workspace effects untracked"
	case info.ShellStatus != "":
		return "shell_status=" + info.ShellStatus + ", workspace effects untracked"
	}
	return ""
}

// recall answers a validated context_recall call: one page of the original
// of a result masked in this run's context, or an error text.
func (w *window) recall(args json.RawMessage) (text string, isErr bool) {
	p := pageOf(args)
	var s *maskSlot
	if w != nil {
		s = w.masked[p.handle]
	}
	if s == nil {
		return fmt.Sprintf("no masked tool result has handle %q in this run's context; pass the handle named by a masked result", p.handle), true
	}
	total := len(s.original)
	if p.offset >= total || !utf8.RuneStart(s.original[p.offset]) {
		return fmt.Sprintf("offset %d does not start a page of this %d-byte result; pass 0 or a next_offset that %s returned", p.offset, total, recallName), true
	}
	end := min(p.offset+recallPageBytes, total)
	for end < total && !utf8.RuneStart(s.original[end]) {
		end--
	}
	header := fmt.Sprintf("[Callosum recall: handle=%s tool=%s offset=%d bytes=%d total_bytes=%d", s.handle, s.tool, p.offset, end-p.offset, total)
	if s.isError {
		header += " error=true"
	}
	if end == total {
		header += " end=true]"
	} else {
		header += " next_offset=" + strconv.Itoa(end) + "]"
	}
	return header + "\n" + s.original[p.offset:end], false
}

var recallSpec = spec(recallName, "Read the original of a tool result that Callosum masked to save context. Pass the handle named by the masked result. "+
	"Returns a header line and at most 16384 bytes of the original from offset; to continue, call again with offset set to next_offset. "+
	"It reads only results masked in this conversation and grants no other access.")

// withRecall adds context_recall to tools.
func withRecall(tools toolset) toolset { return extend(tools, recallSpec) }

// compact projects answered batches into a work record. Keep the original
// message indexes for masking, recall and the durable request log.
func (w *window) compact(msgs []soma.Message, from int) []soma.Message {
	slots := make(map[int]*maskSlot)
	for _, slot := range w.slots {
		slots[slot.index] = slot
	}
	last := len(msgs) - 1
	for last >= from && msgs[last].Role != soma.RoleAssistant {
		last--
	}
	out := append([]soma.Message(nil), msgs[:from]...)
	var record strings.Builder
	for i := from; i < len(msgs); {
		m := msgs[i]
		if i < last && m.Role == soma.RoleAssistant && hasCalls(m) {
			end := i + 1
			for end < last && msgs[end].Role == soma.RoleTool && slots[end] != nil {
				end++
			}
			if end > i+1 && msgs[end].Role != soma.RoleTool {
				for j := i + 1; j < end; j++ {
					slots[j].writeSummary(&record)
				}
				i = end
				continue
			}
		}
		if record.Len() > 0 {
			out = appendUserText(out, "[Callosum: earlier tool work; do not repeat actions"+record.String()+"]")
			record.Reset()
		}
		if m.Role == soma.RoleUser {
			out = appendPrompt(out, m)
		} else {
			out = append(out, m)
		}
		i++
	}
	return out
}

func (s *maskSlot) writeSummary(b *strings.Builder) {
	fmt.Fprintf(b, "\n%s error=%t", s.tool, s.isError)
	if s.detail != "" {
		b.WriteString(" " + s.detail)
	}
	if s.masked && s.page == nil {
		b.WriteString(" handle=" + s.handle)
	}
}
