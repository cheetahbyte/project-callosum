# Standalone assistant chats — phase 3 (#18, #19)

Goal: choose an active assistant without a checkout and resume the same chat after restart. Project chats, responsibilities and composer styling stay unchanged.

1. Bind one durable conversation to each stable assistant ID at turn acceptance (migration 0026). Use a private data directory and refresh assistant-only memory on every turn. Verify directly with runtime race tests for isolation, archive, restart and interrupted turns.
2. Expose that runtime through `assistant chat-show ID` and `assistant chat [--model MODEL] ID MESSAGE`. Verify JSON reload, streaming, failure and cancellation with CLI tests using a local provider fixture.
3. Use those commands from the main macOS sidebar. Verify independent selection and transcript recovery with `swift test --filter StandaloneAssistantChat` in apps/desktop. At integration manually check no-checkout launch, restart and composer appearance.

Integration: configure MCP on the request in Runtime.AssistantChat; add per-turn instructions to the transient context assembled by prepareAssistantChat, not the saved user message. Check migration numbering before combining branches.
