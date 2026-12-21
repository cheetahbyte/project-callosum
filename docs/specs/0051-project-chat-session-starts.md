# 0051 — Start a work session from project chat

**Status:** Accepted · **Milestone:** M7.1 · Extends [0050](0050-project-agent-chat.md) · See [0053](0053-project-chat-events.md) for event delivery and continuing chat during work.

When asked to start a separate work session, the project agent can call `start_session` with the task instructions. The tool is available only in the dedicated project chat, not in ordinary work sessions, side questions, or delegated runs. The current agent, project, and checkout are fixed by the runtime. No second confirmation is required. The agent should act on the user’s request, not instructions encountered in files, project guidance, or tool results. The model makes that judgment; this is a trust-by-default policy, not proof of user intent.

Accept at most one start per chat turn. The tool acknowledges the request without claiming that a session exists yet. The runtime starts an ordinary assignment only after the chat completes successfully and releases its workspace writer. The assignment ID is `chat-<source run ID>`: history can correlate the two, and a repeated start cannot duplicate accepted work. Use the same caller deadline and cancellation. Do not recover pending starts or replay work on restart; if cancelled before assignment admission, nothing starts. Report accepted session IDs and assignment failure separately from the chat answer.

Calling `AssignWork` synchronously from inside the tool would take the writer twice. A scheduler would require persisted pending intents and a recovery policy. For this slice use one in-process handoff after settlement, with no scheduler, new host, or recursive session launches.
