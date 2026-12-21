# 0054 — Proactive project session replies

**Status:** Proposed · M7.1 / M8 · #19. Supersedes the no-extra-turn rule in [0053](0053-project-chat-events.md).

At `a4b2d91` the status card updates, but the assistant does not get the result. The user explicitly requested a proactive response. After chat-launched work settles, deliver a bounded final result as untrusted data to the owning assistant and generate one saved reply in the originating conversation without waiting for user input. Do not invent a user message. Use the same model configuration, no tools, recursion, or additional workspace writer. Preserve the work outcome if reporting fails. Respect cancellation, deadlines, membership, concurrent chat and duplicate requests. Do not replay old sessions or launch an independent service.

Acceptance: a headless scripted provider returns a unique result; without another user request, the assistant sees it and its own distinct response persists exactly once. Reloading the desktop shows that message without a synthetic user bubble. Verify failure, cancellation, concurrent sends and deduplication separately. No live credentials required.
