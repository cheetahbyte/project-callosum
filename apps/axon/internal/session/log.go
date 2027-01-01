package session

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
)

// These values identify the kinds of entries stored in a session log.
const (
	KindMessage     = "message"
	KindModelChange = "model_change"
	KindCwd         = "cwd"
	KindInjected    = "injected"
	KindCollapse    = "collapse"
	KindCompaction  = "compaction"
	// KindSubagent is a subagent log's first entry: Source the definition
	// name, Text the description. In a parent's log it records the end of a
	// child's run, with Child and the run's Usage. Replay skips it except
	// for the totals.
	KindSubagent = "subagent"
	// KindUsage records the usage of a request that left no message, such
	// as a failed summary request (Source "compaction").
	KindUsage = "usage"
	// KindStore is a value a codemode script stored: Key and Value. Replay
	// applies these over the whole log, also before the latest compaction.
	KindStore = "codemode_store"
	// KindCheck is one completion gate result: Text the check command, Path
	// its instruction file, Paths the open plan steps. Replay skips it.
	KindCheck = "check"
	// KindRunRecord is the ended work record; replay and history skip it.
	KindRunRecord = "run_record"
	// KindMode is a change of the session's mode: Text ModeReadOnly or
	// ModeNormal. The mode message is an injected entry with source "mode".
	KindMode = "mode"
	// KindCompress is one attempt to send a trs summary of bash output: Text
	// the trs parse arguments, Source the trs version, Path the kept raw
	// output, ElapsedMS the time spent in trs. Replay skips it.
	KindCompress = "compress"
	// KindToolNested records one tool call executed inside a parent call
	// (such as codemode): Source the parent call id, Path the nested call id,
	// Text the tool name, Passed whether it succeeded, ElapsedMS wall time.
	// An entry with Passed nil is an intent, synced before a call that is not
	// replay-safe runs. Replay keeps them only to describe the nested calls
	// of a parent call with no result.
	KindToolNested = "tool_nested"
	// KindRetry records a provider retry attempt: Provider and Model the
	// target, Text the error, ElapsedMS the retry delay. Replay skips it.
	KindRetry = "retry"
	// KindClient is an entry an RPC client appended through a Submission:
	// ClientKind and Data are the client's, uninterpreted; Message, when
	// present, is a user message the model sees from then on. It neither
	// starts nor finishes a reply.
	KindClient = "client"
	// KindToolIntent is saved, synced, before a top-level tool call runs:
	// CallID the call, Text the tool name, Replay whether the tool was safe
	// to run again then. A call with intents and no result may have taken
	// effect. Replay counts them toward MaxToolAttempts.
	KindToolIntent = "tool_intent"
	// KindStop records why a run with an unfinished reply ended early: Text
	// StopAborted or StopInterrupted. A crash leaves none. Any later message
	// clears it.
	KindStop = "stop"
)

// These values describe why a run stopped before completing.
const (
	StopAborted     = "aborted"     // the user stopped the run
	StopInterrupted = "interrupted" // the process shut down during the run
)

// MaxToolAttempts bounds how often one call runs, its first run included,
// across restarts: a replay-safe call that has used them up gets an unknown
// outcome instead of another run.
const MaxToolAttempts = 3

// These values identify the session's read-only and normal modes.
const (
	ModeReadOnly = "read-only"
	ModeNormal   = "normal"
)

const formatVersion = 1

// AbortedText is the result of an explicitly aborted tool call.
const AbortedText = "operation aborted"

// UnknownOutcomeText is the result of a call that may have run but has no
// saved result.
const UnknownOutcomeText = "Tool outcome unknown: no result was saved. The action may have taken effect. Verify before retrying."

const fileTimeLayout = "2006-01-02T15-04-05.000Z"

// Entry is a record in a session log.
type Entry struct {
	Record         json.RawMessage `json:"record,omitempty"` // run_record
	IdempotencyKey string          `json:"idempotencyKey,omitempty"`
	Kind           string          `json:"kind"`
	ID             string          `json:"id"`
	Time           time.Time       `json:"time"`
	Message        *core.Message   `json:"message,omitempty"`
	Provider       string          `json:"provider,omitempty"`
	Model          string          `json:"model,omitempty"`
	Thinking       string          `json:"thinking,omitempty"`
	Source         string          `json:"source,omitempty"`
	Text           string          `json:"text,omitempty"`
	Path           string          `json:"path,omitempty"`
	Paths          []string        `json:"paths,omitempty"`

	Handles        []string `json:"handles,omitempty"`       // collapse: entry ids of the collapsed tool results
	TokensBefore   int      `json:"tokensBefore,omitempty"`  // collapse: character estimate; compaction: usage estimate
	TokensAfter    int      `json:"tokensAfter,omitempty"`   // collapse: character estimate after the batch
	Summary        string   `json:"summary,omitempty"`       // compaction, with the file lists
	FirstKept      string   `json:"firstKept,omitempty"`     // compaction: id of the first entry kept verbatim
	ReadFiles      []string `json:"readFiles,omitempty"`     // compaction
	ModifiedFiles  []string `json:"modifiedFiles,omitempty"` // compaction
	HookContext    []string `json:"hookContext,omitempty"`   // compaction: SessionStart context, placed after the summary
	WorkdirContext []string `json:"workdirContext,omitempty"`
	WorkdirPaths   []string `json:"workdirPaths,omitempty"`

	Usage       *core.Usage `json:"usage,omitempty"`        // compaction and usage: what the summary request cost; subagent: the child's run
	Child       string      `json:"child,omitempty"`        // subagent, in a parent's log: the child's session id
	CanDelegate bool        `json:"can_delegate,omitempty"` // subagent first entry: original spawn capability

	Mode string `json:"mode,omitempty"` // injected with source "mode": the mode the message describes

	ClientKind string          `json:"clientKind,omitempty"` // client
	Data       json.RawMessage `json:"data,omitempty"`       // client: the client's JSON
	Metadata   json.RawMessage `json:"metadata,omitempty"`   // submitted user message: the client's JSON, uninterpreted

	CallID string `json:"callId,omitempty"` // tool_intent
	Replay bool   `json:"replay,omitempty"` // tool_intent: the tool was replay-safe

	Key   string          `json:"key,omitempty"`   // codemode_store
	Value json.RawMessage `json:"value,omitempty"` // codemode_store: the JSON value

	ExitCode  *int  `json:"exitCode,omitempty"`  // check
	Passed    *bool `json:"passed,omitempty"`    // check, tool_nested
	ElapsedMS int64 `json:"elapsedMs,omitempty"` // check, compress, message (model/tool wall time), tool_nested, retry (delay)

	RawBytes  int64  `json:"rawBytes,omitempty"`  // compress
	SentBytes int64  `json:"sentBytes,omitempty"` // compress: footer excluded
	Fallback  string `json:"fallback,omitempty"`  // compress: why the raw output was sent

	TraceID      string `json:"traceId,omitempty"`      // W3C trace id correlating axon and soma
	SpanID       string `json:"spanId,omitempty"`       // W3C span id of this entry
	ParentSpanID string `json:"parentSpanId,omitempty"` // W3C parent span id
}

type header struct {
	Kind    string    `json:"kind"`
	Version int       `json:"version"`
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Cwd     string    `json:"cwd"`
	Parent  string    `json:"parent,omitempty"`
}

// Log stores a session's entries and tracks the state derived from them.
type Log struct {
	mu          sync.Mutex
	keys        map[string]string
	pending     map[string]*Submission
	writeErr    error // uncertain tail: reopen before writing again
	syncFile    func(*os.File) error
	unfinished  bool   // last durable message still needs an assistant reply
	interrupted bool   // unfinished at reopen and not aborted, cleared by any reply or an abort
	stopped     string // Text of the last stop entry, cleared by a message
	head        header
	path        string
	top         string // the highest directory the barrier syncs; see barrierTop
	written     bool
	dirsSynced  bool  // this writer synced the file's directory chain after publishing it
	size        int64 // end of the last complete line of the file
	// messages is replaced, never changed in place, by a collapse or a
	// compaction, because Messages hands out views of it.
	messages []core.Message
	meta     []msgMeta // parallel to messages
	blobs    *blobStore
	model    *Entry
	workdir  string
	// unanswered holds, in call order, the calls of the last assistant
	// message that have no result in messages yet. A result written before
	// an earlier call's waits in its pendingCall until that one arrives.
	unanswered []pendingCall
	nested     nestedLedger // nested calls of the calls of the last assistant message
	usage      core.Usage   // of every assistant message applied, also ones later dropped from memory

	compaction    *Entry // the latest compaction
	collapse      *Entry // the latest collapse after it
	since         int    // index of the first message appended after the latest compaction
	afterCollapse int    // index of the first message appended after the latest collapse

	stored     map[string]json.RawMessage // codemode_store entries of the whole log, normalized
	storedSize int                        // total code points of the values of stored

	readOnly  bool // the last mode entry
	delivered bool // the mode the last injected entry with source "mode" described
}

// pendingCall is an unanswered call and the result, if any, that waits for
// the calls before it.
type pendingCall struct {
	call    core.Block
	result  *core.Message
	id      string // the result's entry id
	intents int    // tool_intent entries saved for the call
	replay  bool   // the last intent's Replay
}

// msgMeta is what the log knows about one message of messages.
type msgMeta struct {
	id        string // entry id; "" for a synthetic tool result, the summary, or hook context
	injected  bool
	paths     []string
	collapsed bool
}

// Create initializes a new session log under root for the given working directory and parent.
func Create(root, cwd, parentID string) *Log {
	now := time.Now().UTC()
	id := newID()
	dir := filepath.Join(root, "sessions", encodeCwd(cwd))
	return &Log{
		syncFile: (*os.File).Sync,
		head:     header{Kind: "session", Version: formatVersion, ID: id, Time: now, Cwd: cwd, Parent: parentID},
		path:     filepath.Join(dir, now.Format(fileTimeLayout)+"_"+id+".jsonl"),
		top:      barrierTop(root),
		blobs:    &blobStore{dir: filepath.Join(dir, id+".blobs")},
	}
}

// Open loads an existing session log from path.
func Open(path string) (*Log, error) { return openWithSync(path, (*os.File).Sync) }

func openWithSync(path string, syncFile func(*os.File) error) (*Log, error) {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)

	head, valid, err := readHeader(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	l := &Log{
		syncFile: syncFile,
		head:     head,
		path:     path,
		top:      openTop(path, head.Cwd),
		written:  true,
		blobs:    &blobStore{dir: filepath.Join(filepath.Dir(path), head.ID+".blobs")},
	}
	complete, torn, err := replay(r, head.ID, valid, l.apply)
	if err != nil {
		return nil, err
	}
	if torn {
		if err := os.Truncate(path, valid+complete); err != nil {
			return nil, fmt.Errorf("dropping torn last line: %w", err)
		}
	}
	// A keyed record may have survived a failed barrier in the prior writer,
	// which may also have created any of the file's directories.
	if torn || len(l.keys) > 0 {
		if err := l.syncPath(path); err != nil {
			return nil, err
		}
	}
	if len(l.keys) > 0 {
		if err := l.syncDirs(filepath.Dir(path)); err != nil {
			return nil, err
		}
		l.dirsSynced = true
	}
	l.interrupted = l.unfinished && l.stopped != StopAborted
	l.size = valid + complete
	if l.interrupted {
		l.keepReplayable()
	} else {
		l.answerDangling()
	}
	return l, nil
}

// replayChunk is how much of a log one decoder takes at a time.
const replayChunk = 256 << 10

// replay decodes the entries of r on several goroutines, a chunk of whole
// lines each, and passes them to apply in file order; lines that do not
// decode are skipped. It returns the length of the complete lines and
// whether a last line lacks its newline.
func replay(r io.Reader, sessionID string, start int64, apply func(Entry)) (complete int64, torn bool, err error) {
	workers := max(1, runtime.GOMAXPROCS(0))
	chunks := make(chan chan []Entry, workers)
	var readErr error
	go func() {
		defer close(chunks)
		var carry []byte
		for {
			buf := make([]byte, len(carry), len(carry)+max(replayChunk, len(carry)))
			copy(buf, carry)
			n, err := io.ReadFull(r, buf[len(carry):cap(buf)])
			buf = buf[:len(carry)+n]
			end := bytes.LastIndexByte(buf, '\n') + 1
			carry = buf[end:]
			if end > 0 {
				off := start + complete
				complete += int64(end)
				out := make(chan []Entry, 1)
				chunks <- out
				go func(lines []byte) { out <- decodeLines(lines, sessionID, off) }(buf[:end])
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				torn = len(carry) > 0
				return
			}
			if err != nil {
				readErr = err
				return
			}
		}
	}()
	for out := range chunks {
		for _, e := range <-out {
			apply(e)
		}
	}
	return complete, torn, readErr
}

func decodeLines(b []byte, sessionID string, off int64) []Entry {
	entries := make([]Entry, 0, bytes.Count(b, []byte{'\n'}))
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		var e Entry
		if json.Unmarshal(b[:i+1], &e) == nil {
			e.ensureID(sessionID, off)
			entries = append(entries, e)
		}
		off += int64(i + 1)
		b = b[i+1:]
	}
	return entries
}

// readLine appends the next line of r to buf, so that replay reuses one
// buffer instead of allocating every line.
func readLine(r *bufio.Reader, buf []byte) ([]byte, error) {
	for {
		frag, err := r.ReadSlice('\n')
		buf = append(buf, frag...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
	}
}

// Append adds an entry to the log without returning its position.
func (l *Log) Append(e Entry) error {
	_, err := l.AppendAt(e)
	return err
}

// AppendDurable is Append that returns only after the entry is synced to
// storage, with the directories leading to the file.
func (l *Log) AppendDurable(e Entry) error {
	if e.IdempotencyKey != "" {
		return errors.New("keyed entry requires a submission reservation")
	}
	line, err := encodeEntry(&e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.appendLocked(e, line, true)
}

// AppendAt is Append that also returns the byte offset of e's line in the
// file.
func (l *Log) AppendAt(e Entry) (int64, error) {
	if e.IdempotencyKey != "" {
		return 0, errors.New("keyed entry requires a submission reservation")
	}
	line, err := encodeEntry(&e)
	if err != nil {
		return 0, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.appendLocked(e, line, false); err != nil {
		return 0, err
	}
	return l.size - int64(len(line)), nil
}

// End is the end of the last complete line of the file: where the next
// entry goes, and as far as a History of the file may read.
func (l *Log) End() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size
}

// encodeEntry gives e an id and a time when it has none and returns its line.
func encodeEntry(e *Entry) ([]byte, error) {
	if e.ID == "" {
		e.ID = newShortID()
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// appendLocked writes line, the encoding of e, and applies e. A durable
// append, a submission, returns only after the file and every directory
// leading to it are synced. The caller holds l.mu.
func (l *Log) appendLocked(e Entry, line []byte, durable bool) error {
	if l.writeErr != nil {
		return l.writeErr
	}
	if !l.written {
		n, err := l.publishLocked(line)
		if err != nil {
			return err
		}
		l.written = true
		l.size += n
	} else {
		f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		_, err = f.Write(line)
		if err == nil && durable {
			err = l.syncFile(f)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			l.writeErr = err
			return err
		}
		l.size += int64(len(line))
	}
	// Retry the whole chain until one pass succeeds: a directory that already
	// exists may be one a failed attempt created and never synced.
	if durable && !l.dirsSynced {
		if err := l.syncDirs(filepath.Dir(l.path)); err != nil {
			l.writeErr = err
			return err
		}
		l.dirsSynced = true
	}
	l.apply(e)
	return nil
}

// publishLocked writes the header and line to a synced temporary file and
// publishes it at the session path, so the path never shows a torn header and
// never replaces an existing file. A failure leaves nothing at the path.
func (l *Log) publishLocked(line []byte) (int64, error) {
	head, err := json.Marshal(l.head)
	if err != nil {
		return 0, err
	}
	data := append(append(head, '\n'), line...)
	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = l.syncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = publish(f.Name(), l.path)
	}
	if err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

// apply skips unknown kinds, and subagent entries.
func (l *Log) apply(e Entry) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	switch e.Kind {
	case KindMessage:
		m := e.Message
		if m == nil {
			return
		}
		if m.Role == core.RoleUser {
			l.addKey(e)
		}
		if m.Role != core.RoleTool {
			l.answerDangling()
		}
		if m.Role != core.RoleTool || !l.answered(m, e.ID) {
			l.messages = append(l.messages, *m)
			l.meta = append(l.meta, msgMeta{id: e.ID})
		}
		if m.Role == core.RoleAssistant {
			l.nested.reset()
			if m.Usage != nil {
				l.usage.Add(*m.Usage)
			}
			for _, b := range m.Blocks {
				if b.Type == core.BlockToolCall {
					l.unanswered = append(l.unanswered, pendingCall{call: b})
				}
			}
		}
		l.unfinished = m.Role == core.RoleUser || m.Role == core.RoleTool || len(l.unanswered) > 0
		// A new reply starts a live turn: its calls are never replays.
		if !l.unfinished || m.Role == core.RoleAssistant {
			l.interrupted = false
		}
		l.stopped = ""
	case KindToolIntent:
		for i := range l.unanswered {
			if p := &l.unanswered[i]; p.call.CallID == e.CallID && p.result == nil {
				p.intents++
				p.replay = e.Replay
				break
			}
		}
	case KindToolNested:
		l.nested.note(e)
	case KindStop:
		l.stopped = e.Text
		if e.Text == StopAborted {
			l.interrupted = false
		}
	case KindClient:
		l.addKey(e)
		// Leaves unfinished alone: an idle append is no interrupted run.
		if m := e.Message; m != nil && m.Role == core.RoleUser && len(m.Blocks) > 0 {
			l.answerDangling()
			l.messages = append(l.messages, *m)
			l.meta = append(l.meta, msgMeta{id: e.ID, injected: true})
		}
	case KindModelChange:
		l.model = &e
	case KindCwd:
		l.workdir = e.Path
	case KindMode:
		l.readOnly = e.Text == ModeReadOnly
	case KindInjected:
		if e.Source == "mode" {
			l.delivered = e.Mode == ModeReadOnly
		}
		l.answerDangling()
		l.messages = append(l.messages, textMessage(e.Text))
		l.meta = append(l.meta, msgMeta{id: e.ID, injected: true, paths: e.Paths})
	case KindCollapse:
		l.answerDangling()
		l.applyCollapse(e)
	case KindCompaction:
		l.answerDangling()
		l.applyCompaction(e)
		l.addUsage(e.Usage)
	case KindUsage, KindSubagent:
		l.addUsage(e.Usage)
	case KindStore:
		if e.Key == "" || len(e.Value) == 0 {
			return
		}
		v, n, err := NormalizeStoreValue(e.Value)
		if err != nil {
			return
		}
		if l.stored == nil {
			l.stored = map[string]json.RawMessage{}
		}
		l.storedSize += n - utf8.RuneCount(l.stored[e.Key])
		l.stored[e.Key] = v
	}
}

func (l *Log) addKey(e Entry) {
	if e.IdempotencyKey == "" {
		return
	}
	if l.keys == nil {
		l.keys = make(map[string]string)
	}
	l.keys[e.IdempotencyKey] = e.ID
}

// Stored returns the value a script stored under key; the last write wins.
func (l *Log) Stored(key string) (json.RawMessage, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.stored[key]
	return v, ok
}

// StoredSize is the total length of all stored values, in code points of
// their normalized JSON (NormalizeStoreValue).
func (l *Log) StoredSize() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.storedSize
}

func (l *Log) addUsage(u *core.Usage) {
	if u != nil {
		l.usage.Add(*u)
	}
}

func textMessage(text string) core.Message {
	return core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
}

// answered stores m, the result in entry id, with its unanswered call, then
// moves every result no earlier call still waits on into messages, so
// results keep call order whatever order they were written in. It reports
// false when m answers no unanswered call.
func (l *Log) answered(m *core.Message, id string) bool {
	i := 0
	for i < len(l.unanswered) && (l.unanswered[i].call.CallID != m.CallID || l.unanswered[i].result != nil) {
		i++
	}
	if i == len(l.unanswered) {
		return false
	}
	l.unanswered[i].result, l.unanswered[i].id = m, id
	for len(l.unanswered) > 0 && l.unanswered[0].result != nil {
		p := l.unanswered[0]
		l.messages = append(l.messages, *p.result)
		l.meta = append(l.meta, msgMeta{id: p.id})
		l.unanswered = l.unanswered[1:]
	}
	if len(l.unanswered) == 0 {
		l.unanswered = nil
	}
	return true
}

// answerDangling moves the waiting results to messages in call order and
// pairs calls with missing results for provider replay only. A missing
// result says nothing about whether the tool changed anything.
func (l *Log) answerDangling() {
	for _, p := range l.unanswered {
		if p.result != nil {
			l.messages = append(l.messages, *p.result)
			l.meta = append(l.meta, msgMeta{id: p.id})
			continue
		}
		l.messages = append(l.messages, l.unknownResult(p.call))
		l.meta = append(l.meta, msgMeta{})
	}
	l.unanswered = nil
}

// unknownResult is the result of call when none was saved, with what the
// log knows of its nested calls.
func (l *Log) unknownResult(call core.Block) core.Message {
	return core.Message{
		Role:     core.RoleTool,
		CallID:   call.CallID,
		ToolName: call.Name,
		Blocks:   []core.Block{{Type: core.BlockText, Text: UnknownOutcomeText + l.nested.report(call.CallID)}},
		IsError:  true,
	}
}

// keepReplayable is answerDangling for an interrupted log, except that a
// call whose last intent was replay-safe and that has attempts left stays
// unanswered, for Replays.
func (l *Log) keepReplayable() {
	for i := range l.unanswered {
		if p := &l.unanswered[i]; p.result == nil && (!p.replay || p.intents >= MaxToolAttempts) {
			m := l.unknownResult(p.call)
			p.result = &m
		}
	}
	for len(l.unanswered) > 0 && l.unanswered[0].result != nil {
		p := l.unanswered[0]
		l.messages = append(l.messages, *p.result)
		l.meta = append(l.meta, msgMeta{id: p.id})
		l.unanswered = l.unanswered[1:]
	}
	if len(l.unanswered) == 0 {
		l.unanswered = nil
	}
}

// Replays returns, in call order, the calls of an interrupted reply that may
// run again: each was saved replay-safe, has no result, and has attempts
// left. The caller must check the tool's current policy and answer every
// call it returns, with a run or an unknown outcome. A call that ran out of
// attempts or was last saved unsafe since Open gets its unknown outcome here.
func (l *Log) Replays() []core.Block {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.interrupted {
		return nil
	}
	l.keepReplayable()
	var calls []core.Block
	for _, p := range l.unanswered {
		if p.result == nil {
			calls = append(calls, p.call)
		}
	}
	return calls
}

// MarkStopped saves a stop entry with reason, StopAborted or
// StopInterrupted, when the log has an unfinished reply.
func (l *Log) MarkStopped(reason string) error {
	l.mu.Lock()
	unfinished := l.written && l.unfinished
	l.mu.Unlock()
	if !unfinished {
		return nil
	}
	return l.AppendDurable(Entry{Kind: KindStop, Text: reason})
}

// Aborted reports whether the user stopped the last run and no message has
// been saved since.
func (l *Log) Aborted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stopped == StopAborted
}

// Messages returns a snapshot that later appends, collapses, and
// compactions leave untouched.
func (l *Log) Messages() []core.Message {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.messages[:len(l.messages):len(l.messages)]
}

// Injected reports whether message i of Messages comes from an injected
// entry, a client entry, a compaction summary, or its hook context, rather
// than from the user.
func (l *Log) Injected(i int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return i >= 0 && i < len(l.meta) && l.meta[i].injected
}

// WorkingDir returns the current working directory, falling back to the initial one.
func (l *Log) WorkingDir() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.workdir == "" {
		return l.Cwd()
	}
	return l.workdir
}

// ContextPaths returns the distinct paths recorded for injected project context.
func (l *Log) ContextPaths() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var paths []string
	seen := make(map[string]bool)
	add := func(files []string) {
		for _, path := range files {
			if !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
		}
	}
	for _, meta := range l.meta {
		add(meta.paths)
	}
	if l.compaction != nil {
		add(l.compaction.WorkdirPaths)
	}
	return paths
}

// InjectedPaths returns the project context paths recorded for entry index i, if any.
func (l *Log) InjectedPaths(i int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < 0 || i >= len(l.meta) {
		return nil
	}
	return l.meta[i].paths
}

// Model returns the provider, model, and thinking level of the last model_change entry.
func (l *Log) Model() (provider, model, thinking string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.model == nil {
		return "", "", "", false
	}
	return l.model.Provider, l.model.Model, l.model.Thinking, true
}

// Mode is the mode of the last mode entry, normal when there is none, and
// whether it differs from the mode the last delivered mode message described
// (normal when none was delivered).
func (l *Log) Mode() (readOnly, pendingMessage bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readOnly, l.readOnly != l.delivered
}

// Saved reports whether the session file exists, that is whether an entry
// has been appended or the log was opened from a file.
func (l *Log) Saved() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.written
}

// Usage is the sum over every assistant message applied, including ones
// later dropped from memory, of the summary requests recorded in
// compaction and usage entries, and of the child runs recorded in subagent
// entries.
func (l *Log) Usage() core.Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.usage
}

// Parent is the header's parent session id; "" for a top-level session.
func (l *Log) Parent() string { return l.head.Parent }

// ID returns the session identifier.
func (l *Log) ID() string { return l.head.ID }

// Path returns the path to the session log file.
func (l *Log) Path() string { return l.path }

// Cwd returns the session's initial working directory.
func (l *Log) Cwd() string { return l.head.Cwd }

// Blobs returns the session's blob store.
func (l *Log) Blobs() core.BlobStore { return l.blobs }

func encodeCwd(cwd string) string {
	sep := string(filepath.Separator)
	return "--" + strings.ReplaceAll(strings.TrimPrefix(filepath.Clean(cwd), sep), sep, "-") + "--"
}

func newID() string {
	var b [16]byte
	var msBuf [8]byte
	binary.BigEndian.PutUint64(msBuf[:], uint64(max(0, time.Now().UnixMilli())))
	copy(b[:6], msBuf[2:])
	rand.Read(b[6:])
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func newShortID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// readHeader returns the header and the byte length of its line.
func readHeader(r *bufio.Reader) (header, int64, error) {
	var h header
	first, err := r.ReadBytes('\n')
	if err != nil {
		return h, 0, errors.New("no complete session header")
	}
	if json.Unmarshal(first, &h) != nil || h.Kind != "session" {
		return h, 0, errors.New("not a session file")
	}
	return h, int64(len(first)), nil
}
