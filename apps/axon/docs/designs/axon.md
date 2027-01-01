# Axon TUI

Describes Axon TUI as built. Change it in the same commit as the behavior. The [user documentation](../../README.md#documentation) describes behavior in detail; this page records boundaries, invariants and decisions.

## Goal

A long-lived terminal pane that shows Callosum conversations without polling while idle and without keeping the full presentation in memory. Axon is not a sandbox and decides no permissions.

## Boundary

- Callosum owns execution, tools, permissions, recovery, model access and saved conversations. Axon reaches it only through the public Go SDK, `github.com/cheetahbyte/project-callosum/client`.
- Axon owns rendering, input, drafts, follow-ups not yet sent, display settings, MCP configuration and sign-in, and the `search` and `fetch` commands.
- There is no fallback engine. A failure to find, start or join the host ends the program with an explanation.
- Leaving only detaches. Cancelling a run is an explicit request.
- Native session logs are neither read nor written. An unknown ID is an error, never a guess.

## Structure

`runTerminal` opens a session and runs one event loop for input, notifications and painting. The controller consumes the `terminalSession` interface. `callosumSession` is its only production implementation. Optional controls are separate interfaces: a command whose interface the session lacks says it is not supported. That is why code for panels such as `/tasks` and `/btw` exists without being reachable in a Callosum session.

Switching sessions opens the next one before releasing the current one. A failed switch keeps the current session.

A start or correction whose acceptance is unknown is sent once more with the same request ID. If it is still unknown, the same text repeats that request, so the host can't run it twice.

| Path | Ownership |
|---|---|
| `cmd/axon` | Command line, event loop, Callosum session and transcript presentation. |
| `internal/tui`, `internal/highlight`, `internal/mermaid` | Screen, editor, panels and rendering. |
| `internal/attach` | Image files and the clipboard. |
| `internal/terminalapi` | Snapshots, events and results shared by the session and the interface. |
| `internal/config`, `internal/prompt` | Settings; skill discovery and Git information. |
| `internal/mcp` | MCP configuration and sign-in. |
| `internal/tools/web` | Web search and fetch. |

## Invariants

- **Idle is silent.** Goroutines block on a channel or a read. No idle ticker, sleep loop or polling read. Tickers live only while a run or delegated run is active.
- **Bounded transcript.** The ring and loaded pages share 5,000 rendered lines and 4 MiB. Finished output keeps no source text and no per-message object. History is rendered again only when loaded.
- **One render, two views.** Each line is marked as quiet, detailed or both. Ctrl+O changes which lines are drawn and renders nothing again.
- **One owner.** Only the event loop changes interface state. Background work hands results back to it, and stale results are dropped.
- **Cheap frames.** A frame touches the visible rows and the prompt area, after an event, key or resize.
- **Untrusted output.** Control characters from models and tools are made visible. Only links that the renderer wrote are clickable, and only `http`, `https` and `mailto` open. Mermaid runs in a subprocess with a one-second deadline.
- **Private tokens.** The Program Resume Protocol token is removed from the environment at startup, so child processes can't read it.

## Testing

Test observable behavior against a fake session or a local test host. Use a temporary `AXON_HOME` and reach nothing beyond localhost. Run `./scripts/check.sh` before committing. There is no measurement of startup time or memory at present: the earlier budget scripts drove the native engine.

## Decisions

- 2026-11-13 — Use fullscreen output over bounded rendered rows, for cheap event-driven frames.
- 2026-11-20 — Make rendered fetch an explicit Kitesurf choice, keeping direct fetch the default and avoiding a local browser.
- 2026-11-26 — Page saved history to keep the first paint independent of its length.
- 2026-11-26 — Use `mermaid-ascii` in a bounded helper instead of owning diagram layout.
- 2026-12-10 — Keep the hand-written MCP client: the official SDK added 2.6 MB and eight modules.
- 2026-12-12 — Make the transcript quiet by default, with Ctrl+O for every call.
- 2027-01-01 — Remove the native engine and run every session on Callosum, so execution and recovery have one owner. Workflows that need the native engine stay with a legacy binary. See the [accepted cutover](../../../../docs/specs/0005-terminal.md#axon-cutover--accepted).
