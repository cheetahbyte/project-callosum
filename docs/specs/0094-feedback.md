# 0094 — Feedback journal

**Status:** Accepted · [#28](https://github.com/cheetahbyte/project-callosum/issues/28)

Today, finding a recurring roadblock means rereading sessions. With this feature, an agent records one when it happens, and the user later goes from the entry straight to the session.

At `bd8a336`, the runtime adds conversation-scoped tools like [`ask_user`](0082-ask-user.md) in [its tool wrapper](../../internal/inference/questions.go). [Work history](../../GLOSSARY.md#communication-and-knowledge) already links runs to their conversation. Saved work is read through `callosum read` ([README](../../README.md)).

## What the user sees

Every agent run, including a delegated one, offers `report_feedback`. Only `problem` is required. `kind` is `agent` (default: the agent itself was blocked) or `user` (the agent observed the user hitting a roadblock). `workaround` and `suggestion` are optional plain text. Arguments never include IDs.

Example call: `{"problem": "go test ./... times out in the sandbox", "workaround": "ran the package tests separately"}`. The tool returns `recorded` and the run continues. Reporting never stops, pauses or retries work.

The runtime fills in the time, the conversation, the run, the delegating root run when there is one, the workspace and the assistant if present. `callosum read feedback` lists entries newest first as versioned JSON. Each entry links to its conversation and run, which open with existing reads (`read conversation`, `read run`). Desktop shows the same list. Selecting an entry opens its session, read-only if the [workspace was retired](0091-workspace-cleanup.md). A session the user has removed still shows the entry, marked "session unavailable".

## Constraints

- Store entries in the runtime's existing database as an append-only journal. They survive restart and reload, with or without a client attached.
- Ephemeral runs: the tool returns `not recorded: ephemeral run` and writes nothing to disk. Never fall back to a saved location.
- Bound each field and refuse empty `problem` with a validation error the model sees. The tool description forbids secrets, prompts or file contents. Never attach transcripts, credentials or command output automatically.
- If the write fails, the run continues and the tool returns the failure. Cancelling the run before the write commits leaves no entry. After the write commits, the entry stays.
- Never trigger a model request, transcript analysis, issue creation, notification or memory write. Never inject journal entries into future model context. Existing tool-history retention rules still apply to the call itself.

## Non-goals

Deduplication, clustering, automatic triage, editing entries, filing GitHub issues, syncing to other runtimes and [assistant memory](0070-assistant-files.md).

## Acceptance checks

Test the underlying reads and writes through direct runtime calls with a scripted model and no credentials. Check the CLI and desktop separately.

1. A saved run calls `report_feedback` with only `problem`. Restart the runtime. `read feedback` returns one `agent` entry with the correct conversation, run and workspace. `read conversation` opens it.
2. A delegated worker reports `kind: user` with a workaround and a suggestion. The entry names the worker run, the root run and the parent conversation.
3. An ephemeral run reports a problem. The tool says it was not recorded, and the journal and the database files are unchanged.
4. An empty `problem` and an oversized field are refused, and the run continues. A write failure that is injected on purpose is reported to the model, and the run completes.
5. The scripted model counts zero extra requests. No issue, memory or notification is produced.
6. Desktop: report from a session, reload the app, and open the session from the entry.

## Decision

Use one journal per runtime with a workspace filter. Tooling failures can recur across projects, and a standalone assistant chat has no project.
