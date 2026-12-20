# 0004 — Local tools

**Status:** Proposed · **Milestone:** M1

An Execution can inspect a failing test, edit its source, and rerun it in a disposable local Workspace. No daemon or container is required. See the [roadmap](../roadmap.md), [research](../research/local-tools.md), and [trusted agents](../adr/0011-trusted-agents.md).

## Dispatch

The owning Runtime binds the Run to its Computer and Workspace. A fixed in-process registry associates each model-facing Tool name and argument schema with a Capability handler. Every agent run is offered all of them, with no flag, grant or Approval; [ADR 0011](../adr/0011-trusted-agents.md) superseded the per-run grants and denials of [ADR 0010](../adr/0010-authority.md). Dispatch resolves the Tool against the request's offered set, validates arguments and binds the actual resources, then allows or rejects the call. Model output cannot change the offered set. Recheck cancellation just before acting, including after a queue wait.

- **Filesystem:** `list` (paged directory entries), `read` (paged UTF-8 text), `find` (paged paths by glob or substring), `grep` (paged matching lines by RE2 pattern), `write` (create or replace text), and `edit` (one exact, unique replacement). Paths are relative to the Workspace root; an absolute path or one that leaves the root is rejected as an invalid argument. `find` and `grep` run in-process, without an installed binary. They report symlinks without following them, skip version-control and dependency directories (`.git`, `node_modules` and similar) below the start, ignore binary files, skip files over 4 MiB, and stop at a 10-second deadline, 50,000 entries or 64 MiB read; the result then names the budget as `incomplete`, and progress marks the operation truncated. They do not honor `.gitignore`. Enforce containment during access, not by a string prefix check; reject escapes, including through symlinks. Replacements require the observed file revision; creates require absence. Refuse stale revisions or ambiguous edits without modifying the file. Report changed paths for successful mutations.
- **Shell:** `shell(command, cwd?, timeout_seconds?)` runs a foreground command with a finite default timeout and a Runtime-enforced maximum, closed stdin, and a Runtime-selected environment that does not automatically inherit host secrets. The cwd defaults to the Workspace root. Shell executes **as the OS user** in every agent run. Commands can reach anything the OS user can, regardless of cwd, file-tool path rules, or worktree. This is **not a sandbox**: the operating system and connected services enforce access.

Serialize calls within an Execution for M1. Across Runs, admit one Callosum writer per Workspace at a time: an agent run holds an exclusive lock on the workspace directory, so a second concurrent agent run there, durable or ephemeral, is refused before anything is recorded or sent. The runtime returns `ErrWorkspaceBusy`; the CLI says another Callosum agent run is using this directory and exits 1. Once the run ends, the refused request ID starts its run normally. Resending the request ID of the run that holds the workspace gets the duplicate refusal naming that run, not the busy refusal. `ask`, follow-ups and `steer` are not agent runs and are not refused. Delegated children share their root's workspace handle. `write` and `edit` still check revisions. This does not lock out external writers or contain native commands.

## Acceptance and failure cases

Use scripted model responses, temporary Workspaces, and real local subprocesses:

- List, read, search, create and edit in the bound Workspace; page or explicitly truncate bounded results. Unknown tools, invalid arguments (including absolute and escaping paths), missing files and revision conflicts return actionable failures without unintended effects. A second agent run in the same Workspace is refused before anything is sent; a delegated child works in its root's Workspace without being refused.
- A run started without any flag offers shell and launches it without a prompt. Report launch, bounded stdout/stderr with truncation markers, and final exit status. Distinguish launch failure, nonzero exit, timeout and cancellation. After accepted cancellation start no new actions; signal the process group and reap the shell. A failed or stopped command may have changed state; do not promise rollback or that every descendant stopped.
- Correlate calls, progress, duration and known outcomes with the Run (see [observability](0003-observability.md)). For durable mutations and shell, record intent before dispatch and outcome afterward. If intent cannot be saved, do not act; if settlement is lost, report unknown effects and do not replay automatically. Keep raw payloads and secrets out of diagnostics; ephemeral Runs retain no Callosum history.

Proof of the workspace lock: [through the runtime directly](../../internal/runtime/workspace_test.go) and [from the CLI](../../cmd/callosum/ask_test.go) (`TestSecondAgentRunInDirectoryIsRefused`).
- If the owner dies, its shell process group is terminated by the guard. Processes that leave the group may survive.

## Non-goals

OS sandboxing, remote Computers, background jobs or PTYs (long foreground checks: [0026](0026-run-budgets-and-long-checks.md)), comprehensive shell change tracking, Code Mode implementation, dynamic plugins, and Axon/Crumble compatibility.
