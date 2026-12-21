# 0053 — Event-driven project chat sessions

**Status:** Proposed · M7.1 / M8 · #19 · supersedes the blocking UX in [0051](0051-project-chat-session-starts.md).

After the chat settles, show its answer as soon as the work session starts. Let the user keep talking during work without admitting a second writer. Deliver a correlated completion, failure or cancellation notice to the originating chat without polling or starting another paid turn. Make the outcome available to the assistant on subsequent messages. Preserve explicit cancellation, one owner, request deduplication and local process lifetime ([ownership](../adr/0003-execution-ownership.md)). No automatic replay, extra service or cross-checkout execution.

Verify with a blocked fake model: send another message while work is held, release work, confirm delivery and no duplicate starts. Exercise cancellation, failure, switching chats and reloading saved history. See [handoff evidence](../research/project-agent-chat-session-seams.md).
