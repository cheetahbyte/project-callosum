# 0006 — Automation, background jobs and event triggers

Scheduled one-shot commands, interactive background jobs, host-owned background jobs, and external event triggers.

## Contents

- [Scheduled one-shot command (0015)](#scheduled-one-shot-command-0015)
- [Background jobs (0031)](#background-jobs-0031)
- [Host-owned background jobs (0047)](#host-owned-background-jobs-0047)
- [External triggers (0095)](#external-triggers-0095)

---

## Scheduled one-shot command (0015)

**Status:** Foreground owner implemented ([#11](https://github.com/cheetahbyte/project-callosum/issues/11)); acceptance checklist incomplete · **Milestone:** M3.4

Schedule a local check for a specific time, leave its Callosum process running, and inspect the exit status afterward. The runtime starts the exact command without asking a model to interpret it. A failure is an outcome to inspect, not a request for agent judgment. See the [agency roadmap](../roadmap.md#m3--agency-proposals) and [deterministic automation](../adr/0004-deterministic-automation.md).

### Contract

```sh
callosum automation run --request-id nightly-check-001 \
  --at 2027-01-15T02:00:00Z --start-within 30s --timeout 5m \
  --cwd /path/to/checkout -- /usr/bin/git diff --check
```

- **One explicit trigger.** Require a future RFC 3339 timestamp with an explicit UTC offset, a positive start window, and a finite positive command timeout. Normalize the timestamp to UTC. The owner checks wall time at dispatch: before `at` it waits; from `at` (inclusive) to `at + start-within` (exclusive) it may launch; at or after the deadline it records `missed` with no launch. Recheck after waking and after intent commits, so sleep or a forward clock step past the window does not cause catch-up. If the clock steps back before `at` after intent commits, settle as not started with a clock-change reason rather than re-arming. The window bounds the launch decision, not when the OS first schedules the child. The command timeout starts at launch and is separate from the wait.
- **A living owner is required.** The foreground `automation run` invocation registers and owns the one-shot run from acceptance through settlement. Keep it alive until it reports an outcome. No daemon, OS job registration, detached Callosum worker, or takeover on reopen. Hold an OS-backed run ownership lock from before acceptance until settlement or process exit, as in [execution ownership](../adr/0003-execution-ownership.md) and [recovery](0001-execution-and-recovery.md#recovery-0010). Another process can inspect it, not fire it. A live owner is not a guarantee of launch: the machine may sleep or the dispatch checks may fail.
- **Explicit command.** Require an absolute executable path, literal argument vector after `--`, and an explicit absolute workspace directory. Launch directly, without shell parsing, expansion, PATH lookup, or fallback to another directory or executable. Use closed stdin and an empty child environment; do not source login files or forward model settings, credentials or other caller environment. Scheduling needs no flag or grant ([trusted agents](../adr/0011-trusted-agents.md); this superseded the `--allow-native` requirement), but the runtime launches only the exact command the user explicitly scheduled, bound to the computer, OS user and resolved paths. It runs as the invoking OS user, under that user's native access; cwd is not confinement, and the command can still read OS-accessible credentials, use the network or act outside the workspace. Use only a trusted executable and workspace; this does not pin their contents or provide a sandbox. Repository content, project files and prompts cannot supply or change the command.
- **Check at dispatch.** Bind the command, workspace, local computer and OS user at acceptance. Recheck the bound paths, cancellation and time window before launch. Apply the [workspace writer rule](0003-tools-and-integrations.md#local-tools-0004): native execution needs the writer slot through settlement, not while waiting for the trigger. If the slot is busy at admission, or bindings no longer match, record a refusal with a reason; do not queue, prompt or retry.
- **One durable run, no model.** Use the [shared lifecycle](../adr/0006-run-lifecycle.md) and [local store](0004-storage-and-context.md#durable-local-storage-0006). This is a deterministic run, with no agent, conversation, model configuration, model requests or usage. Require a caller-supplied request ID. Commit acceptance with the trigger, bindings and command fingerprint before waiting; commit one launch intent before starting a process. Commit settlement and terminal outcome together. Apply the durability and failed-write rules of [0010](0001-execution-and-recovery.md#recovery-0010): no launch if intent cannot commit, and unknown outcome if launch may have occurred but settlement cannot commit. No ephemeral fallback. An exact resend under the same ID reports the original run and its status without waiting, claiming ownership or launching, even after the time window or owner exit. Conflicting reuse is refused. No automatic retry for any disposition, including a busy workspace, launch failure or nonzero exit.

### Progress, stop and recovery

Report the run ID, owner requirement, due time, start deadline and `waiting` on acceptance; report dispatch and terminal status. Distinguish `missed`, refused, launch failure, zero and nonzero exit, timeout, stopping, and stopped. Exit zero only for a committed successful command outcome. Forward bounded stdout and stderr live with truncation markers. `history RUN_ID` works offline and shows the trigger, owner liveness, command fingerprint, launch disposition, known exit status and recovery decision. Keep raw argv and output out of storage and diagnostics. A known exit status does not establish which external effects happened; native effects are untracked.

Ctrl-C requests cancellation of the owning invocation. Serialize accepted cancellation against launch and persist it before signalling the child. If cancellation wins before launch, nothing starts. If launch wins, stop and reap the foreground child (signal its process group); report uncertain effects rather than promising rollback or that all descendants stopped. Timeout uses the same process cleanup and is reported separately. An already committed outcome is unchanged.

Inspection never records recovery or launches. For an unfinished run whose owner lock is gone, show it as ownerless and incomplete until a durable work invocation records recovery. An accepted run with no launch intent is **not started**: the timer died with its owner, whether or not its due time has passed. A live owner that observes the deadline without launching records **missed** instead. A committed intent without settlement means **unknown** even if the owner may have died just before spawning; the child may still be alive or have made changes. Any known terminal outcome stands. Recovery marks an unfinished run **interrupted**, or **stopped** if cancellation was committed, and is idempotent. It never re-arms, launches, kills an unverified child, or substitutes failure for unknown. If work is still wanted, verify any uncertain effects first and submit a fresh future trigger with a new request ID.

### Acceptance cases

Use a temporary store and workspace, a controlled clock, real CLI processes and a counting executable. Gate clock changes, dispatch and subprocess exit at named barriers, not with sleeps. Configure no model credentials and assert zero provider creation or requests on success, failure and recovery.

- [ ] **Exact trigger and command.** No effect before `at`; exactly one launch at `at`. A wake exactly at the deadline, or a forward clock step past it after intent but before launch, settles as missed without an effect. Reject a new request with a past or malformed timestamp. Check literal argv (including shell metacharacters), the bound cwd, closed stdin and absence of an inherited environment canary. Reopen the store and inspect without the command or output in history.
- [ ] **Bindings and limits.** The command launches without any flag. Refuse an unavailable binding or busy writer slot without a later launch when it clears. Exercise launch failure, nonzero exit and timeout; no retry. Cancel before dispatch and race cancellation with launch; verify no launch after accepted cancellation and no rewrite of a committed outcome.
- [ ] **Ownership and deduplication.** While one invocation waits or runs, resend its ID in a second process: observe the original owner and run, no second timer or launch. Repeat after terminal settlement and owner loss. Changed inputs under the same ID are refused.
- [ ] **Restart and commit faults.** Kill the owner before acceptance, while waiting, after intent but before spawn, after a counted effect but before settlement, and after terminal commit. Reopen before and after the trigger, then recover twice: expect no accepted record, not started, unknown with zero counted effects, unknown with one counted effect, and unchanged terminal outcome respectively. Neither inspection nor recovery changes the effect count. Inject acceptance and intent commit faults (zero launches) and a settlement commit fault (unknown, no retry). Recover an accepted stop as stopped.

### Non-goals

Recurring schedules, cron syntax, webhooks, OS scheduler integration, daemons, persistent agent responsibilities, failure-triggered investigation, detached commands, remote computers, OS sandboxing, retained output, and exactly-once external effects.

### Question before acceptance

Is a live foreground owner enough for the M3.4 demo? Recommend yes: a check scheduled for 02:00 can run if that invocation survives, but closing it at midnight leaves nothing to fire at 02:00. If surviving CLI exit is required, an explicitly installed external scheduler or hosted runtime must own the trigger; a durable Callosum record alone cannot do it.

---

## Background jobs (0031)

**Status:** Accepted; implemented · **Issue:** [#5](https://github.com/cheetahbyte/project-callosum/issues/5) · **Milestone:** M6 · Everyday use (P0 "Finish real coding turns and manage long tests")

A check that takes minutes blocks the work around it. This spec lets a user start one command as a **background job** from the interactive session, keep the prompt, and see its real exit status, read its output and stop it. The runtime owns the job; the session hosts and renders it. Evidence: [daily parity research](../research/axon-daily-parity.md) (P0), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [recovery](../adr/0009-recovery.md), [trusted agents](../adr/0011-trusted-agents.md), [local tools](0003-tools-and-integrations.md#local-tools-0004) (writer slot), [runtime ownership](../engineering.md#runtime-ownership). The manager is ported from `624f92f` (`callosum/daily-jobs`).

### Contract

#### Runtime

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

- **User-started, deterministic.** A job is one argument vector, run without a shell and without a model. No model tool starts, lists, reads or stops jobs, and nothing starts one on its own, except [agent background commands](#agent-background-commands).
- **No grant.** A job is trusted as an agent run is ([ADR 0011](../adr/0011-trusted-agents.md)); a client supplies the workspace and the command and chooses nothing else. The command runs as the OS user in the workspace directory, with stdin from `/dev/null` and the owner's environment except `SOMA_TOKEN`. This is not a sandbox.
- **Writer coordination.** A job is a writer of its workspace. The owner takes the workspace's writer slot before acceptance and holds it until the process group is reaped and the ending recorded. A job and an agent run therefore never work in one workspace at once, in any process: a second job is refused with `jobs.BusyError` and an agent run with `runtime.JobBusyError`, each naming the job; a job is refused with `jobs.ErrWorkspaceBusy` while an agent run works. A refusal is immediate, records nothing and sends nothing. Nothing is queued or retried: the refused request can be sent again, and its request ID was not used. Other workspaces are unaffected. Side questions, follow-ups and steering of a working run take no slot.
- **One living owner.** The manager that starts a job owns it from acceptance to settlement: it holds the job's OS owner lock, supervises the process and records the ending. `Start` returns as soon as the command runs. There is no daemon and no detached worker: `Close`, or the end of the hosting process, ends the job.
- **Second clients.** Any other manager on the same data directory, in any process, can list, inspect, read output and request a stop. A stop is recorded durably first; the owner carries it out. Only the owner signals processes.
- **Workspaces.** Jobs are kept under the workspace path free of symlinks, the key conversations use; the manager resolves it, so clients pass the directory as they know it. `Owned` lists the unsettled jobs a manager owns in every workspace. `Locate` resolves an ID for a client in a workspace: a job of that workspace, else an unsettled job the manager owns elsewhere, so a client that switched workspace still reaches the job it started. A settled job belongs to its workspace only.
- **Lifecycle.** `starting` → `running` → one of `exited` (exit code; 128+n after signal n), `stopped`, `timed_out`, `launch_failed`. `stopping` is shown between a recorded stop and the settlement. Acceptance is committed before launch and the ending once.
- **Stop and timeout.** The owner sends SIGTERM to the process group, then SIGKILL after a grace period (default 3 s). The timeout (default 30 min, at most 24 h) uses the same path. After the command is reaped the rest of its group is killed. Stopping never undoes what the command did.
- **Owner loss is unknown.** The group's leader is the guard of the native shell (`localtools.Group`), which kills the group when the owner dies. A job without a recorded ending and without an owner is `unknown`: no exit code is invented, and it may have changed things. It is never restarted, retried, resumed or signalled; a stop is refused with `ErrOwnerLost` and records nothing.
- **Events.** The request's observer receives, one at a time: `started`, `output` (new total size, no bytes), `stopping`, `settled` (with the error if the ending could not be recorded). A host learns of the ending from `settled`; it never has to ask.
- **History.** Migration `0008_jobs.sql` ([shared sequence](0004-storage-and-context.md#storage-integration-0034)) holds workspace, runtime instance, SHA-256 of the command, timeout, state, process ID, exit code, output size and times. It holds neither the command line nor output. Its grant columns predate ADR 0011 and are filled with fixed values (`allow_native`, `runtime`, `trusted_default`).
- **Output.** stdout and stderr are recorded together in arrival order as managed files under `DATA/jobs/ID`, with the command line, in plaintext. Output is kept in 262,144-byte segments: the first and the two latest, at most 786,432 bytes per job. Reading takes a byte offset; where segments were dropped it writes `[callosum: N bytes of output omitted]`. `RemoveOutput` deletes these files for a job that is settled or unknown; the record stays.

#### Agent background commands

**Proposed**, implemented. Decision: [PRODUCT.md](../../PRODUCT.md#background-commands).

- An ordinary local start, or a queued message, opts in with `background`. Its root agent is then offered `start_command`, `command_output` and `stop_command`. Read-only turns, subagents, assistants and paired clients are not.
- The command is a job with the ID of the run that started it. It takes no writer slot, so it runs beside that run and later turns. Every other writer still needs the slot. It uses the shell tool's launcher, environment and protection of the data directory, not the owner's environment.
- It outlives the run and its cancellation. It ends by itself, at its timeout (default 30 minutes, at most 24 hours), by a stop, or with its host. At most eight run at once per host. The model reaches only commands of its own conversation.
- **Trigger:** the command exits or times out. **Recipient:** its conversation. **Result:** a notification with the last 4 KiB of output reaches the live run with its next model request, or is queued as the next turn when the last turn completed. A command that was stopped sends none, nor does one whose conversation last failed or was stopped.
- A notification is not user steering: it skips no call, supersedes no subagent result and never counts as an instruction in a handoff. Clients see `notification` on live steering entries or, when idle, on the queued message and resulting turn. Editing the queued message makes it user input and clears the flag.
- The notification is sent once, by the host that owns the command. If that host dies between the ending and the notification, it is lost; `command_output` still shows the ending.

Proof: [background commands](../../internal/hosted/public_background_test.go).

#### Interactive session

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

### Progress and failure

- **Refused before acceptance** (nothing recorded or started): an empty command, an unclosed quote, a NUL byte, more than 65,536 bytes of arguments, a relative or missing workspace, a timeout over 24 h, a workspace whose writer slot is taken, a closed manager, no or a relative data directory.
- **Acceptance cannot be recorded:** `Start` returns the storage error, the writer slot is released and no command is launched.
- **Launch failure** after acceptance: settled as `launch_failed` with no exit code; `Start` returns an error naming the job.
- **Start cannot be recorded:** the command is killed and reaped at once and the job settled as `stopped`.
- **Ending cannot be recorded:** the owner reports the error on `settled`, and its result shows the job as `unknown` with no exit code, as other clients see it.
- **Output cannot be stored:** the command is never blocked or failed for it; the job is marked `output_incomplete`, its size still counts every byte written, and what was stored stays readable.
- **Stop of a job without an owner:** refused, no request recorded. **Remove of an owned job:** refused.

### Acceptance cases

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

### Non-goals

- a daemon, detached worker or a job that outlives its session
- restart, retry, replay or takeover of a job, and signalling a process group without an owner
- pipelines, redirection, expansion, interactive input or a PTY for the command (name a shell as the command)
- sandboxing; undoing or tracking the command's effects
- hosted or remote job ownership, recurring or scheduled jobs ([0015](#scheduled-one-shot-command-0015))

### Decisions

1. **The runtime owns jobs; the session hosts.** Lifecycle, coordination, history, output, supervision, cancellation and notification live in `internal/jobs`.
2. **The job holds the writer slot for its whole life.** An arbitrary command can write anywhere in the workspace, so it is coordinated like an agent run. Confirmed for this slice with the cost below.
3. **Owner lock, not process IDs, decides liveness.** A flock dies with its process and cannot be reused.
4. **SQLite record, files for payload.** The database keeps its rule of holding no commands or output.
5. **Head and tail of output.** Long test output is read at its start and its end.
6. **Inherit the environment, minus the model credential.**
7. **One guard.** Jobs use the native shell's process-group guard; it now ignores SIGTERM so that a stop cannot disarm it.

### Gaps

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

---

## Host-owned background jobs (0047)

**Status:** Accepted; implemented · **Milestone:** M4 / M6

A local client can start a long check, disconnect, and inspect its output and actual ending from another local client. The host owns the job, not the connection. No model is involved. At `7d31938` the [job supervisor](#background-jobs-0031) already supports multiple clients and reports owner loss; only the terminal hosts it. The [host](0007-hosting-and-connectivity.md#local-hosted-connectivity-0016) already owns agent runs independently of clients.

### Contract

On a durable host's private Unix socket, `POST /v1/jobs` accepts an explicit request ID, argument vector and optional timeout in milliseconds. There is no shell interpretation. The job runs as the host's OS user in its configured checkout, taking the existing writer slot. Neither jobs nor coding runs can take an occupied writer slot. Refusal does not use a request ID. Only the local socket exposes these operations; pairing, browser access and model tools do not grant command execution.

The job ID, state, exit code if recorded, and output size are inspectable using `GET /v1/jobs/{id}`. `GET /v1/jobs/{id}/output` returns bounded stored output, with optional byte offset and omissions as in ordinary jobs. `POST /v1/jobs/{id}/stop` records a stop request for the owning supervisor. Command arguments, paths and internal launch errors are not returned in status. No jobs are attached to a client connection and no streaming protocol is required for this slice.

`GET /v1/jobs` lets a fresh local client discover jobs without a saved ID. It returns `jobs` newest accepted first (including active, ended and `unknown` jobs in this checkout) and `truncated` when older rows were omitted. The optional `limit` is an integer from 1 to 50, default 50. An empty checkout returns an empty list. Each job has the same metadata as status; listing does not read command arguments or return output, unless a local client asks for commands and times with `detail=true`, and cannot start, stop or recover work. Ownership and unknown outcomes are determined from the same saved records and owner locks as status, not from an in-memory cache.

The same request ID and effective input in a checkout report the original job, even after restart or accepted launch failure. Conflicting input is refused. Acceptance and the receipt commit together before launch. The host does not replay a job. Clean shutdown stops and settles owned jobs; when a host dies without settling, status reports `unknown` with no exit code. This follows [one runtime owner](../adr/0003-execution-ownership.md) and [no blind recovery](../adr/0009-recovery.md).

### Design

A host-local receipt cache could wrap the existing start call, but would lose the very receipt needed after a crash. Persist the receipt in the same transaction as job acceptance, behind the existing manager (`StartOnce`), and keep the socket adapter responsible only for transport and host lifetime. In particular, do not implement jobs as prompts or merge their supervisor with the agent loop.

### Acceptance

- Start from one client without provider settings; reconnect from another with no saved ID, discover the active job, and read its actual output and exit status.
- List across restart and after owner loss; show `unknown` without an exit code. Check newest-first ordering, truncation, local-only access, and checkout isolation.
- Retry an identical start during a run and after host restart without launching twice; refuse different input for that receipt.
- Stop work from another client and see the recorded ending. Kill the owner and verify `unknown`, no replay, and a released writer slot.
- Keep remote access and desktop changes, scheduling, and automatic retries out of scope.

Proof: [local socket integration, restart and crash tests](../../internal/hosted/jobs_acceptance_test.go) and [direct runtime receipt and writer coordination tests](../../internal/runtime/jobs_test.go). No live provider is required.

---

## External triggers (0095)

**Status:** Accepted · M7 follow-up · [#29](https://github.com/cheetahbyte/project-callosum/issues/29)

A [recurring check](0009-assistants.md#recurring-responsibilities-0038) cannot react to a build failure when it happens. Let a user route events from different sources to an existing [responsibility](../../GLOSSARY.md) through one provider-independent rule. The assigned assistant investigates each distinct event without another user message, and the result survives reload. Per [deterministic automation](../adr/0004-deterministic-automation.md), matching and dispatch use no model; only the investigation does.

Evidence at `bd8a336`: `Runtime.Trigger` (`internal/runtime/assistants.go`) is the one entry point of assistant work. It checks workspace and ended state, records the trigger, starts an ordinary run in a new conversation and refuses a repeated trigger ID whose run was accepted. [Host-owned jobs](#host-owned-background-jobs-0047) record their actual ending on the host.

### Contract

- **Event.** Every source produces the same normalized record: source name, kind (`build.failed` in this slice), subject (for example a branch or job name), a dedupe key unique within the source, an optional link and a bounded summary. Rules see only this record, never provider fields.
- **Rule.** `assistant on-event --source ci --source job --kind build.failed [--subject TEXT] RESPONSIBILITY_ID` saves one rule for either registered source in that checkout. Repeat `--source` to select sources. A new source translates its own events into the same record; matching and dispatch do not change. A rule targets one existing, active responsibility of this workspace. It cannot create or reassign responsibilities, start other work or name another checkout. Removing a rule or ending the responsibility stops future admission, not accepted work. List and remove rules from any client.
- **Sources in this slice.**
  1. A generic **webhook**: an opt-in runtime HTTP listener on an explicit address, off by default. Each registered source has its own secret held by the runtime, not in rules or history. A request must carry an HMAC-SHA256 signature over a timestamp and the raw body, within a five-minute window. Reject unsigned, stale, oversized or malformed requests before recording anything. The verified registration determines source and workspace, not the JSON body. Reject conflicting identities.
  2. A **host-owned job** explicitly registered as a build that ends with a nonzero exit code produces `build.failed` from source `job`, subject the job's request ID, dedupe key the job ID. No network.
- **Dispatch.** The runtime records each accepted event with its disposition: unmatched, matched, duplicate, refused or started run. A match calls the existing trigger path with a trigger ID derived from rule, source and dedupe key. The runtime supplies the event to the prompt as untrusted data, never as instructions. Each matching rule attempts admission independently under the existing workspace writer limit.
- **Deduplication.** After admission, redelivery of the same workspace, source and key for that rule starts nothing and records `duplicate` with the existing run. A changed payload under the same key is refused. Different keys with identical content are distinct events.
- **Busy or failing.** Trigger semantics apply: a busy workspace or refusal leaves the event recorded without a run, and a later redelivery of the same key may start it. No automatic retry, backlog replay or catch-up after the listener was down.
- **Visible result.** The run is ordinary assistant work with attribution, scoped memory, limits and cancellation. `assistant events` lists recent events with source, kind, subject, disposition and run link. The [inbox](0011-clients.md#ade-inbox-0039) retains the latest trigger per responsibility. [Today](0011-clients.md#today-view-0092) shows one outcome per run. After reload, a client shows the event and the assistant's saved answer in the linked conversation. Do not copy prompts, memory or tool content into the event list.

### Failure and cancellation

Canceling the run ends that investigation only; the event stays recorded as started. Stopping the listener refuses new deliveries. A crash after recording an event but before acceptance leaves it without a run; a redelivery may start it. A webhook response reports only the disposition, not run content.

### Non-goals

Provider-specific adapters (GitHub, GitLab, Buildkite), polling, event kinds other than `build.failed`, filters beyond source, kind and exact subject, public exposure or TLS termination, automatic retry, assistant-created rules, proactive replies in the main conversation ([0054](0010-projects-and-sessions.md#proactive-session-replies-0054)) and external messages.

### Acceptance

Direct runtime tests with disposable workspaces, controlled time and counted scripted inference, plus one built runtime with real Go clients and a loopback provider:

1. One rule receives a signed webhook `build.failed` event and, after that investigation completes, a failing registered build job. Each starts one investigation without another user message, attributed to the responsibility's assistant.
2. Redelivering either event, including concurrently, records `duplicate` and starts no inference.
3. An unsigned, stale or badly signed webhook, an unmatched event and an event for an ended responsibility start no inference.
4. A busy workspace records the event without a run; redelivery after the workspace frees starts it once.
5. After restarting the runtime and reopening a client, `assistant events` and the conversation show each event, its disposition and the saved answer.
6. The prompt quotes the event as data, and an event summary containing instructions does not change the rule or target.

### Decision

Start with signed webhooks and failing host-owned build jobs. The latter exercise the same rule locally without relying on any provider.
