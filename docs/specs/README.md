# Capability specifications

The SwiftUI app (`apps/desktop-old`) and its scripts were removed on 2026-12-24. Specs that describe it or cite its tests are records; the last commit with the code is `24b8e3f`.

## Personal runtimes and Computers

- [New chat destination](0097-chat-destination.md): select the owning runtime and the Computer that runs tools separately.

- [Delegated Soma enrollment](0080-soma-enrollment.md) (proposed): approve a personal runtime without sharing tokens.

- [Topology](0079-topology.md): see and manage how this Mac, runtimes and Computers connect.

- [Background services](0078-background-services.md) (proposed): supervise Computer connections and local checkout hosts without terminal windows.

- [Paired Computers](0077-paired-computers.md): discover and use files, shell and desktop capabilities from ordinary runs.

Decisions: [personal runtimes](../adr/0012-personal-runtimes.md), [managed hosting](../adr/0013-managed-hosting.md), [Computer roles](../adr/0014-computer-roles.md) and [unified navigation](../adr/0015-unified-client.md).

These proposals replace the [retired home server draft](0071-home-server.md):

- [Managed hosting](0072-managed-hosting.md) (proposed): provision independent personal runtimes on one machine.
- [Client onboarding](0073-client-onboarding.md) (proposed): invite a device and revoke its access.
- [Multi-runtime desktop](0074-multi-runtime-desktop.md) (proposed): use local and hosted assistants together on Mac.
- [Computer integration](0075-computer-integration.md) (proposed): contribute resources without importing personal files.

## Everyday use

- [Files in replies](0098-reply-files.md): return saved images and documents from the selected workspace.

- [Project overview](0096-project-overview.md) (accepted): open a project's sessions and workspaces directly.

- [External triggers](0095-external-triggers.md) (accepted): route events from different sources to assistant responsibilities.

- [Agent feedback](0094-feedback.md) (accepted): record roadblocks with links to the originating work.

- [Live sessions](0093-live-sessions.md) (accepted): steer, queue a message or start a contextual side chat.

- [Today](0092-today.md) (accepted): find pending decisions, active work and recent outcomes across projects.

- [Workspace cleanup](0091-workspace-cleanup.md) (accepted): retire managed worktrees and local branches after verified merges, including squash merges.

- [Proof for finished work](0090-proof.md) (proposed): see which checks prove a spec’s acceptance cases and whether they still match the code.

- [Desktop navigation](0089-desktop-navigation.md): command search, local project files and activity.

- [iPhone app](0088-ios-app.md): use the assistants of a paired computer, answer their questions and read project chats.

- [MyGo desktop](0087-mygo-desktop.md): the Go desktop client that replaces the SwiftUI app step by step.

- [Desktop runtime readiness](0086-desktop-runtime.md): reuse or start the private host before sending.

- [Background chats](0085-background-chats.md): closing a client detaches it; the runtime owns the turn. See [the decision](../adr/0019-background-chats.md).

- [Session authority](0084-session-authority.md): assistants start coding chats; leads delegate to workers.

- [Coding sessions](0083-coding-sessions.md): start, reopen and continue ordinary project chats from the app, CLI or an assistant.
- [Project assignment options](0081-project-session-options.md): the earlier assignment-specific interface.
- [Interactive questions](0082-ask-user.md): answer a local assistant or its project work with a choice or custom reply.

- [Live reply activity](0076-live-activity.md): inspect progress and failures without leaving the conversation.

- [Assistant files](0070-assistant-files.md) (accepted): instructions and memory as two editable Markdown files, and one-way import of Crumble bots.
- [Message attachments](0069-message-attachments.md): send files and images with a message; the model sees images, and the conversation keeps its own copies.
- [Menu bar assistant](0068-menu-bar-assistant.md): message an assistant and read its reply without the main window.
- [Desktop Subagents](0067-desktop-subagents.md): see the displayed conversation’s changes, context usage and delegations in a persistent card.

- [Provider usage in the desktop sidebar](0065-provider-usage.md) (accepted): pinned rows for fresh subscription windows, without inference.
- [Custom mascots](0062-custom-mascots.md): original silhouettes with native materials and animation.
- [Avatar proposals](0061-avatar-proposals.md): preview and apply an assistant’s design in chat.
- [Mermaid in desktop answers](0060-mermaid.md): local diagram previews with original code.
- [One assistant across projects](0059-assistants-across-projects.md) (accepted): one main conversation that starts work in assigned projects and reports back.
- [Standalone assistant chats](0058-standalone-assistant-chats.md): one durable conversation per assistant without a project.
- [Assistant profiles](0057-assistant-profiles.md): standing instructions and explicitly selected user skills.
- [Assistant integrations](0056-assistant-integrations.md): register trusted MCP servers and assign them to project chat assistants.

- [Remove a persistent assistant](0055-assistant-removal.md): archive the identity without deleting notes or history.

- [Discover and select available models](0045-model-discovery.md): searchable Soma catalog and supported efforts.

- [Switch models between turns](0044-turn-models.md): change the upstream, model and effort without starting another conversation.

- [Project guidance](0024-project-guidance.md): agent runs send the workspace's root `AGENTS.md` as untrusted guidance.
- [Code Mode](0029-code-mode.md): every agent run offers `code`, a Starlark script over the read-only tools in a bounded interpreter process.
- [MCP stdio server](0030-mcp-stdio-server.md): explicitly attach one user-defined MCP server that decides its own permissions.
- [Host-owned background jobs](0047-host-owned-jobs.md): start a local check that survives client disconnect and can be inspected or stopped from another client.
- [Background jobs](0031-background-jobs.md): the runtime owns a user-started command while the session keeps its prompt; a job and a coding turn never share a workspace.
- [Configuration, model and reasoning effort](0027-configuration-and-model-selection.md): settings from the request, environment and TOML files, resolved by the runtime for every client.
- [Skills](0028-skills.md): list skills offline and activate one explicitly for a single agent run.
- [Desktop skill invocation](0066-desktop-skill-invocation.md): choose a skill in the composer for one send.
- [Storage integration](0034-storage-integration.md): one migration sequence for jobs, Code Mode and context masks, and how stores written by their branches upgrade.
- [Context headroom and handoff](0025-context-headroom-and-handoff.md): see how close a conversation is to its cap and start a new one from its record.
- [Context masking and recall](0032-context-masking-and-recall.md): at the cap, older large tool results are masked and the model can recall them.

## M8 proposals

- [Proactive session replies](0054-proactive-session-replies.md): the assistant receives the result and posts a saved reply without another user message.
- [Event-driven project chat sessions](0053-project-chat-events.md): keep chatting during work and receive the outcome in the originating chat.
- [Desktop Assistants page](0052-desktop-assistants-page.md): configure assistants and their project-chat model defaults.

- [Start work from project chat](0051-project-chat-session-starts.md): request a separate assignment with the scoped `start_session` tool.
- [Persistent project agent chats](0050-project-agent-chat.md): open an agent’s project chat independent of the selected checkout.
- [Desktop Project Agents](0049-desktop-project-agents.md): discover the selected project’s current agents in a collapsible sidebar section.

- [Projects and conversations](0046-conversation-first.md): open a chat across linked checkouts without navigating Git branches or delegated runs.

- [Start a work day on macOS](0043-daily-desktop.md): package the app and its helpers, launch from Fish and check provider settings offline.

- [Native desktop ADE](0022-ade.md): pick a checkout, review it, trace changes to runs and continue or start conversations there.
- [ADE inbox](0039-ade-inbox.md): proposed JSON inbox and desktop navigation to an assistant result's linked conversation.
- [Parallel checkouts](0035-parallel-checkouts.md): create a second clean checkout for a parallel assignment from the desktop, review it and move between checkouts.

## M7 proposals

- [Markdown memory](0042-markdown-memory.md) (superseded by 0070): edit a registered assistant note privately or in a dedicated vault directory.

- [Investigate a change, return a decision](0041-investigate-changes.md): watch new local commits and reopen an attributed recommendation without another model request.

- [Recurring responsibility checks](0038-recurring-responsibilities.md): save an interval, run an explicit owner and inspect recent work across assistants.

- [Assistant check-ins](0037-assistant-check-ins.md): schedule one investigation and return to the result in its conversation.

- [Persistent assistants](0021-assistants.md): a named assistant with explicit, scoped memory and responsibilities; each explicit trigger starts one ordinary agent run in shared work history.
- [Hosted project agent turns](0048-hosted-project-agent-turns.md): continue as the responsible agent without tying the run to a client.
- [Project agency](0036-project-agency.md) (M7.1): explicit projects across checkouts with zero or more agents; assign independent work and take over saved conversations without moving attribution or active runs.

## M5 proposals

- [Computers](0018-computers.md) (M5.1): pair a Computer that dials out, then let an agent run list and read its exposed Workspace, traced to the run, with no replay or fallback after a disconnect.

## M6 proposals

- [Interactive terminal](0020-terminal.md): a conversational client of the headless runtime, in process.
- [Run budgets and long checks](0026-run-budgets-and-long-checks.md): finish an ordinary repair turn and run a check that takes minutes.
- [Workspace switch](0033-workspace-switch.md): `/cd PATH` and `/pwd` in the interactive terminal, with directory identity checks.

## M3 proposals

See the [agency roadmap](../roadmap.md#m3--agency-proposals). First: [side questions](0012-side-questions.md), then [follow-ups and steering](0013-follow-ups-and-steering.md).

## M2 proposals

See the [continuity roadmap](../roadmap.md#m2--continuity-proposals) for the first cross-process proof and its supporting specs.

## M1 proposals

- First stream: [model inference](0001-model-inference.md), [observability](0003-observability.md) and [one-shot terminal](0005-terminal.md). Prove cancellation and safe failure alongside success.
- Then: [agent execution](0002-agent-execution.md) and [local tools](0004-local-tools.md). Verify the selected Soma upstream handles a tool call and its paired result before relying on it.

## Workflow

1. Read the relevant [decisions](../adr/) and [research](../research/). Investigate missing evidence in the owning source, including failure tests and reversals. Cite the revision. Do not copy code without checking provenance.
2. Write a numbered **Proposed** spec for the smallest end-to-end behavior. Describe the user outcome, constraints, visible progress, failure and cancellation behavior, non-goals and reproducible acceptance checks. Link evidence instead of repeating it.
3. Ask only about consequential unresolved choices. Give a recommendation and a concrete example where the alternatives differ. Record the resolution before marking the spec **Accepted**. A draft is not approval.
4. Split accepted work into independently verifiable slices. For a multi-agent change, record file ownership, dependencies and checks in `docs/plans/` before dispatch. Avoid parallel edits to the same contract.
5. Implement a behavior with a failing test first, verify the integrated result, then update the spec with the proof. Keep paid model evaluations separate from local checks. Record meaningful divergences rather than silently changing the contract.

Specs describe behavior, not package layouts. Their numbers identify documents, not build order. Keep the planning horizon to the [current milestone](../roadmap.md).
