# Run record

**Status:** draft, third revision after three fresh-context reviews and a second opinion

## Problem

When work ends, Axon already reports the check command's attempts: in the transcript, in the `checks failing` status segment, in `axon ask --json`, and as `check_start` and `check_end` over RPC. What it does not report is evidence for the plan steps. A ticked step such as "Run `./scripts/check.sh`. Expected: passes" is the agent's word: the plan step gate checks that the box is ticked, not that the command ran, how it ended, or whether files changed afterwards. The user, a reviewer, and Cortex cannot tell a step that has evidence from one that was only ticked.

Axon executes every command and every file change itself, but the facts are scattered and partly lost: a `bash` result reaches the agent as text and an error flag, subagent edits arrive as a path list when the child's run ends, and a background command's result ends in a text notice.

## Solution

When the completion gate ends work that changed something, Axon writes a **run record**: what it observed, with no model involved. For each run step and capture step ticked during the work it states the evidence, under one contract:

> Axon observed this exact command line launch from the repository root and end with this result, and observed no qualifying file change since it was launched.

The contract is about the command line, not about a program: Axon does not interpret shell syntax, so it never claims that a particular executable ran. Plans therefore name command lines that do not hide a failure, and the agent runs them exactly as written.

When ticked steps lack evidence, the agent is told once, before the check command runs, so it can run what is missing or say why it does not apply. What still lacks evidence afterwards appears in the record.

## Terms

- **Work:** the gate's pending work, from the first run with nothing pending until the gate reaches a result.
- **Command text:** the `command` argument of a `bash` call as Axon is about to execute it: after `PreToolUse` hooks may have rewritten it, with surrounding whitespace removed, before Axon applies the `bash.prefix` setting.
- **Launch** and **settlement:** a `bash` command's process starting, and the runner's final result for it once its output is drained. The gate gives each launch a number in the order it receives them; "launched last" means the highest number. A settlement has one outcome: `exit N` (the process ended by itself with code N), `signal`, `timeout`, `cancelled`, or `unknown` (no process state).
- **File change:** a successful `edit` or `write`, except a `write` known to leave the file identical. It carries the path of the file actually written, with symbolic links resolved. It **qualifies** for freshness inside the current worktree unless that path is a plan file or lies inside the repository's `docs/evidence/`.
- **Plan file:** a Markdown file under `docs/plans/` from which the gate read task checkboxes at the baseline or reads them now.
- **`docs/evidence/`:** that directory at the repository top, provided it is a real directory there: not a symbolic link, and resolving to exactly `docs/evidence` under the repository's resolved top. Otherwise nothing is exempt and every capture step reads `missing`.
- **Observation:** a launch, a settlement, or a file change, reported to the gate by the code that performed it and numbered by the gate in the order it receives them, across the main session, `codemode` scripts, and subagents.
- **Run step:** a plan step whose text starts with `Run` followed by a code span, its command. With `Expected: fails` outside the code span it is a **fails step**, otherwise a **passes step**.
- **Capture step:** a plan step whose text starts with the word `Capture` and whose first code span is one literal path relative to the repository top. Give each variant its own step. Glob and brace expressions report `missing` with guidance rather than expanding.
- **Match:** a launched command matches a run step when its working directory, resolved at launch, is the repository root and its command text equals the step's command, character for character. Nothing else matches: not a prefix such as `cd dir &&` or `CI=1`, not a suffix such as `2>&1` or `| tail`.
- **Examined step:** in a plan section the plan step gate examines, a run or capture step whose text is ticked more often now than at the baseline. Each such text is examined once.

## Behavior

### What is observed

1. An `edit` or `write` call succeeds. The gate receives the file change after the file is written and before the call returns. A `write` that read the previous contents and found them identical produces none; a `write` that could not read the previous contents counts as a change. Proof: `test`.
2. A `bash` call starts a process. The gate receives the launch when the process starts and the settlement when its outcome is known. A call that was refused or started no process produces neither. Proof: `test`.
3. Scenarios 1 and 2 hold inside a `codemode` script, in a subagent, and in a subagent's own subagent: each observation reaches the gate when it happens, not when the script or the child's run ends. Proof: `test`.
4. A command is started with `run_in_background`, or moves to the background on its own. The gate receives its settlement exactly once when it ends, also when it was stopped. Proof: `test`.
5. A command was launched during work that has since ended. Its settlement is dropped: it is not credited to later work, and a written record is never reopened. Proof: `test`.
6. The gate runs the check command itself. That run is observed like any other command, with the check command's text as its command text. Proof: `test`.
7. A `PreToolUse` hook rewrites `bun test` to `true`. The command text is `true`; a step naming `bun test` is not matched. Proof: `test`.
8. The `bash.prefix` setting wraps a command. The command text is unchanged, the outcome is the wrapped process's, and the observation carries the prefix that was actually applied, none when a `prefixSkip` entry exempted the command. Outcomes under a prefix count as evidence. Proof: `test`.
9. Work exceeds the bound of 512 commands or 256 KiB of command text. The commands with the lowest launch numbers are dropped, settled or not, so the kept commands are always the most recently launched; a later settlement of a dropped command is ignored, and the record is marked incomplete. A command text longer than 4 KiB is kept cut, marked, and matches nothing. Proof: `test`.
10. Evidence is incomplete and no kept command matches a run step. The step reads `evidence incomplete`, not `no matching command` or `no matching failure`: a dropped command may have matched. A passes step with a kept match is reported from it as usual, since every dropped command was launched earlier. A fails step with no kept qualifying failure reads `evidence incomplete` even when a later match is kept: the failing run it needs is the older one, and so the first to be dropped. Proof: `test`.

### How a passes step is reported

The matching command that was launched last decides.

11. No launched command matches. The step reads `no matching command`; the record never says the command did not run. When another command of the work contains the step's command as text, the record names the latest such command as a hint, not as evidence. Proof: `test`.
12. It has not settled. The step reads `still running`. Proof: `test`.
13. Its outcome is anything but `exit 0`. The step reads `failed`, whether or not files changed afterwards. Proof: `test`.
14. Its outcome is `exit 0` and a qualifying file change was observed after its launch, also one observed while it was still running. The step reads `stale`. Proof: `test`.
15. Its outcome is `exit 0` and no qualifying file change was observed after its launch. The step reads `verified`. Proof: `test`.
16. The step's command is `bun test`. `echo 'bun test'`, `bun test:e2e`, `cd apps/server && bun test`, `CI=1 bun test`, and `bun test 2>&1` do not match; `bun test` does. A step written as `cd apps/server && bun test` is matched by exactly that line. Proof: `test`.
17. After the last matching command passed, the agent ticks the box in the plan file and writes an artifact under `docs/evidence/`. Neither change qualifies; the step stays `verified`. An edit to `CHANGELOG.md` or to another non-exempt file in the worktree does qualify, and so does an edit through `docs/evidence/link` when that is a symbolic link to a file elsewhere; the step reads `stale`. Proof: `test`.
18. Two steps name the same command. Both rest on the same commands. Proof: `test`.

### How a fails step is reported

19. Some matching command of the work settled with `exit N`, N not 0, 126, or 127. The step reads `verified` and shows the one of those launched last, also when a later run passed and when files changed afterwards. Proof: `test`.
20. No such settlement exists. The step reads `no matching failure`. The text after `fails with` is not checked. Proof: `test`.

### How a capture step is reported

21. The path, with symbolic links resolved, is a non-empty regular file inside the repository's `docs/evidence/`, and its modification time is not earlier than the start of the work nor than the last qualifying file change, compared at one-second granularity with equal counting as not earlier. The step reads `present`. Proof: `test`.
22. As 21, but the modification time is earlier than one of the two. The step reads `stale`. Proof: `test`.
23. The path is missing, empty, not a regular file, or resolves outside `docs/evidence/`. The step reads `missing`, with the reason. Proof: `test`.

### Which steps are examined

24. A run step that was already ticked at the baseline, in a section where another box changed. It is not examined. Proof: `test`.
25. A ticked step is reworded during the work. Its new text counts as newly ticked and is examined. Proof: `test`.
26. A step that is neither a run step nor a capture step, and a step marked `Blocked:`. Neither is examined; the plan step gate treats them as today. Proof: `test`.
27. No section qualifies, or the gate fires in a different repository than the baseline's (where the plan step gate examines nothing today). The record has no step lines and no message is queued. Proof: `test`.

### The message to the agent

28. The gate fires and no plan step is open. Once the gate knows whether it would run the check command now (found, not declined, and approved; or none, declined, not approved), and before it runs it, the gate classifies the examined steps. The steps reading something other than `verified` or `present` lack evidence. Proof: `test`.
29. The only steps lacking evidence are passes steps that name exactly the check command the gate would run now from the repository root. No message is queued; the gate runs the check in this pass, and that run is their evidence. Proof: `test`.
30. Any other step lacks evidence. One message with source `check` is queued for the agent and the run continues; the check does not run in this pass. The message lists every step lacking evidence, those naming the check command included, with state and hint, asks the agent to run commands from the repository root and wait for them, regenerate captures after edits, or explain why a step does not apply, and holds at most 20 steps and 8 KiB, counting the rest. Proof: `test`.
31. The gate fires again for the same work. No second message is queued, whatever the states. The plan step gate and the check run and report as they do on any repeated gate today. Proof: `test`.
32. The message does not count toward `check.maxAttempts`, the limit that open-step failures and check failures share. Proof: `test`.
33. Open plan steps use up the attempts before the message was queued. The work ends, the record is written, and its `advisory` field reads `none`. Proof: `test`.
34. The message was queued. `advisory` reads `delivered` once the message is saved to the session log as an injected message, and `queued` until then. A run that ends in an error or a cancellation with the message still queued leaves the work pending, as today; the message stays queued for the next run of that work and is discarded when the work ends. Proof: `test`.

### When the record is written

35. The gate ends work it established as changed, with any result: `passed`, `failed`, `waiting`, `none`, `declined`, `not-approved`, or `cancelled` after the change was established. The steps are classified from the observations received until then, the check's own run included, and the record is written once. Proof: `test`.
36. The gate finds the work `unchanged`, the run is cancelled before the gate established a change, or the gate is not reached. No record is written. An artifact in an ignored `docs/evidence/` is no change by itself. Proof: `test`.
37. The gate defers because subagents are running ("Check waits for N agents"). No record, no message, no attempt; the work and its observations are kept. Proof: `test`.
38. The record holds `tree`, the fingerprint the gate took when the pass that produced the result fired. When the result is `passed` it also holds `treeAfter`, taken once after that check ended. Failed attempts and other results take no second fingerprint. A fingerprint Git could not produce is empty. Proof: `test`.

### Where it appears

39. The interactive transcript shows the record when the work ends, in addition to today's check rows: one line when the check passed or none was found, every examined step reads `verified` or `present`, and no open steps, omitted steps or incomplete observations remain. Otherwise it separates check status from evidence coverage and shows each unresolved step with its state and reason. Proof: `test` for the rows as text in both forms and for the event reaching the renderer; `shown`, a captured rendering with one `verified`, one `stale`, and one `no matching command` step; `manual`, whether the user reads it at a glance.
40. `axon ask --json` prints the record under `record` in every output that prints JSON today, `null` when none was written. An invocation that prints no JSON today (cancelled) still prints none. Proof: `test`.
41. An RPC client receives a `run_record` event after the record was saved to the session log. When saving fails, a notice says so and the event is still sent. The record is not listed in RPC history and does not end a history page. Proof: `test`.
42. A session in host mode has no gate: nothing is observed, no record is written, no message is queued. Proof: `test`.

## Decisions

- **Facts only, no model.** Reason: no judging-model call per finish, and every line traces to an observation. A judging model and a hosted trajectory model (raven-1) were rejected for this: they cost a call per finish, can be wrong, and a hosted service does not belong in the finish path of a tool that runs standalone.
- **The contract is the exact command line and its result.** Reason: both runners get one status for the whole shell line, and Axon's shell splitter is a read-only heuristic that loses connectors, comments, and quoting. Any rule that looks inside the line can be made to verify a command that never ran (`true # && bun test`, `exit 0 && bun test`). Rejected: substring matching; splitting into simple commands; a `cd dir &&` exception (it lets parsing back in, and a plan can write the `cd` itself). A wrong `verified` is the worst outcome; a missed one costs one rerun.
- **A plan that hides a failure verifies a hidden failure.** A step naming `bun test | tail` is verified by the pipeline's exit. Reason: the contract above. The `writing-plans` template states the rule for commands (outside this repository).
- **A fails step needs `exit N` other than 0, 126, and 127.** Reason: 126 and 127 mean the shell could not run the command, the most common false "failing before". The outcome still describes the line: `cmd < /missing` fails without starting `cmd`. Documented.
- **Outcomes under `bash.prefix` count, and the record shows the prefix.** Reason: the prefix is the user's own configuration, not something a project or plan can set, and the user's setup wraps nearly every command (`trs`); excluding wrapped commands would verify nothing. The evidence is as good as the prefix passing the exit code through. Rejected: excluding wrapped commands.
- **The whole feature in one version**, including background commands, `stale`, and capture steps. Reason: the user's decision; without them long test suites, which run in the background, and UI work would have no evidence. Rejected: a smaller first version.
- **The agent is told once, then the user is told.** Reason: a report that only reaches the user arrives after the agent stopped. One message bounds the cost of a non-matching command to one advisory continuation, which may take several model requests. Rejected: report to the user only; block until every step has evidence.
- **The message is queued once the gate knows whether it would run the check, and uses no attempt.** A step naming the check command is disregarded only when the gate runs that check from the repository root in the same pass; once a message is queued the check does not run in that pass, so the message lists that step too. Reason: the gate must not leave a step out on the promise of a run that a later pass, in another directory or with another `Check:` line, may not make.
- **The gate's own check run from the repository root is evidence.** Reason: it is the one command certain to run on the final tree; without it the agent would be told to rerun the check right before the gate runs it.
- **Plan files and `docs/evidence/` do not qualify for freshness; other observed changes inside the worktree do.** Reason: ticking a box and writing an artifact follow the command they record and would make every step stale. Capture paths are confined to one folder so that a plan cannot exempt a source file by naming it an artifact. An edit to documentation after the tests makes them `stale`, because Axon cannot know what a test reads; the gate's check still runs last. Limit: a test that reads external files, a plan file or an evidence file is not made stale by a later edit to it.
- **Freshness is measured from the command's launch, not its end.** Reason: a command that was still running when a file changed may never have read the change; a long test suite in the background while the agent keeps editing is the common case. Measuring from the launch can only cost a rerun. Rejected: measuring from the settlement, which a fresh-context review of the implementation showed to produce a wrong `verified`.
- **`docs/evidence/` must be a real directory at the repository top.** Reason: a symbolic link from `docs/evidence` to a source directory would exempt every edit there from freshness and let a source file read `present`.
- **Hooks and symbolic links are resolved before evidence is judged.** The command text is what Axon executes after hooks, and a file change carries the resolved path of the file written. Reason: a hook that rewrites `bun test` to `true`, or an edit through a link under `docs/evidence/` to a source file, would otherwise produce a wrong `verified`.
- **Only `edit` and `write` are file changes.** A formatter or `sed` run through `bash` is not observed, so a step can stay `verified` after it. Reason: seeing it means interpreting shell commands or fingerprinting the tree around every command, which Axon does only in read-only mode.
- **Only steps ticked during the work are examined, by counting ticked texts.** Reason: a step ticked earlier rests on commands of earlier work. Counting texts follows how the plan step gate compares boxes today.
- **`present` is a comparison of file metadata.** Axon did not witness the artifact's creation and does not look at what it shows.
- **`tree` and `treeAfter` are two observations, not proof of what the check tested or changed.** One extra fingerprint per work, only after a passing check.
- **Evidence is bounded** (scenario 9), and the record lists at most 200 steps and cuts each shown text at 512 bytes, counting what it leaves out. Reason: work can span many runs, and the record travels in RPC frames with a size cap. Commands are dropped strictly oldest launch first, running ones included, so the kept commands are the latest ones and a dropped later failure can never promote an older pass; a step left without any kept match reads `evidence incomplete`.
- **Nothing is added to the idle path, and no Git call or log write per tool call.** An observation is an append under the gate's lock. Background settlements arrive by callback; the gate never waits or polls. The transcript renders the record's lines when the event arrives and keeps no record object.
- **The record lives in memory with the work, like the gate's baseline.** After a process restart in the middle of work the observations are gone and the work starts over, as today. Rejected: rebuilding from the session logs.
- **The record is saved in the session log, is not replayed to the model, and is not in RPC history.** Reason: Cortex builds its paging cursor from the rows it renders, so a page holding only an entry kind it does not know would stop it from loading older history. The live event is safe: Cortex ignores event kinds it does not know. A resumed interactive session does not show earlier records in this version.
- **Host mode gets no record.** Reason: host mode has no gate, so Crumble bots have none. Accepted for now and recorded in the user's Callosum notes.

## Interfaces and data

All additive.

- **Tool result:** `bash` results carry the outcome (one of the five kinds, with the code for `exit N`), set on both execution paths, beside the existing file-change field, which now carries the resolved path of the file written. Never saved or sent to the model.
- **Session log:** a new entry kind for the run record. Replay skips it. It is not a history page boundary.
- **`axon ask --json`:** new key `record` beside `check`. `check` is unchanged.
- **RPC:** new event `run_record`. Version stays `1`. `docs/designs/rpc.md` gains the rule that clients ignore event kinds they do not know; today it states this only for output fields.
- **Record fields:** `check` (`command`, `result`, `failedAttempts`, as in today's report); `tree`, `treeAfter`; `changed` (distinct paths of observed file changes, not a tree diff, so it can be empty when a commit or a shell command changed the tree); `openSteps` (the gate's unresolved, unblocked steps, as today); `advisory` (`none`, `queued`, `delivered`); `incomplete`; `stepsOmitted`; and `steps`: per examined step its plan, task heading, text, kind (`passes`, `fails`, `capture`), state (`verified`, `stale`, `failed`, `still running`, `no matching command`, `no matching failure`, `evidence incomplete`, `present`, `missing`), and where it applies the deciding command (command text, directory it started in, outcome, prefix applied, origin: main, script, subagent, or gate), the hint, or the reason.
- **Settings:** none.

## Affected code

- `internal/check/gate.go`: receives and numbers observations, bounds them, classifies steps, queues the one message, takes the second fingerprint, reports its own check run, writes the record. Follows `Note` and `steps`.
- `internal/check/plan.go`: recognises run, fails, and capture steps and counts ticked texts against the baseline. Follows `parseStep`, `blocked`, `boxChanged`. `internal/check/line.go`: its code-span reading is reused.
- `internal/core/tool.go`: the outcome on `ToolResult`, beside `Change`.
- `internal/tools/files/write.go`, `internal/tools/edit/edit.go`, `internal/tools/path.go`: a file change carries the resolved path of the file written, and a `write` that could not read the previous contents reports a change.
- `internal/tools/bash/bash.go`: sets it on the job-runner path and the direct path, and exposes the command text and the prefix applied.
- `internal/agent` (`nested.go`, `tools.go`, `agent.go`): reports observations to the gate as they happen, nested calls included; delivery of the queued message. Follows `runCall` and the existing injection path.
- `internal/subagent` (`manager.go`, `child.go`, `delegation.go`): passes a child's observations up when they happen, beside the `Edited` callback that fires at run end.
- `internal/background/manager.go`: reports launch and settlement once each. `internal/app/app.go`: wires the callbacks to the gate, beside `OnExit` and `Edited`.
- `internal/session/log.go`: the entry kind. `internal/core/event.go`, `internal/rpc/wire.go`, `internal/rpc/client.go`: the `run_record` event, beside `check_end`.
- `cmd/axon/ask.go`: the `record` key. `cmd/axon/attach.go` (event dispatch) and `cmd/axon/interactive_tools.go` (rows, beside `checkLines`).
- `docs/extending.md` (Checks), `docs/designs/axon.md` (Completion gate), `docs/designs/rpc.md`, `CHANGELOG.md`.

The paths are as on disk on 2026-12-18, while an unrelated repository-wide change was uncommitted in the working tree; the plan must re-check them.

## Testing

Unit tests only, with a temporary `AXON_HOME` and outcomes the test controls; no full runs.

- **`internal/tools/files`, `internal/tools/edit`:** the resolved path on a file change, also through a symbolic link, and a change reported when the previous contents could not be read.
- **`internal/check`**, with synthetic observations and a temporary Git repository (a new fixture; the gate has no unit tests today): matching, every state, examined steps, the bound, freshness and the two exempt locations, capture metadata, when the message is queued and what it lists, attempts, deferral, dropping observations of ended work, the fingerprints, and the record's contents and publication order (saved, then event).
- **`internal/tools/bash`:** the outcome kinds on both execution paths, the prefix actually applied, and no observation for a call that started no process.
- **`internal/agent`:** the command text after a hook rewrote it; observations reported at the stated points and in order for main and nested calls; the queued message's delivery and the `advisory` milestone; a run that never reaches the gate.
- **`internal/subagent`:** a child and a delegated leaf report up when the observation happens.
- **`internal/background`:** one launch and one settlement per job, stopped jobs included.
- **`internal/rpc`:** the event's wire shape, and that history neither lists the record nor ends a page on it.
- **`internal/app`:** callbacks wired to the gate; host wiring creates no gate.
- **`cmd/axon`:** the JSON output assembly with and without a record and on the branch that prints none; the transcript rows as text in both forms; the event reaching the renderer.

## Out of scope

- Blocking the run on a step without evidence, beyond the one message.
- Any model that judges whether the work is complete.
- Interpreting shell syntax; claiming that a particular program ran.
- Checking the text after `fails with`, or what an artifact shows.
- Reading the Acceptance section of a plan; `manual` proofs.
- Observing file changes made by shell commands.
- Rebuilding observations after a restart.
- The record in RPC history, and in a resumed interactive session's transcript.
- Host mode, and with it Crumble bots.
- Showing the record in Cortex.

## Open questions

1. **The transcript block's wording and name.** "Run record" is this spec's term; nothing in the interface is named yet. Decides: the user, on seeing the captured rendering of scenario 39.
