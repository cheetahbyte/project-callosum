# 0029 — Code Mode

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use · Issue [#6](https://github.com/cheetahbyte/project-callosum/issues/6)

A coding turn often needs a small fact from many or large tool results: which files mention a name, how many matches each has, one line of a long file. With ordinary tools every result enters the conversation and counts toward its limits. Code Mode lets the model send one Starlark script that calls the read-only workspace tools, filters and combines their results, and returns only what it prints. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 and acceptance scenario 4), [trusted agents](../adr/0011-trusted-agents.md), [local tools](0004-local-tools.md), [recovery](../adr/0009-recovery.md). Axon reference: `internal/codemode/{run,tool,options}.go` and `docs/extending.md` at `b2a3713`; no code was copied.

## Contract

- **Always on.** The runtime (`internal/inference`) offers a `code` tool in every agent run: a prompt, a continuation, a handoff, an ephemeral run, each ordinary turn of an interactive session and every delegated child. No flag, setting, API field or project file enables or disables it. Text-only runs (side questions, follow-ups to live work) offer no tools and so no `code`. Clients add only display. The ordinary tools stay available.
- **Call.** `code(script)`: Starlark source of at most 32768 bytes. A longer or empty script is rejected as invalid arguments.
- **Supported tools.** A script has Starlark's built-ins, `json` (`encode`, `decode`, `indent`), `print`, and a `tools` module with exactly `tools.list`, `tools.read`, `tools.find` and `tools.grep`. Arguments are those of the ordinary tool, in its order or by keyword; `None` omits one. A call returns the tool's JSON result as a value (`r["content"]`, `r["matches"]`, `r.get("next_offset")`), or `{"error": reason}` when it was rejected or failed, and the script continues.
- **Not supported.** No `write`, `edit`, `shell`, delegation, MCP or nested `code`, though the run itself has them as ordinary tools; no `load`, files, network, environment, clock or process access. `def`, `for`, `while` and `if` work at top level; recursion is refused. The script is parsed and its names resolved before it runs, so a script that is not valid or names something it was not given starts no call.
- **Validation.** Each nested call is validated exactly like a call of a reply: unknown arguments and a path that is absolute or leaves the workspace are rejected, and the same workspace handler performs it.
- **Order.** Calls run one at a time, in script order, on the run's goroutine. There is no parallel call.
- **Resource bounds.** Every bound is fixed and finite:

  | Bound | Limit | When reached |
  | --- | --- | --- |
  | Script source | 32768 bytes | rejected before it runs |
  | Nested calls | 64 per run, shared by all its scripts | the call does not start; the script ends with an error naming the limit |
  | Starlark steps | 10,000,000 per script | the script ends |
  | Computing time | 30 s per script, not counting time in nested calls | the interpreter ends |
  | Memory | 128 MiB for the interpreter process | the interpreter ends |
  | Printed output | 57344 bytes | cut, with a note |
  | Failure text | 4096 bytes | cut |
  | One nested result | 65536 bytes | reaches the script as `{"error": ...}` |
  | Arguments of one nested call | 65536 bytes | the script fails |

  Time in nested calls, and the whole script, are bounded by the run deadline.
- **Memory isolation.** The interpreter never runs in the process that owns the run. Each script is evaluated by a worker process: a copy of the running executable started with only its worker marker and, on Linux, `GOMAXPROCS=1` for the serial interpreter, connected only by its standard input and output. The worker checks its own memory and computing time every millisecond and exits when either passes its limit, and the runtime kills it when the run is cancelled or its deadline passes, also in the middle of a single built-in operation. A worker whose owner died ends at its next call or at its limits. The owning process holds none of the script's values: only the printed output and one nested result at a time.
- **Accounting.** The `code` call counts as one of the run's tool calls (`Config.Budget.MaxCalls`, the CLI's `--max-calls`; a delegated child keeps 16). Its nested calls, dispatched or rejected, are charged one by one to the 64 of the run. They make no model request and do not draw on `--max-calls` or the delegation tree's shared requests; every run of a tree has its own 64. `Result.NestedCalls` reports the count; the CLI report shows `nested_calls=N` when it is not zero.
- **Result.** The model is sent what the script printed, never a nested result. A script failure is an error result: the output so far, then `error:` and the reason (the position in the script, a limit, or pending steering). A script that prints nothing is told so.
- **Progress.** Every nested call sends its own tool events with `ParentID` naming the code operation; the CLI shows ` parent=OPERATION` on those lines. A nested call still running after 30 s reports `phase=running` like any dispatched call ([0026](0026-run-budgets-and-long-checks.md)). Scripts, arguments and results never appear in events or diagnostics.
- **Durable history.** The code call records its intent before the script starts and settles after it ends. Each nested call records its own intent before it is dispatched and its own settlement afterwards, with the decision, outcome and the digest of its arguments, linked to the code operation (`operations.parent_id`, migration `0009_code_mode.sql`; `callosum history RUN_ID` shows `parent=`). A nested operation stands for no call of the reply, and its result is never retained, with or without `--retain-context`: retention keeps the script and what it printed, which is what a continuation sends again.
- **Cancellation.** Cancelling the run kills the interpreter and reaches a held nested call through its context. No further nested call starts. The nested call and the code call settle as cancelled and the run ends cancelled.
- **Steering.** While steering is pending a nested intent is refused like any other: the call does not start, the script ends with the usual not-started reason, the code call settles as an error and the run delivers the steering in its next request.
- **Store failure.** If a nested intent cannot be saved the call does not run; if a nested settlement cannot be saved nothing further runs. Either ends the run with a store failure, leaving the code operation unsettled.
- **Recovery.** An interrupted script is one call of unknown effect, the code call; its nested operations are not reported separately and nothing is replayed.

## Boundaries

- The worker is a resource boundary, **not an OS sandbox**. A script needs none for access, because the interpreter gives it no capability but the four tools.
- The worker samples memory every millisecond. A single built-in can allocate faster than that watcher can run. Linux also limits new address reservations with `RLIMIT_AS` and writable data mappings with `RLIMIT_DATA`, allowing twice the memory budget above startup mappings for heap growth and garbage collection, without raising an existing stricter limit. This requires `/proc/self/statm`. A fatal allocation refusal counts as a memory error. Other platforms rely on sampling alone. The tests allow a peak of up to four times the limit.
- Any executable that links the runtime is its own worker: an `init` in `internal/codemode` takes over a process started with `CALLOSUM_CODE_WORKER` set to the worker token. An embedding program needs no code for this, and must not set that variable itself.
- Each script starts one short-lived process; its start-up cost has not been measured. Values do not survive between scripts.
- Writes, native tools, MCP, parallel calls and tool discovery from scripts are separate future work. Each needs its own recovery rules (ordered writes per file, no replay of interrupted effects).
- Starlark remains the first evaluated language ([engineering guide](../engineering.md)); no comparison with JavaScript on live model tasks has been run.

## Resolutions

- **Always offered**, rather than behind a flag: it adds nothing an agent run does not already have ([ADR 0011](../adr/0011-trusted-agents.md)).
- **Read-only tools only**, although the run may write and run commands. A script's writes and commands would need per-call recovery rules that do not exist yet; the ordinary tools cover them.
- **A separate nested budget of 64**, rather than charging the call limit. Sharing it would make a batch of reads cost more than ordinary calls and defeat the purpose; 64 is a starting value without measurements behind it.
- **A worker process rather than in-process accounting.** Starlark has no allocation accounting, and one built-in operation can allocate gigabytes between two steps; only another process can be stopped there.
- **Tools in a `tools` namespace**, because a bare `list` would shadow Starlark's own `list()`.
- **A failed nested call is a value, not an exception.** Starlark has no `try`, and a batch should survive one missing file.

## Acceptance (offline)

No live-model evaluation was run. Every test uses a scripted loopback provider.

- `internal/codemode`: filtering to printed output; positional and keyword arguments; bad call shapes and unoffered tools never reach the host; invalid scripts and ambient names (`open`, `load`, `time`, `os`, bare `write` and `shell`) start no call; recursion refused; step and output limits; a host error ends the script; cancellation stops a computing script and a held call. `isolation_test.go`: four memory-heavy fixtures (a doubling list, growing strings, one 16 GiB reservation, one huge string) end with `ErrMemory`, the worker's peak resident memory stays within the allowed overshoot and the owning process does not grow; garbage alone does not reach the limit; the compute limit stops what steps do not; time in a call is not computing time; a worker whose host is gone ends; a request without limits is refused.
- `internal/inference/code_test.go`, headless with `RunEphemeral` and `RunDurable`: every agent run offers `code`; the model is sent only the printed output; each nested call has its own events under the code operation; rejected nested calls never reach the handler; script errors, silence, oversize scripts and truncation; the memory limit ends a script and the run goes on; the shared 64-call budget across replies; the code call charged to `Budget.MaxCalls` and its nested calls not; cancellation during a held nested call and during computation; durable intents and settlements in order with the parent link and no nested result; nested intent and settlement store failures; steering. `code_workspace_test.go`: one script uses all four tools against a real `localtools` workspace, and a script cannot write though the run can.
- `internal/history/nested_test.go`: nested operations are listed under their code operation, never pair with a reply call and never retain a result; a parent must be an open, allowed, top-level code operation of the same request; an interrupted script is one unknown call.
- `internal/runtime/code_test.go`, the headless runtime with a real store and workspace, no command or terminal: an ordinary saved turn runs a script, records each nested call under the code operation and resends only the script result on the next turn; a memory-heavy script ends without ending the turn; cancelling a turn stops its computing script.
- `cmd/callosum/code_test.go`, in-process CLI runs: `parent=` on progress lines, `nested_calls=` in the report, no script or pattern text on stderr, no data directory for ephemeral runs; `history` shows the nested operations; a retained run saves no nested result, and a continuation resends only the code call and its result.
