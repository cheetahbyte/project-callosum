# Standalone assistant chats

**Status: Accepted** · #18 and #19

A user can select an active assistant without a checkout. `assistant chat ID MESSAGE` starts or continues its one durable conversation; `assistant chat-show ID` reads it without inference. The desktop sidebar shows the same assistants and conversation after restart. Each assistant uses a private directory under the runtime data directory, not the current project. This is a working directory, not a sandbox.

The runtime verifies identity and binds the conversation at acceptance. A generic resume cannot bypass this check. On each user turn, load only that assistant’s memory, profile, explicit user skills and assigned integrations. Do not copy project instructions, project sessions or responsibility memory into the chat. Refuse archived assistants. The user can observe progress and cancel; reload preserves accepted turns and outcomes. These local runs are not an always-on server.

Direct runtime tests cover isolation, reload, cancellation, failure, archive, and a real stdio tool call with an active profile. See [profiles](0057-assistant-profiles.md) and [integrations](0056-assistant-integrations.md).
