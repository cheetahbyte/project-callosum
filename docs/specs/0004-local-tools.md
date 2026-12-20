# 0004 — Local tools

**Status:** Proposed · **Milestone:** M1

An Execution can inspect a failing test, edit its source, and rerun it in a disposable local Workspace. No daemon or container is required. See the [roadmap](../roadmap.md), [research](../research/local-tools.md), and [authority](../adr/0010-authority.md).

## Dispatch and authority

The owning Runtime binds the Run to its Computer and Workspace. A fixed in-process registry associates each model-facing Tool name and argument schema with a Capability handler. Dispatch resolves the Tool against the request's offered set, validates arguments, and binds the actual resources before deciding allow, request Approval, or deny. Discovery and model output grant nothing. Recheck live Authority and cancellation just before acting, including after a queue wait or Approval; changed action or resources require a fresh decision. No Approval channel means no dispatch without an existing valid grant.

- **Filesystem:** `list` (paged directory entries), `read` (paged UTF-8 text), `find` (paged paths by glob or substring), `grep` (paged matching lines by RE2 pattern), `write` (create or replace text), and `edit` (one exact, unique replacement). Paths are relative to the Workspace root. `find` and `grep` belong to read authority and run in-process, without an installed binary. They report symlinks without following them, skip version-control and dependency directories (`.git`, `node_modules` and similar) below the start, ignore binary files, skip files over 4 MiB, and stop at a 10-second deadline, 50,000 entries or 64 MiB read; the result then names the budget as `incomplete`, and progress marks the operation truncated. They do not honor `.gitignore`. Enforce containment during access, not by a string prefix check; reject escapes, including through symlinks. Replacements require the observed file revision; creates require absence. Refuse stale revisions or ambiguous edits without modifying the file. Report changed paths for successful mutations.
- **Shell:** `shell(command, cwd?, timeout_seconds?)` runs a foreground command with a finite default timeout and a Runtime-enforced maximum, closed stdin, and a Runtime-selected environment that does not automatically inherit host secrets. The cwd defaults to the Workspace root. Shell requires a separate, explicit grant for **unrestricted native execution as the OS user**; file grants, repository settings, and prompts cannot confer it. Commands can reach anything the OS user can, regardless of cwd, file-tool scope, or worktree. This is **not a sandbox**; do not offer shell where isolation is required.

Serialize calls within an Execution for M1. Across Runs, admit at most one Callosum-controlled writer per Workspace; shell holds that slot through settlement and is never classified as read-only. This does not lock out external writers or contain native commands.

## Acceptance and failure cases

Use scripted model responses, temporary Workspaces, and real local subprocesses:

- List, read, search, create and edit in the bound Workspace; page or explicitly truncate bounded results. Unknown tools, invalid arguments, escaped paths, missing files, revision conflicts, and denied or stale Approvals return actionable failures without unintended effects. Revoking a grant while queued prevents dispatch; competing writers do not overlap.
- Shell is unavailable without native Authority (or waits for Approval before launch). With it, report launch, bounded stdout/stderr with truncation markers, and final exit status. Distinguish launch failure, nonzero exit, timeout and cancellation. After accepted cancellation start no new actions; signal the process group and reap the shell. The group is also killed when the owning process dies, even by SIGKILL. A failed or stopped command may have changed state; do not promise rollback or that every descendant stopped.
- Correlate calls, approvals, progress, duration and known outcomes with the Run (see [observability](0003-observability.md)). For durable mutations and shell, record intent before dispatch and outcome afterward. If intent cannot be saved, do not act; if settlement is lost, report unknown effects and do not replay automatically. Keep raw payloads and secrets out of diagnostics; ephemeral Runs retain no Callosum history.

## Non-goals

OS sandboxing, remote Computers, background jobs or PTYs (long foreground checks: [0026](0026-run-budgets-and-long-checks.md)), comprehensive shell change tracking, Code Mode implementation, dynamic plugins, and Axon/Crumble compatibility.
