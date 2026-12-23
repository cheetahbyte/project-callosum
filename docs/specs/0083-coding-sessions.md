# 0083 — Coding sessions are project conversations

Accepted by the user for PR #23; corrects [0081](0081-project-session-options.md). See [0046](0046-conversation-first.md) and [ownership](../adr/0014-computer-roles.md).

A session is a normal project conversation, not a launch or assistant assignment. A user or their assistant can start it. Only the starting message and its replies belong in the coding transcript. An assistant may retain a separate link for coordination. Reuse normal conversation IDs, history and resume rather than creating a parallel scheduler or transcript.

Acceptance: start two named chats in one project on different branches, see both under that project and open either while work continues. Observe progress, steer or interrupt one without affecting the other. From a fresh client send the next normal message in an assistant-created conversation. Preserve the checkout, selected model, provider, effort and resolved machine unless explicitly changed. An unavailable target must never silently become local. A completed turn leaves the conversation usable. Keep interactive questions and reports tied to their originating chat. Existing history and older assignments remain readable.
