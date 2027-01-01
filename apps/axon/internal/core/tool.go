package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// BlobStore stores and retrieves named binary data.
type BlobStore interface {
	Put(data []byte, ext string) (name string, err error)
	Create(ext string) (name string, w io.WriteCloser, err error)
	Get(name string) ([]byte, error)
	Path(name string) string
}

// BashSettings configures the shell environment, output compression, and backgrounding.
type BashSettings struct {
	Prefix     string            `json:"prefix"`
	PrefixSkip []string          `json:"prefixSkip"`
	Env        map[string]string `json:"env"`
	Compress   *bool             `json:"compress"` // nil compresses
	// BackgroundAfter is the seconds after which a foreground command moves
	// to the background; nil or negative means 30, zero never.
	BackgroundAfter *float64 `json:"backgroundAfter"`
}

// Workdir reads and changes the working directory used by tools.
type Workdir interface {
	Dir() string
	Change(path string, announce bool) (string, error)
}

// Observer receives command and file observations as they happen. Its methods
// are safe for concurrent use and never block. They may be called while a job
// manager lock is held, so they must not call back into the manager.
type Observer interface {
	// Launched reports a started bash process. The returned function is called
	// exactly once when the process settles.
	Launched(Launch) func(Outcome)
	// Changed reports a successful file change by its resolved path.
	Changed(path string)
}

// Launch describes a started bash process.
type Launch struct{ Command, Dir, Prefix, Origin string }

const (
	OriginMain     = "main"
	OriginScript   = "script"
	OriginSubagent = "subagent"
	OriginGate     = "gate"
)

type originObserver struct {
	Observer
	origin string
}

func (o originObserver) Launched(l Launch) func(Outcome) {
	l.Origin = o.origin
	return o.Observer.Launched(l)
}

// WithOrigin returns an observer reporting launches under origin, or nil.
func WithOrigin(o Observer, origin string) Observer {
	if o == nil {
		return nil
	}
	return originObserver{Observer: o, origin: origin}
}

// ToolEnv carries the working directory, session cwd, and blob store a tool
// runs with.
type ToolEnv struct {
	Observe Observer // nil: nothing is observed
	Workdir Workdir
	Cwd     string
	Blobs   BlobStore
	Bash    BashSettings
	Jobs    Jobs // background commands of the session
	User    User // nil when no user is present (axon ask)

	Nested Nested // nil outside an agent
}

// Nested lets a running tool ask the agent to run other tool calls as if the
// model had made them.
type Nested interface {
	// Specs lists every tool of the agent the caller runs in.
	Specs() []ToolSpec
	// Call runs one tool call under the call that is running in ctx.
	Call(ctx context.Context, name string, args json.RawMessage) ToolResult
	// CallBatch runs calls like Call, at most maxConcurrent at a time, and
	// returns one result per call in input order. Writes to one file run in
	// input order.
	CallBatch(ctx context.Context, calls []NestedCall, maxConcurrent int) []ToolResult
}

// NestedCall is one call of a batch.
type NestedCall struct {
	Name string
	Args json.RawMessage
}

type callKey struct{}
type parentKey struct{}
type cwdKey struct{}

// WithCwd stores the session working directory in ctx.
func WithCwd(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, cwdKey{}, dir)
}

// Cwd returns the session working directory stored in ctx, or "" if unset.
func Cwd(ctx context.Context) string {
	dir, _ := ctx.Value(cwdKey{}).(string)
	return dir
}

// WithCall returns ctx carrying the id of the tool call that runs in it.
func WithCall(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, callKey{}, id)
}

// CallID returns the id WithCall stored, or "".
func CallID(ctx context.Context) string {
	id, _ := ctx.Value(callKey{}).(string)
	return id
}

// WithParent returns ctx carrying the id of the call a nested call runs under.
func WithParent(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, parentKey{}, id)
}

// Parent returns the id WithParent stored, or "".
func Parent(ctx context.Context) string {
	id, _ := ctx.Value(parentKey{}).(string)
	return id
}

// ToolResult is the outcome of a tool run.
type ToolResult struct {
	Outcome  *Outcome // bash settlement; never saved or sent to the model
	Blocks   []Block
	IsError  bool
	Detail   string       // short cause of an error, for traces; never saved or sent to the model
	Change   *FileChange  // set by a FileWriter on success; never saved
	Compress *Compression // set by bash when a trs parser matched; never saved
}

// Compression is one attempt to replace a command's output with a trs
// summary. Fallback is empty when the summary was sent, else why it was not.
type Compression struct {
	Parser    string // trs parse arguments
	Version   string // first line of `trs --version`
	Path      string // the kept raw output, when the summary was sent
	Fallback  string // exit, empty, missing, nofile, error, timeout, larger
	RawBytes  int64
	SentBytes int64 // the text the model received, footer excluded
	Elapsed   time.Duration
}

// FileChange is the file a successful call changed, by its absolute path,
// and the lines the call added and removed.
type FileChange struct {
	Path              string
	Written           string // the file actually written, symbolic links resolved
	Added, Removed    int
	LineCountsUnknown bool // counts cannot be used as changed lines in the run summary
}

// CountLines counts lines, a last line without a newline included.
func CountLines(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// Tool is a capability the model can call.
type Tool interface {
	Spec() ToolSpec
	Run(ctx context.Context, env ToolEnv, args json.RawMessage) ToolResult
}

// FileWriter is optional. Calls that return the same non-empty path run one
// after another, in call order. Read-only mode refuses its calls, and Run
// reports a successful change in ToolResult.Change.
type FileWriter interface {
	WritesFile(env ToolEnv, args json.RawMessage) string
}

// Exclusive is optional. A reply containing a call to a tool that reports
// true runs all its calls one at a time, in call order.
type Exclusive interface{ Exclusive() bool }

// Replayable is optional. A tool that reports true has no effect beyond
// its result, so a call interrupted before its result was saved may run
// again on an explicit continue. Opt in only for tools that never change
// files, processes, or anything outside their result.
type Replayable interface{ ReplaySafe() bool }

// ReplaySafe reports whether t opted in through Replayable; every other
// tool is unsafe to run again.
func ReplaySafe(t Tool) bool {
	r, ok := t.(Replayable)
	return ok && r.ReplaySafe()
}

// ErrAborted is the cause a caller gives when it cancels a run because the
// user asked to stop it, as opposed to the process shutting down.
var ErrAborted = errors.New("aborted by the user")

// TextResult returns a successful result with a single text block.
func TextResult(text string) ToolResult {
	return ToolResult{Blocks: []Block{{Type: BlockText, Text: text}}}
}

// ErrorResult returns an error result with a single text block.
func ErrorResult(text string) ToolResult {
	return ToolResult{Blocks: []Block{{Type: BlockText, Text: text}}, IsError: true}
}
