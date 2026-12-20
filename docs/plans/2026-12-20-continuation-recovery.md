# Continuation and recovery · M2.4 and M2.5

**Goal:** After a restart or a SIGKILL, continue a durable conversation with a fresh prompt. The model sees earlier exchanges, real tool calls and results when the run opted in to context retention, a labeled summary otherwise, and explicit markers for uncertain work. Interrupted and stopped runs are recovered from durable facts as a recorded decision, never while their owner lives, and nothing uncertain is ever replayed. See [continuation](../specs/0009-context-resume.md), [recovery](../specs/0010-recovery.md), [work history](../specs/0008-work-history.md) and the [M2.3 plan](2026-12-20-work-history.md).

## Decisions

- **Retention is a separate opt-in.** `--retain-context` on a durable prompt (new or `resume`) stores that run's replies (text, call names, raw arguments) and the exact tool result text sent to the model in transcript-side tables. The operational tables never hold payloads. A retained reply is committed with its request's settlement; a retained result with its operation's settlement. Without retention a later continuation gets a Callosum-written summary built from operational metadata. It never invents a tool call.
- **Current grant only.** `resume ID [tool flag] [--retain-context] "prompt"` may carry a new explicit grant. Earlier grants are never restored. With no flag, no tools are offered. Listing and inspection still reject tool flags.
- **Fresh prompt required.** Recovery only reports. Callosum never dispatches, retries or resumes anything on its own.
- **Binding and cap.** Continuing checks the recorded workspace, endpoint, upstream and model (the existing `ErrMismatch`). The rebuilt context, measured in bytes over all prompts, texts, arguments, results, summaries and markers plus the new prompt, must fit `--max-context-bytes N` (1..262144, default 262144). An oversized context is refused inside acceptance, before the run is inserted: no new execution and zero requests.
- **Every earlier turn is model input.** This supersedes the first slice, as 0010 requires. A completed text-only turn is still exactly `user, assistant`. Any other turn adds a fixed Callosum ending note, and an aborted reply keeps its text marked as aborted. The calls of an aborted reply are dropped: they were incomplete and authorized nothing.
- **Liveness** uses the existing per-conversation advisory lock (`turns/<id>.lock`), held by the owning process for the whole run. The kernel releases it on any exit. A run is classified only by a process that holds its conversation lock. A recovery sweep uses `lockTry` and skips a run whose lock is held.
- **Recovery is a recorded decision.** One transaction inserts `recoveries(run_id, disposition interrupted|stopped, counts, instance, time)` only if absent. Run outcomes and operation rows are never rewritten. States are derived from facts:
  - **confirmed:** settled, with effect not unknown;
  - **unknown:** an intent without a settlement, or a settled effect of unknown;
  - **not_started:** a call in a committed reply with no intent, or settled as cancelled without dispatch;
  - **refused:** denied or rejected.

  The disposition is **stopped** if a cancellation was accepted, and **interrupted** otherwise.
- **Poisoned store.** After any failed write in a process, the `Store` refuses every later write, including `Finish`, cancellation and recovery, without touching the database. The run admits no new work. The CLI reports the affected operation as unknown live. Reopening classifies the run as interrupted.
- **Accepted cancellation is a durable fact.** It replaces the best-effort `Stopping`. If the commit fails, the store is poisoned.
- **Dedupe.** `--request-id ID` is optional and defaults to a fresh random value. It is unique per store. Resending an accepted ID with the same target and prompt creates no run and sends nothing. It reports the original run and exits 0 if that run completed, and 1 otherwise. Reusing an ID with different input is an input error.
- **Fail closed per run.** `work_runs.format` (1 now) exceeds the supported format, or a record cannot be decoded (bad JSON, an impossible state or a missing reply row): that run's recovery, inspection and reconstruction fail with a visible reason naming it. Other runs proceed. Continuing its conversation fails before acceptance.
- **Linked executions.** A new run records `follows_run_id`, the conversation's previous run.
- **Argument digest and attempt.** An intent records the SHA-256 of the raw arguments and `attempt` = 1. Callosum never retries.

## Contracts

### `internal/history` (Task 1)

Migration `0003_continuation_recovery.sql` (forward only; keep 0001/0002 untouched):

- `work_runs`: add `format INTEGER NOT NULL DEFAULT 1`, `retain_context INTEGER NOT NULL DEFAULT 0 CHECK (0/1)`, `client_request_id TEXT` (unique index where not null), `follows_run_id TEXT`, `cancel_accepted_at INTEGER`.
- `operations`: add `position INTEGER`, `args_sha256 TEXT`, `attempt INTEGER NOT NULL DEFAULT 1`. Do **not** add uniqueness on (request_id, call_id); reconstruction must tolerate duplicates.
- `reply_calls(request_id REFERENCES model_requests, run_id, position, call_id, tool, PRIMARY KEY(request_id, position))`: operational, with no arguments. `model_requests` add `aborted INTEGER` (NULL when no reply).
- `recoveries(run_id PRIMARY KEY REFERENCES work_runs, disposition CHECK IN ('interrupted','stopped'), confirmed, unknown, not_started INTEGER NOT NULL, instance_id, decided_at)`.
- Transcript side, for retained runs only: `context_replies(request_id PRIMARY KEY, run_id, text TEXT NOT NULL, aborted INTEGER NOT NULL, calls TEXT NOT NULL /* JSON [{position,name,arguments}] */)` and `context_results(operation_id PRIMARY KEY, run_id, content TEXT NOT NULL, is_error INTEGER NOT NULL)`.

API (extend, don't break, existing callers in cmd are updated by Task 3):

```go
type Options struct {
	Grant          Grant
	Retain         bool   // retain tool exchanges for context
	ClientRequest  string // dedupe key; required (callers pass a random one by default)
	Check          func(prior []Turn) error // called inside acceptance after reconstruction; an error aborts acceptance unchanged
}
func (s *Store) Begin(ctx, b Binding, id, prompt string, o Options) (*Pending, error)
// Errors: *DuplicateError{RunID, ConversationID, Outcome string} (errors.As), ErrInvalid for reused ID with other input,
// *RunError{RunID, Reason string} for a fail-closed run in the conversation, plus existing ones.
// Under the conversation lock Begin first recovers dead non-terminal runs of that conversation (Pending.Recovered).
type Pending struct { /* existing */ Prior []Turn; Recovered []Recovery; FollowsRunID string }

type Turn struct {
	RunID          string
	Prompt, Answer string
	Outcome        string  // completed|incomplete|cancelled|failed, interrupted|stopped once recovered, else OutcomeUnfinished
	Retained       bool
	Replies        []Reply // committed replies in request order; text and arguments only when Retained
}
type Reply struct {
	RequestID string
	Text      string // retained only
	Aborted   bool
	Calls     []Call // in position order; empty for an aborted reply
}
type Call struct {
	Position    int
	CallID      string
	Tool        string          // operational label: offered tool or "unknown"
	Name        string          // retained: the name the model sent
	Arguments   json.RawMessage // retained only
	State       string          // confirmed, unknown, not_started, refused
	OperationID string          // the first operation paired within this reply, if any
	Outcome, Effect, Path, ShellStatus string
	ExitCode    *int
	Result      *Result // retained, settled, and paired
}
type Result struct{ Content string; IsError bool }

(*Pending).BeginRequest(ctx, id string, number int) error                    // unchanged
(*Pending).FinishRequest(ctx, id string, r RequestResult) error              // RequestResult gains Reply *ReplyRecord
type ReplyRecord struct{ Text string; Aborted bool; Calls []ReplyCall }       // Text/Name/Arguments stored only if retained
type ReplyCall struct{ Position int; CallID, Tool, Name string; Arguments json.RawMessage }
(*Pending).BeginOperation(ctx, Intent) error  // Intent gains Position int, ArgsSHA256 string
(*Pending).FinishOperation(ctx, id string, Settlement) error // Settlement gains Result *Result (stored only if retained)
(*Pending).Cancel(ctx) error   // accepted cancellation: state stopping + cancel_accepted_at, durable; idempotent
(*Pending).Finish(ctx, answer, outcome string) error // unchanged, refused when poisoned
func (s *Store) Failed() bool  // a write failed in this process
func (s *Store) Recover(ctx) ([]Recovery, []RunError, error) // sweep all dead undecided non-terminal runs in the store
type Recovery struct{ RunID, ConversationID, Disposition string; Calls []Call /* unknown and not_started only, in order */; Confirmed, Unknown, NotStarted int }
(*Store).Inspect(ctx, runID) (RunRecord, error) // RunRecord gains Format, Retained, ClientRequest, FollowsRunID, CancelAccepted, Live bool, Recovery *Recovery, Calls []Call (derived states incl. not_started)
```

Pairing rule (the integrity guard): for each reply call at position p, choose among the operations of the same request with the same call ID the one with the lowest seq. Ignore later duplicates and operations that match no call. Order follows the reply's positions, not operation seq. Never modify rows while reading.

### `internal/inference` (Task 2)

```go
type RequestEnd struct{ /* existing */ Reply *Reply } // nil when no reply arrived
type Reply struct{ Text string; Aborted bool; Calls []ReplyCall } // Calls are nil when Aborted
type ReplyCall struct{ Position int; CallID, Tool, Name string; Arguments json.RawMessage } // Tool: offered or "unknown"; Name/Arguments as sent
type OperationIntent struct{ /* existing */ Position int; ArgsSHA256 string }
type OperationEnd struct{ /* existing */ Result string; IsError bool } // exactly what the model was sent (after capping)

type Turn struct {
	Prompt, Answer, Outcome string // Outcome adds "interrupted", "stopped", "unfinished"
	Retained bool
	Replies  []PriorReply
}
type PriorReply struct{ Text string; Aborted bool; Calls []PriorCall }
type PriorCall struct {
	CallID, Name, Tool string
	Arguments json.RawMessage
	State     CallState // CallConfirmed, CallUnknown, CallNotStarted, CallRefused
	Result    *PriorResult
	Detail    string // safe metadata for summaries, e.g. `changed "a.txt"`, `exit_code=0, workspace effects untracked`
}
type PriorResult struct{ Content string; IsError bool }
type Durable struct{ /* existing */ MaxContextBytes int } // 0 means MaxContextBytes
func CheckContext(limit int, prior []Turn, prompt string) error // *LimitError (FailLimit text) when too large; *InputError for malformed history
```

Message building, in order per turn: `user(prompt)`. Then:

- **Retained:** each reply with calls becomes `assistant(text? + tool calls with Name, raw Arguments and CallID)`, followed by exactly one tool result per call in call order:
  - confirmed with a result: the stored content and `IsError` flag;
  - confirmed without a result: `confirmed: this call finished, but its result was not retained`;
  - unknown: `unknown: this call started but how it ended was not recorded; it may have taken effect, verify before retrying` (error);
  - not_started: `cancelled: this call never started` (error);
  - refused with a result: the stored text, otherwise `rejected: this call was refused before it ran` (error).

  A reply without calls becomes `assistant(text)`. An aborted one is followed by the text block `[Callosum: this reply was aborted before it finished]`.
- **Not retained:** if any reply has calls, one assistant message: `[Callosum record: tool arguments and results of this execution were not retained]`, one line per call (`- tool=edit state=confirmed changed "a.txt"`, with the unknown line carrying the same verify-before-retrying wording), a blank line, then the answer. Otherwise `assistant(answer)` when the answer is non-empty.
- **Ending:** for any outcome other than completed, append `[Callosum: this execution ended <outcome> without a completed answer; nothing from it will run again]` as a final assistant text block. Use a new assistant message if the last message is not assistant text.

A completed text-only turn stays exactly `user, assistant(answer)`. Size = bytes of every text, argument and result sent, plus the new prompt. RunDurable checks the cap before emitting any request (FailLimit, zero requests).

### `cmd/callosum` (Task 3)

- Flags: `--retain-context`, `--request-id ID`, `--max-context-bytes N`. Tool flags allowed with `resume ID "prompt"`. Ephemeral rejects `--retain-context` and `--request-id`. Update usage text.
- Durable work invocation (prompt or resume with prompt): open store, `Recover`, print each recovery and run error, then `Begin` with `Check` = `inference.CheckContext`. Print `conversation=`, `follows=` and unknown earlier operations. Then run. Never `Finish` after `Store.Failed()`. When a confirmation commit failed, print `operation=<id> tool=<t> effect=unknown: confirmation could not be saved; it may have taken effect` and exit 1.
- Recorder: forwards Reply, Position, ArgsSHA256, Result and IsError. The observer commits `Cancel` on the stopping state.
- Test-only kill barriers (`barrier func(name string)`, nil in production, set in `TestMain` from `CALLOSUM_TEST_BARRIER`), named: `before-input`, `after-input`, `after-reply`, `after-intent`, `after-effect`, `after-confirmation`, `stopping`, `after-terminal`. The child SIGKILLs itself at the named point. A counting wrapper counts real handler executions in a file.
- `history RUN_ID` shows derived call states (including not_started from reply records), recovery decision, live or not, follows link, retention, request ID. Read-only: never records a recovery.

## Tasks

1. **Opus: `internal/history`, `sqlc.yaml` and generated sqldb only.** Migration 0003, queries, regenerated code (`sqlc generate`, `sqlc diff` clean), the API above, and real-SQLite tests. The tests cover migration from versions 1 and 2, the pairing guard with seeded out-of-order, duplicate and orphan rows (stored rows unchanged), retention separation, dedupe, poisoning, recovery idempotence and kill during recovery, the per-run format and fail-closed corruption, and liveness via a held conversation lock.
2. **Opus: `internal/inference` only.** In parallel with 1. The Recorder payload fields, the aborted-reply rule, `Turn`/`PriorCall` message building with the fixed texts, `CheckContext`, the configurable cap, and scripted-provider tests for role integrity, markers, retained exactness, summary mode, the aborted reply, an incomplete call, and the cap with zero requests.
3. **Opus: `cmd/callosum` and `internal/localtools` if needed.** Depends on 1 and 2. Wiring, flags, recovery report, barriers, and child-process tests for every 0009/0010 acceptance case.
4. **Coordinator:** specs 0007–0010, README, this plan's deviations, review, and full checks.

## Checks

`go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run ./...`, `sqlc diff`, all from the module root. Loopback scripted providers only; no live model calls; no sleeps for synchronization.

## Deviations

- Schema-2 runs without reply records pair the first operation per call ID as the call; a retained run lacking reply records fails closed.
- Calls sharing an ID within one reply each pair with the earliest not-yet-paired operation.
- Retained arguments stored as a JSON string so invalid JSON survives verbatim.
- A reply with missing, malformed or duplicate call IDs is recorded with no calls (never dispatchable).
- Malformed history (unknown outcome, bad call state, missing/duplicate call ID, invalid argument JSON) is an InputError("history") before any request.
- Aborted-reply marker appears only in retained (exact) mode; summary mode relies on the ending note.
- LimitError{Size, Limit} added; limit validation uses InputError field "context".
- A call cancelled while its handler runs settles with effect unknown for every tool (including read and shell); not_started means settled cancelled with effect none.
- --max-context-bytes is rejected with --ephemeral.
- Begin waits up to 500 ms for a briefly held conversation lock (inspection probe or recovery sweep) before reporting a conflict; a run owner holds it for the whole run, so real conflicts remain.
- The confirmation-commit failure test at the CLI level uses a real SQLite write lock held by a second connection; intent-commit failure, kill during recovery and corrupt JSON are covered in internal/history and internal/inference tests, not at CLI level.
- Live CLI-level coverage of aborted streaming replies is in internal/inference tests only.
