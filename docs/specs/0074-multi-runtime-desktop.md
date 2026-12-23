# Use local and hosted assistants together on Mac

**Proposed** · #13 · [Unified navigation](../adr/0015-unified-client.md)

After [pairing](0073-client-onboarding.md), the existing sidebar shows assistants and projects from all connected runtimes. No global selection is required. Inspect an item to see its owner and, separately, where work is running. Distinguish ambiguous names at the point of selection. Choose the destination when creating an assistant.

At `52b3228`, `AppModel.swift` indexes main chats by assistant ID. Two runtimes may supply the same ID. Opening, sending, stopping and reconnecting must preserve both identities. This view does not copy projects or reconcile histories.

Show disconnected items without declaring their runs stopped. Keep local work usable. Reconnect to the owner and recover the outcome without resending the message. Closing the app does not stop hosted work; an explicit stop targets only the selected run.

**Check:** With a local and hosted runtime, use same-named assistants with matching IDs and different scripted replies. Start both, disconnect the host connection and stop the local run. Reconnect and verify the hosted reply appears once in the correct conversation. Repeat while quitting the Mac app during the hosted turn.

**First slice:** [Mac pairing and main chats](../../apps/desktop-old/README.md#personal-hosts) cover hosted text conversations alongside local ones. The host owns the reply after disconnect; reopening reads the saved conversation. [CLI process checks](../../cmd/callosum/hosted_assistant_test.go) and [host checks](../../internal/hosted/assistants_test.go) exercise disconnect, retry, stop and restart. This first slice did not cover settings or projects. Each host's [Soma connection](0072-managed-hosting.md) and default model are set in Settings.

**Attachments:** [0069](0069-message-attachments.md) extends the first slice to files and images. On the Mac, attach an image and a document to a hosted assistant. After acceptance remove the originals and reopen the conversation. Verify both copies belong to that turn and are previewable without a local checkout. A refused upload must leave the message and attachments available for correction.

**Managing a paired assistant:** Select it by runtime and stable ID, not name. Create on an explicit destination. Changes to a profile use its saved revision; a conflict leaves the draft intact. Memory, integrations, projects and responsibilities belong to that runtime. See [management checks](../../internal/hosted/manage_test.go) and [two-host isolation](../../cmd/callosum/personal_hosts_test.go). A dropped connection after a change can leave its result unknown; refresh before retrying.

**Chat controls:** Select a model from the host, activate a host user skill, apply an avatar or read a project result linked from the chat. Never open the host’s workspace as a local path. The [menu bar](0068-menu-bar-assistant.md) can select a paired assistant independently of the foreground chat.

**Open:** how much hosted history to retain for offline viewing. Unconfirmed request IDs currently last only for the app session.
