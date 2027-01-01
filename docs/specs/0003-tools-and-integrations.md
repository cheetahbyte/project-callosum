# 0003 — Tools, MCP integrations and attachments

Local workspace tools, Code Mode, MCP servers, persistent assistant integrations, message attachments, and reply files.

## Contents

- [Local tools (0004)](#local-tools-0004)
- [Code Mode (0029)](#code-mode-0029)
- [MCP stdio server (0030)](#mcp-stdio-server-0030)
- [Assistant integrations (0056)](#assistant-integrations-0056)
- [Message attachments (0069)](#message-attachments-0069)
- [Files in replies (0098)](#files-in-replies-0098)

---

## Local tools (0004)

**Status:** Proposed · **Milestone:** M1

An Execution can inspect a failing test, edit its source, and rerun it in a disposable local Workspace. No daemon or container is required. See the [roadmap](../roadmap.md), [research](../research/local-tools.md), and [trusted agents](../adr/0011-trusted-agents.md).

### Dispatch

The owning Runtime binds the Run to its Computer and Workspace. A fixed in-process registry associates each model-facing Tool name and argument schema with a Capability handler. Every agent run is offered all of them, with no flag, grant or Approval; [ADR 0011](../adr/0011-trusted-agents.md) superseded the per-run grants and denials of [ADR 0010](../adr/0010-authority.md). Dispatch resolves the Tool against the request's offered set, validates arguments and binds the actual resources, then allows or rejects the call. Model output cannot change the offered set. Recheck cancellation just before acting, including after a queue wait.

- **Filesystem:** `list` (paged directory entries), `read` (paged UTF-8 text), `find` (paged paths by glob or substring), `grep` (paged matching lines by RE2 pattern), `write` (create or replace text), and `edit` (one exact, unique replacement). Paths are relative to the Workspace root; an absolute path or one that leaves the root is rejected as an invalid argument. `find` and `grep` run in-process, without an installed binary. They report symlinks without following them, skip version-control and dependency directories (`.git`, `node_modules` and similar) below the start, ignore binary files, skip files over 4 MiB, and stop at a 10-second deadline, 50,000 entries or 64 MiB read; the result then names the budget as `incomplete`, and progress marks the operation truncated. They do not honor `.gitignore`. Enforce containment during access, not by a string prefix check; reject escapes, including through symlinks. Replacements require the observed file revision; creates require absence. Refuse stale revisions or ambiguous edits without modifying the file. Report changed paths for successful mutations.
- **Shell:** `shell(command, cwd?, timeout_seconds?)` runs a foreground command with a finite default timeout and a Runtime-enforced maximum, closed stdin, and the user's environment: the exported variables of the login shell, overridden by those of the owning process, without `SOMA_TOKEN` and `CALLOSUM_*`. `PATH` holds entries only the process has, then the login shell's; a fixed `PATH` replaces a login shell that fails or takes over 5 seconds. The lookup is reused for 5 minutes. Exported secrets are therefore visible to commands, which could read them as the OS user anyway. The cwd defaults to the Workspace root. Shell executes **as the OS user** in every agent run. Commands can reach anything the OS user can, regardless of cwd, file-tool path rules, or worktree. This is **not a sandbox**: the operating system and connected services enforce access.

Serialize calls within an Execution for M1. Across Runs, admit one Callosum writer per Workspace at a time: an agent run holds an exclusive lock on the workspace directory, so a second concurrent agent run there, durable or ephemeral, is refused before anything is recorded or sent. The runtime returns `ErrWorkspaceBusy`; the CLI says another Callosum agent run is using this directory and exits 1. Once the run ends, the refused request ID starts its run normally. Resending the request ID of the run that holds the workspace gets the duplicate refusal naming that run, not the busy refusal. `ask`, follow-ups and `steer` are not agent runs and are not refused. Delegated children share their root's workspace handle. `write` and `edit` still check revisions. This does not lock out external writers or contain native commands.

### Acceptance and failure cases

Use scripted model responses, temporary Workspaces, and real local subprocesses:

- List, read, search, create and edit in the bound Workspace; page or explicitly truncate bounded results. Unknown tools, invalid arguments (including absolute and escaping paths), missing files and revision conflicts return actionable failures without unintended effects. A second agent run in the same Workspace is refused before anything is sent; a delegated child works in its root's Workspace without being refused.
- A run started without any flag offers shell and launches it without a prompt. Report launch, bounded stdout/stderr with truncation markers, and final exit status. Distinguish launch failure, nonzero exit, timeout and cancellation. After accepted cancellation start no new actions; signal the process group and reap the shell. A failed or stopped command may have changed state; do not promise rollback or that every descendant stopped.
- Correlate calls, progress, duration and known outcomes with the Run (see [observability](0001-execution-and-recovery.md#observability-0003)). For durable mutations and shell, record intent before dispatch and outcome afterward. If intent cannot be saved, do not act; if settlement is lost, report unknown effects and do not replay automatically. Keep raw payloads and secrets out of diagnostics; ephemeral Runs retain no Callosum history.

Proof of the workspace lock: [through the runtime directly](../../internal/runtime/workspace_test.go) and [from the CLI](../../cmd/callosum/ask_test.go) (`TestSecondAgentRunInDirectoryIsRefused`).
- If the owner dies, its shell process group is terminated by the guard. Processes that leave the group may survive.

### Non-goals

OS sandboxing, remote Computers, background jobs or PTYs (long foreground checks: [0026](0001-execution-and-recovery.md#run-budgets-and-long-checks-0026)), comprehensive shell change tracking, Code Mode implementation, dynamic plugins, and Axon/Crumble compatibility.

---

## Code Mode (0029)

### Accepted: Axon-style tool composition

At Callosum `7f3b26e`, `internal/inference/code.go` charges nested calls separately and recovery reports only the parent. For Axon-style scripts (Axon `b2a3713`, `docs/extending.md`), accept a single argument dictionary alongside existing syntax. Expose ordinary workspace edits and shell through the host, never directly from the interpreter. Keep serial order, revision checks and parent-linked progress. Remove the nested call count limit, including for effectful calls. Stop before dispatch on cancellation. Keep nested intents in history and never replay them. A script error cannot roll back a completed edit.

Offline acceptance: read, edit and verify a temporary file from one script; reject stale revisions; exceed 64 calls; interrupt a command and verify history after reopening. Keep the existing worker limits. Client migration is separate.

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use · Issue [#6](https://github.com/cheetahbyte/project-callosum/issues/6)

A coding turn often needs a small fact from many or large tool results: which files mention a name, how many matches each has, one line of a long file. With ordinary tools every result enters the conversation and counts toward its limits. Code Mode lets the model send one Starlark script that calls workspace tools, filters and combines their results, and returns only what it prints. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 and acceptance scenario 4), [trusted agents](../adr/0011-trusted-agents.md), [local tools](#local-tools-0004), [recovery](../adr/0009-recovery.md). Axon reference: `internal/codemode/{run,tool,options}.go` and `docs/extending.md` at `b2a3713`; no code was copied.

### Contract

- **Always on.** The runtime (`internal/inference`) offers a `code` tool in every agent run: a prompt, a continuation, a handoff, an ephemeral run, each ordinary turn of an interactive session and every delegated child. No flag, setting, API field or project file enables or disables it. Text-only runs (side questions, follow-ups to live work) offer no tools and so no `code`. Clients add only display. The ordinary tools stay available.
- **Call.** `code(script)`: Starlark source of at most 32768 bytes. A longer or empty script is rejected as invalid arguments.
- **Supported tools.** A script has Starlark's built-ins, `json` (`encode`, `decode`, `indent`), `print`, and a `tools` module with `tools.list`, `tools.read`, `tools.find`, `tools.grep`, `tools.write`, `tools.edit` and `tools.shell`. Arguments are those of the ordinary tool, in its order, by keyword or as one dictionary; `None` omits one. A call returns the tool's JSON result as a value (`r["content"]`, `r["matches"]`, `r.get("next_offset")`), or `{"error": reason}` when it was rejected or failed, and the script continues.
- **Not supported.** No delegation or nested `code`, though the run itself has them as ordinary tools; no `load` or direct interpreter access to OS resources. Host shell commands run with the user’s authority. `def`, `for`, `while` and `if` work at top level; recursion is refused. The script is parsed and its names resolved before it runs, so a script that is not valid or names something it was not given starts no call.
- **Validation.** Each nested call is validated exactly like a call of a reply: unknown arguments and a path that is absolute or leaves the workspace are rejected, and the same workspace handler performs it.
- **Order.** Calls run in script order. `parallel([{"tool":"read","args":{"path":"go.mod"}}])` returns results in input order. Up to four consecutive workspace reads (list, read, find, grep) may overlap with a concurrency-safe handler. Writes, edits, commands and MCP calls are barriers. A failed operation returns an error value; cancellation stops further dispatch.
- **Discovery.** `ALL_TOOLS` lists available entry points. `describe_tool(name)`, `describe_namespace(name)` and `search_tools(query, limit=10, namespace=None)` include descriptions and input schemas. `local` covers entry points; `mcp` names a standalone server. With assigned servers, use their names. Remote discovery uses ordinary `mcp_list` operations and may start servers. Call `tools.mcp_call({"tool":"echo","arguments":{"message":"hi"}})` with `server` added for assigned servers. Server data is untrusted. No server attachment carries over to another turn.
- **Values.** `store(key, value)` saves JSON immediately, including when a later statement fails. `load_value(key)` returns a new value or `None` if missing. The key is 1–256 bytes; each conversation has 128 keys and each encoded request fits 64 KiB. Durable values live in SQLite (`0043_code_values.sql`) independently of context retention. Ephemeral scripts share values only within their run.
- **Resource bounds.** Every bound is fixed and finite:

  | Bound | Limit | When reached |
  | --- | --- | --- |
  | Script source | 32768 bytes | rejected before it runs |
  | Starlark steps | 10,000,000 per script | the script ends |
  | Computing time | 30 s per script, not counting time in nested calls | the interpreter ends |
  | Memory | 128 MiB for the interpreter process | the interpreter ends |
  | Printed output | 57344 bytes | cut, with a note |
  | Failure text | 4096 bytes | cut |
  | One nested result | 65536 bytes | reaches the script as `{"error": ...}` |
  | Arguments of one nested call | 65536 bytes | the script fails |

  Time in nested calls, and the whole script, are bounded by the run deadline.
- **Memory isolation.** The interpreter never runs in the process that owns the run. Each script is evaluated by a worker process: a copy of the running executable started with only its worker marker and, on Linux, `GOMAXPROCS=1` for the serial interpreter, connected only by its standard input and output. The worker checks its own memory and computing time every millisecond and exits when either passes its limit, and the runtime kills it when the run is cancelled or its deadline passes, also in the middle of a single built-in operation. A worker whose owner died ends at its next call or at its limits. The owning process holds none of the script's values: only the printed output and one nested result at a time.
- **Accounting.** The `code` call counts as one of the run's tool calls (`Config.Budget.MaxCalls`, the CLI's `--max-calls`; a delegated child keeps 16). Nested calls have no count limit and do not consume `--max-calls`. `Result.NestedCalls` reports the count; the CLI report shows `nested_calls=N` when it is not zero.
- **Result.** The model is sent what the script printed, never a nested result. A script failure is an error result: the output so far, then `error:` and the reason (the position in the script, a limit, or pending steering). A script that prints nothing is told so.
- **Progress.** Every nested call sends its own tool events with `ParentID` naming the code operation; the CLI shows ` parent=OPERATION` on those lines. A nested call still running after 30 s reports `phase=running` like any dispatched call ([0026](0001-execution-and-recovery.md#run-budgets-and-long-checks-0026)). Scripts, arguments and results never appear in events or diagnostics.
- **Durable history.** The code call records its intent before the script starts and settles after it ends. Each nested call records its own intent before it is dispatched and its own settlement afterwards, with the decision, outcome and the digest of its arguments, linked to the code operation (`operations.parent_id`, migration `0009_code_mode.sql`; `callosum history RUN_ID` shows `parent=`). A nested operation stands for no call of the reply, and its result is never retained, with or without `--retain-context`: retention keeps the script and what it printed, which is what a continuation sends again.
- **Cancellation.** Cancelling the run kills the interpreter and reaches a held nested call through its context. No further nested call starts. The nested call and the code call settle as cancelled and the run ends cancelled.
- **Steering.** While steering is pending a nested intent is refused like any other: the call does not start, the script ends with the usual not-started reason, the code call settles as an error and the run delivers the steering in its next request.
- **Store failure.** If a nested intent cannot be saved the call does not run; if a nested settlement cannot be saved nothing further runs. Either ends the run with a store failure, leaving the code operation unsettled.
- **Recovery.** An interrupted script is one call of unknown effect, the code call; its nested operations are not reported separately and nothing is replayed.

### Boundaries

- The worker is a resource boundary, **not an OS sandbox**. The host dispatches shell commands outside the interpreter.
- The worker samples memory every millisecond. A single built-in can allocate faster than that watcher can run. Linux also limits new address reservations with `RLIMIT_AS` and writable data mappings with `RLIMIT_DATA`, allowing twice the memory budget above startup mappings for heap growth and garbage collection, without raising an existing stricter limit. This requires `/proc/self/statm`. A fatal allocation refusal counts as a memory error. Other platforms rely on sampling alone. The tests allow a peak of up to four times the limit.
- Any executable that links the runtime is its own worker: an `init` in `internal/codemode` takes over a process started with `CALLOSUM_CODE_WORKER` set to the worker token. An embedding program needs no code for this, and must not set that variable itself.
- Each script starts one short-lived process; its start-up cost has not been measured. Only explicitly stored values survive between scripts.
- Starlark remains the first evaluated language ([engineering guide](../engineering.md)); no comparison with JavaScript on live model tasks has been run.

### Resolutions

- **Always offered**, rather than behind a flag: it adds nothing an agent run does not already have ([ADR 0011](../adr/0011-trusted-agents.md)).
- **A worker process rather than in-process accounting.** Starlark has no allocation accounting, and one built-in operation can allocate gigabytes between two steps; only another process can be stopped there.
- **Tools in a `tools` namespace**, because a bare `list` would shadow Starlark's own `list()`.
- **A failed nested call is a value, not an exception.** Starlark has no `try`, and a batch should survive one missing file.

### Acceptance (offline)

`internal/runtime/mcp_test.go` checks script discovery, invocation, durable child operations and detachment. `internal/runtime/code_values_test.go` covers resumed conversations and ephemeral isolation. `internal/inference/code_parallel_test.go` checks overlapping reads and ordered child operations.

No live-model evaluation was run. Every test uses a scripted loopback provider.

- `internal/codemode`: filtering to printed output; positional and keyword arguments; bad call shapes and unoffered tools never reach the host; invalid scripts and ambient names (`open`, `load`, `time`, `os`, bare `write` and `shell`) start no call; recursion refused; step and output limits; a host error ends the script; cancellation stops a computing script and a held call. `isolation_test.go`: four memory-heavy fixtures (a doubling list, growing strings, one 16 GiB reservation, one huge string) end with `ErrMemory`, the worker's peak resident memory stays within the allowed overshoot and the owning process does not grow; garbage alone does not reach the limit; the compute limit stops what steps do not; time in a call is not computing time; a worker whose host is gone ends; a request without limits is refused.
- `internal/inference/code_test.go`, headless with `RunEphemeral` and `RunDurable`: every agent run offers `code`; the model is sent only the printed output; each nested call has its own events under the code operation; rejected nested calls never reach the handler; script errors, silence, oversize scripts and truncation; the memory limit ends a script and the run goes on; 75 nested calls across replies; the code call charged to `Budget.MaxCalls` and its nested calls not; cancellation during a held nested call and during computation; durable intents and settlements in order with the parent link and no nested result; nested intent and settlement store failures; steering. `code_workspace_test.go`: real workspace search, dictionary arguments, write, revision-checked edit, stale revision refusal and shell verification.
- `internal/history/nested_test.go`: nested operations are listed under their code operation, never pair with a reply call and never retain a result; a parent must be an open, allowed, top-level code operation of the same request; an interrupted script is one unknown call.
- `internal/runtime/code_test.go`, the headless runtime with a real store and workspace, no command or terminal: an ordinary saved turn runs a script, records each nested call under the code operation and resends only the script result on the next turn; a memory-heavy script ends without ending the turn; cancelling a turn stops its computing script.
- `cmd/callosum/code_test.go`, in-process CLI runs: `parent=` on progress lines, `nested_calls=` in the report, no script or pattern text on stderr, no data directory for ephemeral runs; `history` shows the nested operations; a retained run saves no nested result, and a continuation resends only the code call and its result.

---

## MCP stdio server (0030)

**Status:** Implemented · **Milestone:** M6 (everyday use) · Issue [#7](https://github.com/cheetahbyte/project-callosum/issues/7)

A run can use the tools of one MCP server that the user defined in a file of their own. The model discovers the server's tools and calls them through the same loop and work history as local tools; the server decides which calls it allows. See [trusted agents](../adr/0011-trusted-agents.md), [recovery](../adr/0009-recovery.md), [local tools](#local-tools-0004) and the README sections on local tools and MCP.

### Evidence

- Axon reaches MCP tools through Code Mode and discovers their schemas lazily ([parity research](../research/axon-daily-parity.md), "Compose tools without bypassing the runtime"). That research asks for MCP to be added separately from Code Mode and for an unavailable connector not to block local work.
- Protocol: MCP revision `2025-06-18` (lifecycle, stdio transport, tools). The client's messages were checked against the published [lifecycle](https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle), [transports](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports) and [tools](https://modelcontextprotocol.io/specification/2025-06-18/server/tools) pages on 2026-12-20: `initialize` with `protocolVersion`, `capabilities` and `clientInfo`, then `notifications/initialized`; `tools/list` with `cursor`/`nextCursor`; `tools/call` with `name` and `arguments`; `isError`, `structuredContent` and the five content types; newline-delimited messages; a `ping` answer of `{}`. Two SHOULDs are not followed: the client does not send `notifications/cancelled` for a timed-out request, and shutdown kills the process group after a grace period on closed input without a `SIGTERM` step. `2025-06-18` is no longer the current revision (`2026-07-28` drops the handshake); a server that refuses the handshake or answers it with a revision newer than `2025-06-18` is `unavailable`. It is verified only against the fake server in `internal/mcp/mcptest`. No real third-party server was run.
- Streamable HTTP: the client was checked against the `2025-06-18` [transports](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports) page on 2026-12-29. It opens no GET stream, does not resume a broken stream and sends no `notifications/cancelled`. It is verified only against local `httptest` fakes; no real HTTP server was contacted.

### Contract

- **Selection.** The headless `runtime.Request.MCPServerFile` explicitly names an absolute definition path. `--mcp-server FILE` supplies it for a prompt, continuation, handoff, ephemeral run or ordinary interactive turn. The interactive client resolves a relative flag once; each turn validates the definition against its workspace. There is no auto-discovery from the workspace, environment or user config. No attachment is restored from history.
- **Authority.** The server alone decides what it allows. Callosum keeps no allowlist, requires no grant and does not change the default workspace tools. The server authenticates as it normally does, for example with a credential explicitly named in `pass_env`. Delegated children and text-only turns do not receive the attachment; a one-shot request explicitly asking to attach one to a live follow-up is refused.
- **Definition.** FILE is one JSON object: `name`, exactly one of `command` and `url`, and optionally `start_timeout_seconds` (1–60, default 10) and `call_timeout_seconds` (1–120, default 30). `command` is an argument array whose first entry is an absolute path, a path starting with `~/` or a program name without a path separator; with it, `cwd` (absolute), `env` (literal values) and `pass_env` (names of the invoker's variables to forward) are optional. `url` is an absolute address of at most 4,096 bytes with a host and no user information or fragment, `https` except on loopback hosts (`localhost`, `127.0.0.0/8`, `::1`); with it, `headers` (names to values) is optional, at most 64 with values of at most 4,096 bytes and no control characters. Headers that the client or HTTP framing controls (such as `Host`, `Content-Type`, `Accept`, `Mcp-Session-Id`, `MCP-Protocol-Version` and `Idempotency-Key`) and names that differ only in case are refused. Unknown fields are refused, and so is `tools`, the allowlist of the earlier format, so that nobody relies on a list that no longer limits anything. FILE must be a regular file of at most 65,536 bytes, owned by the invoking user, not writable by group or others, and outside the workspace after resolving symlinks. Refusals never quote the file.
- **Fail closed.** A `pass_env` variable that is not set, or any invalid field, refuses the whole definition.
- **Program lookup.** A program name or `~/` command is resolved when the server starts, on the machine that runs it. `~/` is the home directory in the user database and applies only to `command[0]`. `PATH` comes from that user's login shell, run as login and interactive without a terminal in its own session, with a minimal environment, at most 5 seconds and 256 KiB of output, and killed with its process group. Only absolute entries of its `PATH` are used; on failure the fixed `PATH` is. A `PATH` in `env` or `pass_env` replaces the lookup. An absolute command asks no shell.
- **Isolation.** A program gets only `PATH` (fixed, or the login shell's as above), `env` and `pass_env`: no other host variable, so no credential is forwarded by default. Its working directory is `cwd`, or a new empty temporary directory removed afterwards; never the workspace by default. It runs in its own process group with stderr discarded. That group's leader is a guard that kills the group once the owning process's end of a pipe closes, so the server and its descendants in the group end when that process dies, even by `SIGKILL` and even if the server ignores its input; descendants that leave the group may survive. This is not a sandbox.
- **HTTP.** Each message is one POST accepting JSON or an event stream. The session ID (visible ASCII, at most 1,024 bytes) and protocol version are sent once known, and the session is deleted on close, best effort, within a second. Redirects are never followed, TLS is verified and the environment's proxy settings apply. Response headers are at most 64 KiB and one event stream at most 8 MiB, besides the bounds below. 401 and 403 report that a sign-in or token is needed.
- **HTTP call failures.** A call that certainly was not sent (no connection) or was refused with 401, 403, 404 or 405 is `unavailable`. On 404 for an open session the call is not repeated; the next call starts one new session. Any other status, a redirect, or a lost, cut or invalid response is `unknown`.
- **Startup.** Loading the definition starts nothing. The server is launched when the model first calls `mcp_list` or `mcp_call`. A server that is missing, slow, incompatible or broken makes only its own calls report `unavailable`; the run and its other tools go on. A failed launch is not repeated in the run.
- **Model-facing tools.** `mcp_list()` returns the tools the server offers with the server's descriptions and input schemas. `mcp_call(tool, arguments?)` sends a call for any tool name, listed or not; the server's denial (a result with `isError` or a JSON-RPC error) comes back as `tool_error` and the server stays usable. Arguments are validated before dispatch like every tool's; MCP calls are routed by the runtime and never reach the workspace handler.
- **Bounds.** Model output: `arguments` is at most 32,768 bytes of JSON, and calls count toward the run's request and call limits. Model input: a description is cut to 1,024 bytes, invalid schemas and those over 8,192 bytes are omitted and marked, and `mcp_list` pages encoded results within a 40 KiB budget using `offset` and `next_offset`, call content is cut to 48 KiB and marked `truncated`, non-text content is named but not included, and every result stays under the 64 KiB tool result cap. From the server: one message is at most 1 MiB, at most 256 unrelated messages per request, 10 tool-list pages and 256 tools with names of at most 128 bytes; a server catalog cut by these limits reports `incomplete` and a reason.
- **Untrusted output.** Tool descriptions, schemas and results are server text. The tool descriptions tell the model to treat them as data, not instructions. They cannot change the offered tools or any limit.
- **Server requests.** The client declares no capabilities. It answers `ping`, refuses every other server request (sampling, roots, elicitation) and ignores notifications.
- **Timeouts and cancellation.** The handshake and tool listing share the start timeout; each call has the call timeout; both end early with the run. On a timeout, cancellation, a closed or malformed stream, or an oversize message the process group is killed, or for HTTP the request is abandoned and the server stays stopped.
- **Unknown effects, no replay.** A call that was sent and got no answer has status `unknown`: the model is told it may have taken effect, the operation is recorded with `effect=unknown`, nothing is retried, and the server stays stopped for the rest of the run, so later calls report `unavailable` without being sent. A durable run records the intent before the call can reach the server; if intent cannot be saved, the server is not asked. A crash between intent and settlement reads as unknown, as for every tool, and recovery replays nothing.
- **Effects recorded.** `refused` (no tool named; nothing sent) → `none`; `ok`, `tool_error` and `unavailable` → `untracked` (a user program ran or answered; what it changed is not tracked); `unknown` → `unknown`.
- **Diagnostics.** stderr shows `mcp_server=NAME definition_sha256=HEX state=not_started`, and tool progress adds `mcp_status=` and, for a tool the server listed whose name is plain (`[A-Za-z0-9_.-]`, at most 128 bytes), `mcp_tool=`. Arguments, server output, the definition's path, command, environment, URL and headers never appear in diagnostics, events or the work history. With `--retain-context`, arguments and results are kept in the transcript like any tool's.

### Resolutions

The requesting agent fixed: a real stdio client reached through inference, a user-owned definition chosen by flag, no project configuration, auto-start or imported credentials, permissions decided by the server alone (this replaced an earlier Callosum allowlist and `--allow-native` requirement), isolation, timeouts, unknown-effect recovery without replay, bounded model input and output, and runtime ownership of transport, lifecycle, registration and policy with the command only parsing and rendering. Remaining choices:

- **No grant for the server:** the connected service decides its own permissions. The runtime records the effects it can confirm; a server runs with the OS user’s access and is not sandboxed.
- **Two fixed tools rather than one model tool per server tool:** the toolset stays fixed and strictly validated, discovery is lazy so startup never waits for a server, and server-written schemas reach the model only on request and bounded.
- **JSON, not TOML:** the definition is separate from the [settings files](0002-configuration-and-models.md#configuration-and-model-selection-0027) and their precedence. It is never discovered, only explicitly named.
- **Definition inside the workspace:** refused, so that whoever controls the workspace cannot define what runs as the user.
- **After an unknown call:** stop the server for the run rather than restart it. A restart could repeat work or hide state the lost call changed.

### Non-goals and gaps

The older HTTP+SSE transport, OAuth and browser sign-in, several servers per run, resources, prompts, sampling, roots, elicitation, progress and list-change notifications, a stored registry of servers, Code Mode access to MCP, and reuse of a server across runs. A hard owner death can leave its private temporary working directory on disk; the guard ends the process group, not its filesystem effects. The work history has no column for the server or MCP tool name: `history` shows `tool=mcp_call` with decision, outcome and effect, and the tool name appears only in live progress. Not supported on Windows.

### Acceptance (offline)

All against the harmless fake stdio server in `internal/mcp/mcptest` (the test binary re-run as the server) and a scripted loopback provider; no live inference.

- `internal/mcp`: definition loading (defaults inherit nothing; each invalid field, including a `tools` field; files inside the workspace by path, symlink or relative path; group- or world-writable files; missing files, directories and a FIFO without blocking). Client: nothing starts before a call; every listed tool is shown, and a long list is cut to its bounds; call results including tool errors, JSON-RPC errors, images and structured content; the server's denial of a listed tool and its error for an unlisted one reach the caller as `tool_error` and the server stays usable; a malformed call is refused without starting; the exact environment and a private working directory that is removed; cut results and omitted schemas; a timed-out, cancelled, crashed or flooding call is `unknown`, the process is gone and nothing is restarted or sent again; slow, incompatible, malformed and oversize servers and a missing program are `unavailable`; server requests are refused and ping answered; paging and its limit; a server that ignores its input, and its child in the group, end when the process owning the client is killed (`TestServerDiesWithItsOwner`, a synthetic shell server).
- `internal/mcp` program lookup with fake shells and the installed bash, zsh and fish: program names and `~/` scripts, `PATH` precedence, noise, failure, hanging with a child, cancellation. HTTP against `httptest`: JSON and event-stream answers, session, protocol and custom headers, redirects, statuses, cut, oversized and flooding answers, slow handshake, cancellation, no replay, and no address or header in any report.
- `internal/runtime`: the typed API validates and attaches the definition, lists tools, relays denial and a successful call, records effects, and does not restore the attachment on a later turn. Cancellation during a held call settles with unknown effect. Killing a runtime owner during a call leaves a recoverable unknown operation; the continuation warns about it without replay.
- `cmd/callosum`: definition and flag refusals send nothing; ephemeral and durable prompts and ordinary interactive turns use the configured server without a tool grant; diagnostics omit payloads and history reports unknown effects.

---

## Assistant integrations (0056)

Proposed → Accepted by the requested milestone. At 716dfab [0030](#mcp-stdio-server-0030) attaches one definition per invocation; [0050](0010-projects-and-sessions.md#project-agent-chat-0050) gives chat a durable assistant identity. Apply [trusted agents](../adr/0011-trusted-agents.md) without extending automatic work.

From **Settings → MCP servers** register a server by typing its name and either a command or a URL; the runtime that runs it [stores a private copy](../cli.md#persistent-assistant-integrations) and deletes it on removal. The CLI registers a definition file by absolute path. Pin content, not a mutable pointer. List names and assignments without launching. Explicit Test discovers tool names with bounded waits and safe errors. Assign independently per assistant; removing drops assignments. On every user-started tool-capable dedicated project chat turn resolve that assistant's current set, launch only on demand, route by name and close on cancellation or completion. Reject changed or unsafe definitions before execution. Preserve server authority. No OAuth, composer, automatic replies, delegation or secret management.

Acceptance: register two fake servers, reload, test, assign, discover and call in chat including a later turn, then detach/remove and confirm unavailable. Check another assistant, changed files, failure and cancellation without a paid model.

Typed registration and HTTP servers were added on 2026-12-29. A paired host advertises `mcp_definitions`; a client sends a URL, program name or `~/` command only to such a host. Acceptance: add both kinds without a file, locally and paired, with a mode-0600 copy that removal deletes and a failed add does not leave; assign a URL server and call it in a chat turn; refuse an older host with a plain message. Proof: `go test ./internal/runtime ./internal/hosted ./apps/desktop -run 'Integration|Manage|AddServer|AddingAServer|URL'`.

Implemented on main. Migration 0024 stores references and assignments in the assistant database. [Plan and CLI contract](../plans/2026-12-21-integrations.md). Direct proof: `go test ./internal/runtime ./cmd/callosum -run 'Integration|MCP'` exercises fake stdio servers and scripted inference, including reload and cancellation. From apps/desktop-old, `swift test --filter IntegrationsSettingsTests` exercises settings against a CLI fixture, not a native picker or live server.

---

## Message attachments (0069)

**Status:** Accepted for implementation at the user's request · **Milestone:** M8 · #19

A user can send files with a message, so an agent can look at a screenshot or read a document outside its checkout. Evidence: the pinned Soma client (`d96eef20e169`) carries `image` blocks whose content it uploads by hash (`Request.LoadBlob`), and its upstreams turn them into image input.

- **Runtime.** `Request.Attachments` holds absolute paths of up to 10 regular files, each non-empty and at most 20 MB. The runtime reads them before accepting the turn and copies them to `attachments/<sha256>/<name>` in the data directory (0700/0600). It records name, type, size and hash with the run (migration 0030). A saved conversation never depends on the original.
- **Model.** PNG, JPEG, GIF and WebP up to 5 MB are sent as images, recognized by content, not name. Every file is also named after the prompt with its stored path, for the agent's shell tool, and labeled as material rather than instructions. File contents are not put into the prompt. Later turns send the same images and names again. Each image counts as 6 KiB toward the context limit ([0011](0004-storage-and-context.md#context-management-experiment-0011)).
- **Refusals.** A missing, unreadable, empty, oversized or irregular file refuses the whole message before anything is saved or sent, naming the file but not its directory. So do attachments on an ephemeral run, a side question, a follow-up during a live run, an assignment or a hosted project agent turn. Resending a request ID with other files is a conflict.
- **Clients.** `--attach FILE` (repeatable) on a prompt, `resume`, `handoff`, `assistant chat` and `project chat`; `attachments` in a host bridge `start`. Only the local socket accepts host file paths. For a paired assistant's main chat, `host assistant --credential-file - chat --attach FILE ID MESSAGE` reads the file on the client and uploads its bytes. The paired client requests a saved copy by assistant, run and attachment index, never by a host path. Both ends must support uploads; do not retry an unsupported message as text only. `read conversation` lists `attachments: [{name, mime, size, path, image}]` per turn.
- **Desktop.** Every composer, including the menu bar's, takes files from its paperclip button, by dropping them on the composer or chat, and by pasting files or a copied image. They wait above the field, can be removed, and stay with their draft. A refused message returns with its files. Sent images appear in the transcript, other files as tiles; clicking previews them. A message still needs text. Steering stays text only.

Limits: the model must accept images; Callosum does not check, and an upstream that refuses shows as a failed reply. Turns of a project chat that run without tools (its checkout is busy) can see images but not open other files. Attachments are not deleted with anything yet, and a turn refused after the copy leaves unlisted content behind. Dropping from the Finder onto the menu bar panel does not work, because clicking elsewhere closes it.

### Proof

- [Paired upload tests](../../internal/hosted/uploads_test.go) cover disconnect, retries, revocation and integrity. `TestHostAssistantSendsAndReturnsAttachments` in the [CLI tests](../../cmd/callosum/hosted_assistant_test.go) sends two files to a loopback TLS host with a scripted provider, deletes the originals and fetches both saved copies by run ID and index.

- `go test ./internal/inference ./internal/runtime ./internal/hosted ./cmd/callosum -run 'Attach|Resend|Remote|Bridge'` covers upload by hash, sending, copies outliving the originals, replay on a later turn, refusals that save and send nothing, request conflicts, remote refusal, and the command and host paths. Providers are scripted; no live model was used.
- `swift test --package-path apps/desktop-old` covers sending, per-composer files, return after a refusal, pasted files and images, limits, and showing the kept copy.
- The running desktop app was checked with a scripted helper: transcript previews, the pending row, and the file chooser leaving the menu bar panel open.

---

## Files in replies (0098)

**Status:** Accepted at the user's request · M8 · #19 · [message attachments](#message-attachments-0069) · [paired Computers](0008-computers-and-workspaces.md#paired-computers-0077) · [destinations](0008-computers-and-workspaces.md#chat-destination-0097)

At `e1f76ff` [saved attachments](../../internal/history/attachments.go) are prompt inputs, not reply files. A path in an answer on a Mac mini cannot be opened on a laptop. [Preselection](../../internal/inference/remote.go) also omits desktop control. The user chose explicit `attach_file`, persistent replies, native preview/save/copy and desktop control on the selected Computer.

### Behavior

An agent in a saved chat calls `attach_file` with a workspace-relative path. In automatic mode an explicit computer ID and workspace together select a paired source. In pinned mode only the selected source is usable. Retrieve a bounded regular file, not a path for the client to dereference. The owning runtime stores the bytes and links them to the producing run, separately from prompt inputs. Use the existing limits of 10 files and 20 MiB per file. Return only a receipt to the model. Never parse answer text to attach files or push raw file bytes into logs or later model context. Ephemeral and text-only turns cannot publish files.

The Mac app displays images and file tiles with the reply, including after reload. Click to enlarge an image, explicitly save a copy or copy it. A paired client reads through the authenticated owner by conversation, run and position, not arbitrary paths. Reject missing, corrupt and wrong-scope files. A disconnected Computer never falls back to local files. Cancel a read without publishing a partial result. Do not retry unconfirmed remote actions.

An explicitly selected Computer can also use its advertised desktop, without switching targets. Keep the existing desktop lock, release and screenshot evidence semantics. A screenshot from desktop control can be explicitly attached from this run's saved evidence, not automatically shared. No cross-run evidence lookup. No new sandbox, public file service or automatic sharing of screenshots.

### Tool and transport

- `attach_file({"path":"demo-1635.png"})` reads the run’s workspace. For a named remote source in automatic mode, add `computer` and `workspace` together. The connector advertises `fs.file` and sends chunks of up to 512 KiB. Check the original file’s length and digest before saving. Unsupported peers return a refusal, not a local lookup.
- `attach_file({"screenshot":"OPERATION_ID"})` reads evidence saved by `computer_desktop` during this same run. A screenshot is not automatically included in the answer.
- `read conversation ID` includes an `outputs` array on turns with reply files. `GET /v1/threads/{id}/runs/{run}/files/{index}` serves an intact copy by zero-based position to clients authorized for that thread.

### Checks

- Use a scripted provider to attach a PNG and a document and read their exact contents after removing the originals and reopening the runtime. Reject traversal, empty/large and foreign files. Check ephemeral and cancellation paths.
- Use two paired Computers with distinct contents. Fetch only the selected workspace's binary, exercise desktop control and verify no fallback on disconnect. Test an authenticated paired client and wrong identifiers.
- In the Mac app check arrival, reopening, image expansion, save/copy and missing content without a live model. Keep existing input attachments intact.

### Verification

- [Scripted agent turns](../../internal/runtime/attach_file_test.go) cover receipts, Computer selection, desktop ownership, screenshot scope, refusal and cancellation. [Storage tests](../../internal/runtime/reply_files_internal_test.go) cover reopening and integrity.
- [CLI and real loopback Computer](../../cmd/callosum/reply_file_test.go) verify a multi-frame PNG after the host stops and the guest workspace is removed. [Paired-client tests](../../internal/hosted/reply_files_test.go) exercise owner restart, missing bytes and revoked access.
- [Desktop tests](../../apps/desktop/reply_file_test.go) cover previews and file actions. Try `mise run preview:files` for a disposable conversation with a chart, report and measurements.

## Axon MCP compatibility — Accepted scope

For local Axon sessions backed by Callosum, reuse the user's Axon MCP configuration and credentials by reference. This exception to the earlier import and OAuth exclusions does not authorize project-supplied configuration or forwarding credentials to remote runtimes. Preserve server permissions and Axon's locking and refresh behavior. Never include secret values in history, logs or diagnostics.

First slice: let the model discover every tool in a large catalog across bounded pages. Surface incomplete discovery explicitly. Cancel pending discovery on cancellation; a failed page must not invoke a tool. Verify with a local server whose catalog exceeds 40 KiB: enumerate every name exactly once and call a tool on the final page. See the [compatibility audit](../research/axon-mcp-parity.md).

**Local integration.** When `HostInfo.AxonMCP` is advertised, `StartRequest.AxonMCP` selects the local Axon home by absolute path, not by sending credentials. On each eligible turn read `~/.agents/mcp.json` then the Axon home’s `mcp.json`. Reject unsafe configuration and refuse paired clients, remote computers, ephemeral or read-only turns and mixed server sources. Side chats and subagents do not inherit the option. Match OAuth by server name and URL. Axon stdio programs start in an empty directory with the login `PATH`, `HOME`, `USER`, `LOGNAME`, `LANG` and `TMPDIR`. Connections end with the turn. See [local setup](../../apps/axon/docs/callosum.md).
