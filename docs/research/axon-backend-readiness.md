# Callosum as Axon's terminal backend: readiness

**Verdict:** ready for a limited prototype (start, stream, steer, cancel, answer, reconnect, list). Not ready to replace Axon's own backend. The main blockers are missing tool content in history, no queue in the SDK, little subagent control and one writer per checkout.

Compared on 2027-01-01 from source: Callosum `593ec0f` (no tracked Go changes) and Axon `0a014c1`. `C:` and `A:` paths are relative to each repository. Fresh tests passed for `client`, `internal/{hosted,inference,codemode,localtools,delegation,jobs,mcp}` and selected `internal/runtime` workflows (including steering, follow-ups, handoff and delegation). No live inference, race suite or end-to-end Axon adapter was tested. "SDK" means the public [`client`](../../client) package, not the internal HTTP routes.

## What already fits

- **Seam:** Axon's terminal needs history, notifications, state, prompt and abort; everything else is an optional capability (`A:cmd/axon/terminal_session.go:50-150`). An adapter can leave features out without faking them.
- **SDK:** start or launch a host, start and continue turns, follow, track, steer, cancel, answer, list and read conversations, list models (`C:client/client.go`, `launch.go`, `tools.go`, `questions.go`, `history.go`, `models.go`).
- **Recovery:** starts and steers carry request IDs. `Track` resumes from a cursor or snapshot and pages tool state back in (`C:client/tools.go:61-121`).
- **Packaging:** in this module, the SDK depends only on its `wire` and `transport` packages (`go list -deps ./client`). Axon's dependency rule still requires a decision before importing it (`A:AGENTS.md`).

## Gaps

| Area | Runtime | SDK | Axon at `0a014c1` |
| --- | --- | --- | --- |
| Tool results | Results go to the model and are stored for later only with `Retain` (`C:internal/history/work.go:497`) | Tool events are metadata. Live activity has redacted, possibly truncated previews of command, path and output (`C:internal/hosted/wire/wire.go:244-275`). No saved-result call | Start and end events carry the call and result (`A:internal/rpc/wire.go:398-412`); saved results can be reopened (`A:cmd/axon/terminal_session.go:110-113`) |
| History | Saved turns with prompt, answer, steering and activity counts | `Conversation` returns the whole transcript, unpaged, and replies are read only up to 16 MiB (`C:internal/hosted/transport/client.go:25`, `:187`). It omits attachments, context use and subagents that the host view has (`C:client/history.go:25-43`, `C:internal/runtime/clientread.go:29-61`) | Backward pages of messages, calls and results (`A:cmd/axon/interactive_history.go:198-206`) |
| Steering | Durable; calls not yet started are held back (`C:internal/inference/tools.go:881`) | `Steer`: text only, 16 KiB (`C:internal/hosted/wire/wire.go:62-71`) | Queued input can carry images (`A:internal/core/event.go:71-90`) |
| Next-turn queue | Enqueue, edit, discard and release exist, and the host dispatches (`C:internal/runtime/queue.go:61-176`) | No HTTP route or SDK call. A start on a busy conversation is refused by default (`C:internal/hosted/run.go:74-76`) | Alt+Enter queues; queued input can be taken back (`A:cmd/axon/interactive_queue.go:25-35`) |
| Subagents | 4 active, 8 admitted per tree, depth 2, 8 KiB brief (`C:internal/delegation/delegation.go:22-27`) | Child lifecycle and tool metadata arrive as diagnostics; child text is dropped (`C:internal/runtime/tree.go:208-218`). Settled child runs read as unknown (`C:internal/hosted/saved.go:58-59`). No child list or stop | 8 running by default (`A:internal/subagent/manager.go:107-109`); named types, resume, steer, stop and questions to the parent (`A:internal/subagent/tools.go`) |
| Background commands | Jobs exist over HTTP, take an argv and need the workspace free (`C:internal/hosted/jobs.go`). The model has no job tool | None | `bash` can background; tasks can be listed, stopped and read (`A:cmd/axon/terminal_session.go:139-144`) |
| Context | Masks old results and offers recall (`C:internal/inference/masking.go`); handoff to a new conversation | Limit, retention and handoff on start; masking diagnostics. No compact or context breakdown | Compact, context and handoff controls (`A:cmd/axon/terminal_session.go:90-103`) |

## Tool surface

- **Callosum agent tools:** `list`, `read`, `find`, `grep`, `code`, `write`, `edit`, `shell`, plus delegation, recall and others when enabled (`C:internal/inference/tools.go:230-252`).
- **Missing for the model:** I found no web search, page fetch, image viewing or directory change tool. Images can be attached to a prompt as file paths. Axon registers `web_search`, `fetch_content` and `image`, and has `change_directory` (`A:internal/tools/web/web.go`, `A:internal/tools/files/image.go`, `A:internal/tools/cwd/cwd.go`).
- **Shell:** foreground only, 30 s by default and 30 min at most, with a fixed `PATH` and five inherited variables (`C:internal/localtools/shell.go:20-40`). Project toolchains that rely on a custom `PATH` may not be found.
- **Code mode:** now much closer than older notes say. It has write, edit, shell, attached MCP, discovery, stored values and `parallel` (`C:internal/inference/tools.go:217-230`). Only workspace reads overlap, four at a time (`C:internal/inference/code_parallel.go:10-40`); Axon allows 16 concurrent calls (`A:internal/codemode/run.go:23`). The APIs differ, so scripts are not guaranteed to port.
- **MCP:** an ordinary SDK start takes one definition file per turn (`C:internal/runtime/mcp.go:40-50`). There is no SDK status or reconnect call; Axon has both controls (`A:cmd/axon/terminal_session.go:146-150`).
- **Children:** delegated runs get workspace tools but are not passed the parent's project guidance, skills or MCP (`C:internal/runtime/tree.go:187-200`).
- **Modes:** `StartRequest` has no read-only option (`C:internal/hosted/wire/wire.go:12-50`). Model and effort are set per turn.

## Other behavior to design for

- **One writer per checkout:** a tool run holds an exclusive workspace lock, so a second agent run or job in that checkout is refused (`C:internal/localtools/localtools.go:51-56`, `C:internal/hosted/run.go:57`). Parallel sessions need worktrees.
- **Retention is opt-in:** without `Retain`, later turns get a summary of earlier tool work rather than its full results (`C:internal/inference/conversation.go:254-268`).
- **Questions:** opt-in per start, two to six options, one answer (`C:internal/runtime/questions.go:146-176`). Axon also supports multi-select, steps and going back (`A:internal/terminalapi/notification.go:43-55`).
- **No reasoning stream:** the public event kinds have no thinking event (`C:internal/hosted/wire/wire.go:137-149`).
- **Restart:** saved runs are readable, but interrupted work is not resumed ([Go client](../go-client.md)).

## Offline footprint

One reading each on darwin/arm64, Go 1.27.5, `-trimpath`, empty home and no model connection. These are indicative, not a benchmark.

| | Binary | Idle RSS | CPU time |
| --- | --- | --- | --- |
| `callosum host serve` | 31.3 MB | 26.5 MB | 0.11 s total; 0.03 s over the last 20 s |
| `axon rpc`, before `hello` | 19.2 MB | 12.0 MB | 0.02 s total |

The Axon process had not opened a session, so the memory figures are not like for like. A Callosum-backed Axon would also run both processes.

- The host starts without a model connection and created a 774 KB history database.
- **The host is not silent when idle:** it polls the queue every 250 ms (`C:internal/runtime/queue.go:18`), its binary every 3 s (`C:cmd/callosum/runtime_update.go:104`) and workspace cleanup every minute (`C:internal/runtime/workspace_sweep.go:22`). `AwaitQuestion` polls every 100 ms while waiting (`C:client/questions.go:12`). Axon forbids idle polling in its own process (`A:AGENTS.md`).
- **The SDK needs a running host,** even to read saved history.

## Suggested order

1. Prototype an adapter for the required session methods plus questions, and hide unsupported capabilities.
2. Add paged history with tool calls and results to the SDK, with an explicit decision on privacy and retention.
3. Expose the existing queue through HTTP and the SDK.
4. Add child list, read, steer and stop; then jobs and context use.
5. Decide on web and image tools, shell environment, the writer lock and idle polling before making it the default.
