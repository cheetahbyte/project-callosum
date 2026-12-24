# Inspect a reply while it runs

**Accepted for implementation** · #19 · [observability](0003-observability.md), [work history](0008-work-history.md). At fa4f8fb `ReplyWork.status` can display “Running commands” for minutes without showing which command or whether more operations have started.

Expand a working reply in place. Show the current phase and elapsed time even during silence, recent ordered operations with durations, commands and paths, bounded live stdout and stderr, model request counts and reported usage. Keep Stop available. Distinguish cancellation, loss of contact and failure; show the safe cause inline. No extra inference or command reruns.

Command and output previews are private, bounded and transient, not ordinary diagnostics or saved history. Hide obvious secrets, discard control sequences and indicate truncation. Never send previews to unrelated clients. Preserve ephemeral behavior. Do not infer death from silence, or imply success for unconfirmed work.

Check with a scripted model running a blocked command: inspect output before exit, close and reopen the disclosure without restarting work, cancel and confirm the status. Verify a failing run reports a cause and no preview enters ordinary logs or saved history. Unrelated features such as notifications, process management and arbitrary terminal input are out of scope.

## Reopened replies

The transcript keeps `activity` for existing readers. Its optional `changed_paths` names up to 100 files the turn wrote with its tools, sorted. Changes made by shell commands are not among them. Its optional `activity_summary` groups operations by tool and, when known, desktop action in first-use order. Counts show failures and uncertain effects. Older desktop operations do not record a verb, so show the combined count rather than guessing which were clicks or inspections. Live previews can name the action but never show typed text. Keep the **Screenshots** row independent of the summary.

## Client interface

The runtime sends `inference.EventActivity` to a run's observer only when the request sets `Config.Activity`. Delegated children and sessions a chat starts inherit it; each event names its own run. Other clients, hosted event logs and the interactive terminal never receive one.

A program that starts `callosum` opts in with `CALLOSUM_ACTIVITY=stderr`. Streamed runs then write lines of `activity ` followed by one JSON object to stderr, among the ordinary lines. An older command ignores the variable. Do not log these lines, and do not set the variable where stderr goes to a log.

- **Totals:** `run`, `parent_run`, `requests`, `usage` (`input`, `output`, `cache_read`, `cache_write`; absent until reported) and `usage_partial`.
- **Operation:** `run`, `parent_run` and `operation` with `id`, `parent`, `tool`, `phase`, `outcome`, `elapsed_ms`, `shell_status`, `exit_code`, `command`, `cwd`, `path`, `stdout`, `stderr` and `truncated`. Each replaces the previous one with the same `id`.

An operation is sent when it starts and finishes, and at most every 500 ms while new output arrives. Clients count time during silence themselves. Each stream keeps its latest 8 KiB, a command its first 2 KiB. File contents, search patterns, scripts, delegation briefs and MCP arguments are never previewed.
