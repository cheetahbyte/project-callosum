# 0092 — Today: decisions, active work and recent outcomes

**Status:** Accepted · M8 · [#25](https://github.com/cheetahbyte/project-callosum/issues/25)

Return to several projects and see what needs you, what is running and what finished, without opening chats one by one. Today reads recorded work from the runtime. It sends no model request and creates no work.

At `bd8a336`, the pieces exist separately: [waiting questions](0082-ask-user.md) through [`ReadUserQuestions`](../../internal/runtime/questions.go), each with conversation, run, assistant and project; responsibility results through [`ReadInbox`](../../internal/runtime/inboxread.go) as in the [inbox spec](0039-ade-inbox.md); active runs in the [hosted runtime](../../internal/hosted/run.go); and a per-project Priority group in the [desktop sidebar](../../apps/desktop/sidebar.go). Nothing combines them across projects.

## What the user sees

Open Today from the desktop. Three sections, newest first, each row naming the conversation and, when present, the assistant and project:

| Section | Example row | Opens |
| --- | --- | --- |
| Decisions | Ada · callosum · "Squash or merge `fix/login`?" | The question in its chat, ready to answer |
| Active | Ada · callosum · Running tests · 12 min | The live run in its chat |
| Recent outcomes | Rex · website · Nightly links check · Failed | The completed result in its chat |

- A row opens the recorded conversation on its originating runtime and checkout, including direct coding chats without an assistant. Never fall back to a chat by title, checkout or assistant. A missing or archived target shows "Conversation unavailable" and stays put.
- Answering a decision uses the existing answer path; the row leaves Decisions only after the runtime commits the answer. A question closed by interruption or timeout moves out with that reason.
- Outcomes include results of responsibilities and external triggers ([#29](https://github.com/cheetahbyte/project-callosum/issues/29)) and finished coding runs. Each source item appears once.
- Active shows elapsed time and the latest activity. Long silence is a suspected stall, never a failure ([product decision](../../PRODUCT.md#long-running-agents)).

## Constraints

- The runtime owns the combined list and its ordering; the desktop renders it. Expose a direct runtime read to the desktop. Use the same checkout identity as [project overview](0096-project-overview.md).
- Use the question ID for each pending decision and suppress the corresponding Active row until the run resumes. Key work by its run ID even when a responsibility trigger also references it. Reconnecting or refreshing replaces the list from a fresh read; it never appends. A run that finishes while a client is away appears once in Outcomes and not in Active.
- No prompts, memory, tool output or secrets in rows. Summaries are recorded titles and outcomes, not new inference.
- A stale response never navigates: if a newer read or a navigation started meanwhile, drop it. Preserve unsent drafts when opening a row.

## Failure and reconnect

If the runtime is unreachable, keep the last list marked stale with its read time, and disable answering. On reconnect, read once and replace. A dead owner's questions show as unanswerable rather than disappearing silently. Errors name the failing source; the other sections still render.

## Non-goals

Unread markers, notifications, background polling beyond reconnect, dismissal or snoozing, cross-runtime aggregation, and generated summaries.

## Acceptance checks

Use two local projects, a controlled clock and direct runtime calls without a client or credentials, then confirm the same rows in the desktop app.

1. Start a coding chat whose run asks a question, a second run that stays active, and a completed responsibility trigger. Read Today: exactly one row each, with correct project, assistant and conversation IDs. The read adds no model request.
2. Open the decision from Today in the desktop, answer it, and verify the answer reaches the original run and the row leaves Decisions. Opening a row whose conversation was removed shows "Conversation unavailable".
3. Disconnect the client, let the active run finish and fire another trigger, then reconnect twice. The finished run appears once in Outcomes, not in Active; the trigger appears once; opening it shows the saved result without a model call.
4. Restart the runtime. A fresh client reads the same outcomes offline; a question whose owner died shows as unanswerable.

## Decision

Show the last seven days of outcomes, newest first, capped at 50. A Friday failure remains visible on Monday without per-client read state.
