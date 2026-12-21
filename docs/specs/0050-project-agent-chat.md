# 0050 — Persistent project agent chats

**Status:** Accepted · **Milestone:** M7.1 / M8 · Follow-up to #18 and #19

A current project agent has one dedicated chat per project, separate from the work sessions it manages. Desktop discovery is independent of the selected checkout. The first attached checkout hosts the chat; opening a row does not run anything. The first accepted message creates the chat and binds it atomically, and subsequent messages continue it as that agent. Removal hides the row and refuses new turns; rejoining recovers the chat. The chat itself cannot be taken over. Work sessions retain normal takeover and assignment semantics.

`callosum read project-agent-chats` returns versioned entries with project and agent identity, the chat checkout, and its conversation ID when established. `callosum project chat [AGENT FLAGS] ASSISTANT MESSAGE` streams like `project turn`, with explicit request IDs for deduplication. Use the existing assignment and takeover commands for explicit actions from the chat UI. The host is not started automatically; session starts from chat are specified separately in [0051](0051-project-chat-session-starts.md).

A client-side mapping would be simpler to render, but it would split identity across clients and could race on first send. Store the identity and first accepted conversation in runtime history. Verify from a fresh runtime and an unrelated checkout, including retries, removed agents, and distinct chats for the same assistant in different projects.
