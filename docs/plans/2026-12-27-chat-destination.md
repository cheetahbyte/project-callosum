# Chat destination — implementation ownership

[0097](../specs/0097-chat-destination.md). The user confirmed separate Computer and runtime choices, no sandbox, global defaults with project overrides. Use existing runtime machine admission rather than a second client scheduler. Work unstaged on main; preserve the pre-existing staged desktop changes.

- Runtime/transport lead: internal/runtime, internal/hosted and internal/history. Add read-only discovery, safe exact machine selection for paired personal runtimes, machine visibility on reopening. Verify direct and remote use, failure and cancellation.
- Opus desktop lead: apps/desktop only. Composer and Settings, routing, drafts and resumption. Verify keyboard and mouse interaction, selection precedence and reload. Consume the runtime API, not shell parsing.
- Coordinator: documentation, cross-boundary verification and combined checks. No external connections or machine changes. No commit.
