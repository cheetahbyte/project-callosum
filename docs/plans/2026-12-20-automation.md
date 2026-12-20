# One scheduled command · M3.4

**Goal:** `callosum automation run` accepts one future trigger and one exact command, stays in the foreground, launches at most once without a model, and leaves a durable record that `history RUN_ID` and recovery can read offline. See [0015](../specs/0015-automation.md), [deterministic automation](../adr/0004-deterministic-automation.md) and [recovery](../specs/0010-recovery.md).

**Status:** Task 1 is done and isolated. Tasks 2 to 4 wait for the shared files (`internal/history`, `cmd/callosum`, README, roadmap) to be free and for 0015 to be **Accepted**; its open question (is a foreground owner enough?) is assumed answered yes.

**Architecture:** `internal/automation` decides and launches; it holds no durable state. `internal/history` owns acceptance, deduplication, the ownership lock, the launch intent, settlement, inspection and recovery. `cmd/callosum` parses flags, connects the two through the `Journal` interface, and reports progress.

## Decisions

- **Foreground owner only.** No daemon, OS job, detached worker or takeover. A run whose owner died is never re-armed.
- **No durable state in `internal/automation`.** One record per run lives in the history store. The core sees it only through `Journal` (three commits: intent, accepted cancellation, settlement).
- **Two-step validation.** `Normalize` needs neither the clock nor the file system, so an exact resend is matched and reported even after the window passed or the workspace is gone. `Bind` runs only for a new request: future trigger, usable paths, computer and OS user.
- **Fingerprint.** SHA-256 over the length-prefixed cwd and argument vector. The trigger and timeout are compared as separate stored columns. Raw argv is never stored; the cwd is stored as the workspace, as for other runs.
- **Bindings rechecked at dispatch** are the resolved real paths of the executable and cwd (still an executable file and a directory), the host name and the uid. Contents are not pinned (spec). A retargeted symlink is refused; a file replaced in place under the same real path is not.
- **Wall clock, polled.** The owner compares wall time (monotonic reading dropped) and never sleeps more than one second at a time, so a timer stalled by machine sleep cannot delay the check. The command timeout uses an ordinary timer started at launch.
- **Writer slot through `localtools.OpenNative`** on the cwd, taken at dispatch and released after the command is reaped. Busy is a refusal; nothing is queued.
- **Cancellation and launch are ordered by one goroutine.** A cancellation seen at the last check before `Start` wins and nothing starts. A later one commits `Stopping`, then kills the process group (SIGKILL, as the shell tool does) and reaps. If `Stopping` cannot commit, the child is still killed; settlement reports the failed store.
- **A command that already exited keeps its exit status** when cancellation arrives at the same moment.
- **The group is killed after a normal exit too**, so background children in the group do not outlive settlement (detached commands are a non-goal).
- **Output:** 64 KiB per stream forwarded live, then one marker line; never stored.
- **Intent commit failure** settles as `not_started` / `intent_not_committed` with no launch. **Settlement failure** returns `ErrNotCommitted`; the outcome is `unknown` if the intent had committed.

## Constraints

- Checks, from the module root: `go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run ./...`.
- No model configuration, provider creation or request on any automation path. No ephemeral fallback.
- Tests use temporary stores and workspaces, a controlled clock and a counting executable; barriers, not sleeps.
- New history tables go in a new migration, numbered after the highest one present when Task 2 starts (currently `0005`); sqlc code is regenerated, not hand-edited.

## Out of scope

Recurring schedules, cron syntax, webhooks, OS scheduler integration, agent-created grants, retained output, retries of any disposition, sandboxing, and killing an unverified child during recovery.

## Contract (package `automation`, done)

```go
func ParseAt(s string) (time.Time, error)        // RFC 3339 with offset, returned in UTC
func Normalize(req Request) (Spec, error)        // no clock, no file system
func Bind(spec Spec, now time.Time) (Bound, error)
func Run(ctx context.Context, b Bound, j Journal, o Options) (Outcome, error)

type Request struct{ RequestID string; At time.Time; StartWithin, Timeout time.Duration; Cwd string; Argv []string; AllowNative bool }
type Spec struct{ RequestID string; At, Deadline time.Time; Timeout time.Duration; Workspace, Fingerprint string }
type Bound struct{ Spec; Computer, User string }
type Outcome struct{ Disposition Disposition; Reason string; Launched bool; ExitCode *int }
type Journal interface {
	Intent(ctx context.Context) error            // nothing launches unless nil
	Stopping(ctx context.Context) error          // before the child is signalled
	Settle(ctx context.Context, o Outcome) error // exactly once per Run
}
type Options struct{ Stdout, Stderr io.Writer; Observe func(Event); Now func() time.Time; Sleep func(context.Context, time.Duration) }
```

Dispositions: `missed`, `refused`, `not_started`, `launch_failed`, `exited`, `timeout`, `stopped`, `unknown`. Reasons: `binding_changed`, `writer_slot_unavailable`, `clock_stepped_back`, `intent_not_committed`. Events: `waiting`, `launched`, `stopping`. `Run` returns an error only when `Settle` failed.

## Tasks

Task 1 ← none · Task 2 ← 1 · Task 3 ← 2 · Task 4 ← 3

### Task 1: deterministic core — done

**Files:** `internal/automation/**` only. Covered by `go test -race ./internal/automation/`: no effect before `at` and one launch at it; missed at the deadline; clock steps after intent; literal argv, cwd, closed stdin, empty environment; changed bindings and busy writer slot refused; launch failure, nonzero exit, timeout; cancellation before dispatch, during intent and after launch; intent and settlement commit faults; bounded output.

### Task 2: durable automation runs

**Delivers:** acceptance, deduplication, ownership, journal, inspection and recovery in the store.
**Files:** `internal/history` (new migration, `query.sql`, regenerated `internal/sqldb`, new `automation.go` and tests), `sqlc.yaml` only if needed.
**Interfaces (produces):**

```go
type Automation struct{ RequestID, Workspace, Computer, User, Fingerprint string; At, Deadline time.Time; Timeout time.Duration }
// Accept commits a new run and returns its journal holding the owner lock, or
// reports the original run for an exact resend (Journal nil, no lock taken).
// Changed inputs under the same request ID fail with ErrInvalid.
func (s *Store) AcceptAutomation(ctx context.Context, a Automation) (*AutomationRun, AutomationRecord, error)
func (s *Store) FindAutomation(ctx context.Context, requestID string) (AutomationRecord, bool, error) // read-only; for a resend before Bind
func (r *AutomationRun) Intent(ctx context.Context) error
func (r *AutomationRun) Stopping(ctx context.Context) error
func (r *AutomationRun) Settle(ctx context.Context, disposition, reason string, launched bool, exitCode *int) error
func (r *AutomationRun) Close() error // releases the owner lock
```

`history` must not import `automation`; the CLI adapts `Settle` to `automation.Journal`.

- [ ] One run row with no agent, conversation, model or usage; an automation row with the trigger, grant (`allow_native`, granter the invoking user), fingerprint, bindings, `intent_at`, `stopping_at`, disposition, reason, exit code. Request ID shares the existing `ClientRequest` uniqueness (`internal/history/history.go:128`).
- [ ] Owner lock: `lockTry` on a per-run lock file (`internal/history/lock_flock.go:45`), taken before the acceptance commit and held until `Close` or process exit.
- [ ] `Intent` commits once and refuses a second call. `Settle` commits disposition and terminal run outcome in one transaction and never rewrites a committed outcome. Apply the failed-store rules of `writeTx` (`internal/history/history.go:373`).
- [ ] `Inspect` (`internal/history/work.go:515`) shows trigger, owner liveness (lock probe), grant, fingerprint, launch disposition, exit status and recovery decision, and writes nothing.
- [ ] `Recover` (`internal/history/recovery.go:379`): for an unfinished automation run whose lock is free: no intent → not started; intent without settlement → unknown; `stopping_at` set → stopped; otherwise interrupted. Idempotent; a terminal outcome is unchanged.
- [ ] Tests with real SQLite: exact resend while live, after settlement and after owner loss; conflicting reuse; injected acceptance, intent and settlement faults; recover twice.

### Task 3: `callosum automation run`

**Delivers:** the command in 0015's contract and its acceptance cases with real CLI processes.
**Files:** `cmd/callosum` (new `automation.go`, flag and usage wiring in `main.go`, `history.go` rendering, tests).

- [ ] Flow: parse flags → `ParseAt` → `Normalize` → `FindAutomation` (exact resend: print the original run and status, exit without waiting; conflict: refuse) → `Bind(spec, now)` → `AcceptAutomation` → print run ID, owner requirement, due time, deadline, `waiting` → `Run` under `signal.NotifyContext` (`cmd/callosum/main.go:170`) → print terminal status.
- [ ] Reject `--ephemeral` and every model, tool and conversation flag. Open no provider and read no model configuration.
- [ ] Exit zero only when `err == nil && outcome.Success()`. Print distinct lines for each disposition and for `stopping`; say that effects are uncertain when `Launched` is true and the disposition is not `exited`.
- [ ] Child-process tests for the four acceptance groups of 0015, using a test-only clock and barrier seam (environment-gated, as the existing recovery fixtures do) and a counting executable; assert zero provider creation.

### Task 4: documents

- [ ] Mark 0015 **Accepted** with the recorded answer, then tick its acceptance cases with the proving tests. Add M3.4 to `docs/roadmap.md` and `docs/specs/README.md`, the command to README, and terms (trigger, start window, owner, missed) to `GLOSSARY.md`.

## Review focus

1. **Owner killed between intent and spawn, or after spawn.** Task 1 cannot test process death; Task 3 must, expecting `unknown` with zero and one counted effects.
2. **Executable replaced in place** under the same real path launches the new contents. Spec-conformant; confirm this is the wanted binding strength.
3. **Host name or uid as the identity of computer and user.** A host rename between acceptance and dispatch refuses the run. Align with how `history.Binding` names them when wiring.
4. **`Stopping` commit failure** still kills the child. Confirm against "persist before signalling".
5. **Non-Unix:** the writer slot is unsupported, so every dispatch is refused; acceptance should probably fail earlier there.

## Deviations

- Task 1 · planned: delegate pieces to workers · did: written by the coordinator in one pass · why: one small cohesive package; splitting it would have meant parallel edits to the same contract.
