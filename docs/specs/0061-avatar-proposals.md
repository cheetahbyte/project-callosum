# Chat-only avatar proposals

**Status: Accepted** — #19. The user chose inline previews in main chat, not a settings editor or a model-controlled save. At `3ea3f32`, [assistant avatars](0059-assistants-across-projects.md) already have a renderer and stable-ID update command. Reuse the [Mermaid preview](0060-mermaid.md) interaction, not arbitrary SVG or executable code.

When asked, the assistant can reply with a fenced `avatar` block containing `{"shape":"chat","material":"glass","color":"#a855f7"}`. Preview valid, closed blocks only in the assistant’s main chat. Code shows the exact source. No model-supplied identity, URL or actions. Unsupported or incomplete proposals stay code. Applying is an explicit user action against the active chat ID, not the assistant selected in Settings. Show pending, current or failed status. Request Changes prepares an editable follow-up without sending it. Ignoring a proposal leaves the current avatar alone. This is UI behavior, not an OS sandbox (see [ADR 0011](../adr/0011-trusted-agents.md)).

Verify with a scripted main-chat reply, reload the saved proposal, review it in both modes, request a change, and apply to one of two assistants. Check invalid input, no automatic save, and persistence. No paid inference required.

Verified with a scripted runtime answer and the desktop chat view using a disposable two-assistant data directory. Switching modes and requesting revisions left both avatars unchanged. Apply persisted the proposed look for Ada only, and the composer retained the unsent revision.
