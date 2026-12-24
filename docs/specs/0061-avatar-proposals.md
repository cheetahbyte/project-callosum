# Chat-only avatar proposals

**Status: Accepted** — #19. Inline previews live in main chat, not in a settings editor. At `3ea3f32`, [assistant avatars](0059-assistants-across-projects.md) already have a renderer and stable-ID update command. Reuse the [Mermaid preview](0060-mermaid.md) interaction, not arbitrary SVG or executable code.

When asked, the assistant can reply with a fenced `avatar` block containing `{"shape":"chat","material":"glass","color":"#a855f7"}`. Preview valid, closed blocks only in the assistant’s main chat. Code shows the exact source. No model-supplied identity, URL or actions. Unsupported or incomplete proposals stay code. Applying is an explicit user action against the active chat ID, not the assistant selected in Settings. Show pending, current or failed status. Request Changes prepares an editable follow-up without sending it. Ignoring a proposal leaves the current avatar alone. This is UI behavior, not an OS sandbox (see [ADR 0011](../adr/0011-trusted-agents.md)).

Verify with a scripted main-chat reply, reload the saved proposal, review it in both modes, request a change, and apply to one of two assistants. Check invalid input, no automatic save, and persistence. No paid inference required.

Verified with a scripted runtime answer and the desktop chat view using a disposable two-assistant data directory. Switching modes and requesting revisions left both avatars unchanged. Apply persisted the proposed look for Ada only, and the composer retained the unsent revision.

## Editable avatar file

`avatar.json` sits beside `SOUL.md` and `MEMORY.md` in the assistant’s private main-chat workspace ([0070](0070-assistant-files.md)). It uses the same preset and custom definition formats as a fenced block. When asked to **change** its avatar, the assistant validates the design and creates or edits the file with its ordinary workspace tools. When asked only to **preview** a design, it leaves the file alone. Fenced blocks never save by themselves. Apply and CLI saves write the same file atomically.

The runtime reads and validates the file independently of chat. The desktop refreshes after a chat turn and also picks up outside edits on its regular refresh. An invalid or unreadable file reports a problem and keeps the last valid look seen by the runtime (or the default if none), without blocking chat. The runtime keeps a derived snapshot for recovery across restarts. A missing file means the default look; an existing SQLite look is copied on first read if neither the live file nor a snapshot exists. Migration never overwrites an existing file.
