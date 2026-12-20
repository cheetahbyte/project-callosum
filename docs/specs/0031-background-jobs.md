# 0031 — Background jobs

**Status:** Accepted; implemented · **Issue:** [#5](https://github.com/cheetahbyte/project-callosum/issues/5) · **Milestone:** M6 · Everyday use (P0 "Finish real coding turns and manage long tests")

A check that takes minutes blocks the work around it. This spec lets a user start one command as a **background job** from the interactive session, keep the prompt, and see its real exit status, read its output and stop it. The runtime owns the job; the session hosts and renders it. Evidence: [daily parity research](../research/axon-daily-parity.md) (P0), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [recovery](../adr/0009-recovery.md), [trusted agents](../adr/0011-trusted-agents.md), [local tools](0004-local-tools.md) (writer slot), [runtime ownership](../engineering.md#runtime-ownership). The manager is ported from `624f92f` (`callosum/daily-jobs`).

## Contract

### Runtime

The job manager is an embeddable Go API, [`internal/jobs`](../../internal/jobs/jobs.go), opened with `runtime.OpenJobs`. It depends on no command line or terminal and starts no Callosum process.

```go
m, err := runtime.OpenJobs(ctx, dataDir)        // absolute data directory, as for history
argv, err := jobs.ParseCommand(line)            // a typed line; no shell, no expansion
h, err := m.Start(ctx, jobs.Request{Workspace, Command, Timeout, Observe})
job, err := m.Status(ctx, workspace, id)        // also List, Owned, Locate, Output, RemoveOutput
job, err = m.RequestStop(ctx, workspace, id)    // returns at once; Stop also waits
<-h.Done(); job, err = h.Result()
err = m.Close()                                 // stops and settles what this manager owns
```

- **User-started, deterministic.** A job is one argument vector, run without a shell and without a model. No model tool starts, lists, reads or stops jobs, and nothing starts one on its own.
- **No grant.** A job is trusted as an agent run is ([ADR 0011](../adr/0011-trusted-agents.md)); a client supplies the workspace and the command and chooses nothing else. The command runs as the OS user in the workspace directory, with stdin from `/dev/null` and the owner's environment except `SOMA_TOKEN`. This is not a sandbox.
- **Writer coordination.** A job is a writer of its workspace. The owner takes the workspace's writer slot before acceptance and holds it until the process group is reaped and the ending recorded. A job and an agent run therefore never work in one workspace at once, in any process: a second job is refused with `jobs.BusyError` and an agent run with `runtime.JobBusyError`, each naming the job; a job is refused with `jobs.ErrWorkspaceBusy` while an agent run works. A refusal is immediate, records nothing and sends nothing. Nothing is queued or retried: the refused request can be sent again, and its request ID was not used. Other workspaces are unaffected. Side questions, follow-ups and steering of a working run take no slot.
- **One living owner.** The manager that starts a job owns it from acceptance to settlement: it holds the job's OS owner lock, supervises the process and records the ending. `Start` returns as soon as the command runs. There is no daemon and no detached worker: `Close`, or the end of the hosting process, ends the job.
- **Second clients.** Any other manager on the same data directory, in any process, can list, inspect, read output and request a stop. A stop is recorded durably first; the owner carries it out. Only the owner signals processes.
- **Workspaces.** Jobs are kept under the workspace path free of symlinks, the key conversations use; the manager resolves it, so clients pass the directory as they know it. `Owned` lists the unsettled jobs a manager owns in every workspace. `Locate` resolves an ID for a client in a workspace: a job of that workspace, else an unsettled job the manager owns elsewhere, so a client that switched workspace still reaches the job it started. A settled job belongs to its workspace only.
- **Lifecycle.** `starting` → `running` → one of `exited` (exit code; 128+n after signal n), `stopped`, `timed_out`, `launch_failed`. `stopping` is shown between a recorded stop and the settlement. Acceptance is committed before launch and the ending once.
- **Stop and timeout.** The owner sends SIGTERM to the process group, then SIGKILL after a grace period (default 3 s). The timeout (default 30 min, at most 24 h) uses the same path. After the command is reaped the rest of its group is killed. Stopping never undoes what the command did.
- **Owner loss is unknown.** The group's leader is the guard of the native shell (`localtools.Group`), which kills the group when the owner dies. A job without a recorded ending and without an owner is `unknown`: no exit code is invented, and it may have changed things. It is never restarted, retried, resumed or signalled; a stop is refused with `ErrOwnerLost` and records nothing.
- **Events.** The request's observer receives, one at a time: `started`, `output` (new total size, no bytes), `stopping`, `settled` (with the error if the ending could not be recorded). A host learns of the ending from `settled`; it never has to ask.
- **History.** Migration `0008_jobs.sql` ([shared sequence](0034-storage-integration.md)) holds workspace, runtime instance, SHA-256 of the command, timeout, state, process ID, exit code, output size and times. It holds neither the command line nor output. Its grant columns predate ADR 0011 and are filled with fixed values (`allow_native`, `runtime`, `trusted_default`).
- **Output.** stdout and stderr are recorded together in arrival order as managed files under `DATA/jobs/ID`, with the command line, in plaintext. Output is kept in 262,144-byte segments: the first and the two latest, at most 786,432 bytes per job. Reading takes a byte offset; where segments were dropped it writes `[callosum: N bytes of output omitted]`. `RemoveOutput` deletes these files for a job that is settled or unknown; the record stays.

### Interactive session

The session hosts one manager in its own process, opened on the first job command and closed on exit ([`internal/terminal/jobs.go`](../../internal/terminal/jobs.go)). It parses nothing itself and decides nothing about jobs.

```text
/job run COMMAND      start COMMAND as a job of this workspace
/jobs                 jobs of this workspace, then running jobs this session started elsewhere
/job output ID [all]  the last 16 KiB of output, or everything stored
/job stop ID          request a stop
/job remove ID        delete the stored output and command of an ended job
```

- `/job run` prints `job ID started` and returns the prompt at once. `ID` is the first eight characters; any unique prefix of at least four works.
- The ending is shown as a line when the manager reports it, also while a turn works or the user types: `job ID exited 3 · 12.4s · 2048 bytes of output`. No command and no model polls for it. In plain line mode (stdin not a terminal) it is shown before the next prompt.
- `/job stop` returns at once; the ending follows as above. For a job another process owns it says that its owner stops it.
- A prompt in a workspace whose job is running is refused by the runtime: the session names the job and how to stop it, sends nothing and gives the prompt back as the draft. `/job run` while a turn works, or while another job runs there, is refused the same way.
- `/cd PATH` is not blocked by a job. Coding turns and a second job work in the other checkout; `/jobs`, `/job output` and `/job stop` still reach the first job, shown with ` · in DIR`.
- Shown output and commands have terminal control sequences and control characters removed. The stored files are unchanged.
- Leaving the session (`/quit`, Ctrl-D, a terminating signal) stops its jobs and waits for their record, reporting each.

## Progress and failure

- **Refused before acceptance** (nothing recorded or started): an empty command, an unclosed quote, a NUL byte, more than 65,536 bytes of arguments, a relative or missing workspace, a timeout over 24 h, a workspace whose writer slot is taken, a closed manager, no or a relative data directory.
- **Acceptance cannot be recorded:** `Start` returns the storage error, the writer slot is released and no command is launched.
- **Launch failure** after acceptance: settled as `launch_failed` with no exit code; `Start` returns an error naming the job.
- **Start cannot be recorded:** the command is killed and reaped at once and the job settled as `stopped`.
- **Ending cannot be recorded:** the owner reports the error on `settled`, and its result shows the job as `unknown` with no exit code, as other clients see it.
- **Output cannot be stored:** the command is never blocked or failed for it; the job is marked `output_incomplete`, its size still counts every byte written, and what was stored stays readable.
- **Stop of a job without an owner:** refused, no request recorded. **Remove of an owned job:** refused.

## Acceptance cases

Real processes, a temporary data directory and workspace per test, and the test binary as the only command a job runs; no live model and no Callosum process.

Runtime, Go API only ([`internal/jobs`](../../internal/jobs/jobs_test.go), [`coordination_test.go`](../../internal/jobs/coordination_test.go), [`internal/runtime/jobs_test.go`](../../internal/runtime/jobs_test.go)):

- [x] Start returns while the command runs; a second manager sees state, process ID, command and output; events are `started`, `output`, `settled`; the record and the owner agree.
- [x] Exit status and both streams; stop by a second client (143, `stopping` then `settled`); SIGKILL after the grace period; timeout; group reaping; `Close` stops owned jobs.
- [x] `RequestStop` returns before the settlement, from the owner and from a second client; the observer receives the ending.
- [x] Output bounded to 786,432 bytes with first and last lines around one marker.
- [x] Writer coordination: an agent run is refused with `JobBusyError` naming the job, emits no event, sends no request and saves no conversation; an agent run in another workspace completes meanwhile; after settlement the same request ID runs. A job is refused while an agent run works and leaves no record. A second job is refused naming the first.
- [x] Two workspaces: jobs run in both; `Owned` and `Locate` reach each from either; stopping one leaves the other; a non-owner does not reach across workspaces; a symlinked path is the same workspace.
- [x] Owner death: after SIGKILL of the owning process the job is `unknown` with no exit code, its process is killed by the guard, the writer slot is free, a stop is refused without a record, and a reopened manager starts nothing again.
- [x] Storage failures: unrecordable acceptance runs nothing; an unrecordable ending is reported as `unknown`; unstorable output neither blocks nor fails the command. The history holds no command or output.
- [x] `ParseCommand`: quoting, escapes, no expansion, refusals.

Store ([`internal/history/jobs_test.go`](../../internal/history/jobs_test.go)): one settlement; idempotent stop requests; a job without an owner is not live; workspace scoping and prefixes.

Session ([`internal/terminal/jobs_test.go`](../../internal/terminal/jobs_test.go), [`cmd/callosum/session_jobs_test.go`](../../cmd/callosum/session_jobs_test.go)): the prompt takes commands and a prompt while a job runs and the ending appears unasked; exit code and plain output of a failed job; stop after `/cd` reaches the first workspace's job only; refused lines come back; leaving stops the jobs; on the real runtime a prompt in the job's checkout is refused naming it with no request sent, the other checkout takes a coding turn, and the transport reports the refusal as unsendable.

## Non-goals

- a daemon, detached worker or a job that outlives its session
- restart, retry, replay or takeover of a job, and signalling a process group without an owner
- model-started jobs, a job tool, or delivering a completion notice into a model's context
- pipelines, redirection, expansion, interactive input or a PTY for the command (name a shell as the command)
- sandboxing; undoing or tracking the command's effects
- hosted or remote job ownership, recurring or scheduled jobs ([0015](0015-automation.md))

## Decisions

1. **The runtime owns jobs; the session hosts.** Lifecycle, coordination, history, output, supervision, cancellation and notification live in `internal/jobs`.
2. **The job holds the writer slot for its whole life.** An arbitrary command can write anywhere in the workspace, so it is coordinated like an agent run. Confirmed for this slice with the cost below.
3. **Owner lock, not process IDs, decides liveness.** A flock dies with its process and cannot be reused.
4. **SQLite record, files for payload.** The database keeps its rule of holding no commands or output.
5. **Head and tail of output.** Long test output is read at its start and its end.
6. **Inherit the environment, minus the model credential.**
7. **One guard.** Jobs use the native shell's process-group guard; it now ignores SIGTERM so that a stop cannot disarm it.

## Gaps

- **No coding turn while a job runs in the same workspace** (decision 2). Stop the job, wait, or `/cd` to another checkout or worktree. A turn refused for a job is not sent later by itself.
- **No `callosum job …` command line.** The subcommands of `624f92f` were not ported; a second client today is another interactive session, or any Go caller of `runtime.OpenJobs`. A session lists only jobs of its current workspace and its own running jobs.
- **A stop requested by another process** reaches the owner through the history database, which the owner reads every 100 ms; `Stop` (not used by the session) waits the same way for a job of another process.
- **No per-job timeout in the session** (`/job run` uses the 30 min default), no follow mode for output, and no offset argument for `/job output`.
- **An ephemeral agent run** refused for a job gets plain `ErrWorkspaceBusy`, without the job's ID: it opens no history to look it up.
- **Plain line mode** shows an ending only before the next prompt.
- **Recovery is derived, not recorded.** `unknown` is computed at inspection; the recovery report of a durable prompt does not mention jobs.
- **Grant columns** of `0008_jobs.sql` are vestigial (see History); the shared migration is not changed here.
- No cap on the number of retained jobs and no bulk removal. A descendant that leaves the process group survives stops and owner death. The guard needs `/bin/sh`.
- darwin and linux only; linux is covered by the same code but was not run here.
