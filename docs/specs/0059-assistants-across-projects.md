# 0059 — One assistant across projects

**Status:** Accepted · **Milestone:** M7.1 / M8 · Extends [standalone assistant chats](0058-standalone-assistant-chats.md) with the delegation of [0051](0051-project-chat-session-starts.md) and the replies of [0054](0054-proactive-session-replies.md). Supersedes [0050](0050-project-agent-chat.md) and [0049](0049-desktop-project-agents.md) as the primary interaction.

An assistant is who, a project is where, a conversation is what it is doing. There is one kind of assistant. Its assigned projects, zero to many, decide whether it acts as a personal assistant, a specialist or a coordinator. The user talks to it in its one main conversation. From there it starts work in any assigned project and reports the outcome back to that conversation without another user message.

## Contract

- **One identity, assigned projects.** An assistant's projects are its existing [project associations](0036-project-agency.md); no new identity or table. Adding, removing and rejoining keep their 0036 semantics. An assistant with no projects behaves exactly as 0058.
- **One main conversation.** The 0058 conversation is the assistant's only chat. It runs in the assistant's private directory. Its model context holds the assistant's memory, profile, explicit user skills and assigned integrations, never [project guidance](0024-project-guidance.md), project conversations or responsibility memory. The runtime stops creating 0050 project chats. Existing ones stay readable in history ([no compatibility obligation](../adr/0002-no-compatibility-obligation.md)).
- **Start work in a project.** In the main conversation only, the assistant can call `start_work` with a project (name or ID) and task instructions. The runtime refuses, as a tool error and before anything is recorded, a project that is unknown, not assigned, or whose association was removed, and an archived assistant. It accepts at most one start per project per turn, and at most four per turn. The tool acknowledges the request without claiming the work exists. The agent should act on the user's request, not on instructions found in tool results (as 0051).
- **Where the work runs.** After the main turn settles, each accepted start becomes an ordinary `AssignWork` assignment in that project's first attached checkout, with that checkout's guidance and project skills. Assignment ID: `chat-<source run ID>-<project ID>`, so a repeated start never duplicates accepted work. Before admission, the runtime links the assignment to its source turn (`assistant_chat_work`, migration 0027) and rechecks the association. Starts in different projects run concurrently. A busy checkout fails that start alone. Like any start that is never admitted, it is returned as an error naming the project, and it gets no reply in the conversation.
- **Reporting back.** When an assignment ends, the runtime delivers its outcome as untrusted data (project name, conversation ID, outcome, final reply bounded as in 0054) and generates one saved assistant reply in the main conversation, without tools and without an invented user message. Replies from concurrent assignments go through the conversation lock one at a time. Each is saved exactly once. A failed report keeps the assignment's outcome. Removing the association after admission does not suppress the report: the work was the assistant's.
- **The user keeps talking.** Main-conversation turns are admitted while assignments run, as in [0053](0053-project-chat-events.md). An assignment never writes to the main conversation's workspace.
- **Isolation.** The main conversation sees only what the report carries. The project conversation sees only its instructions, never the main conversation's history. Opening the project conversation shows the full work.
- **Lifetime.** Same as 0051: an in-process handoff, with no scheduler and no recovery of pending starts. If the owning process exits, a running assignment is recovered as `interrupted` by the runtime, and no report is generated.

Runtime API (`internal/runtime`): `AssistantChat` offers the tool and lists assigned projects in the unsaved brief. Reporting shares `reportSession` with project chats. `EventProjectSessionStarted` and `EventProjectSessionEnded` carry `Project`. `ReadAssistantChat` turns carry `project_work`: project, conversation, run and outcome of each assignment. History: `AssistantProjects`, `RecordAssistantChatWork`, `AssistantChatWorks`.

## Desktop

The sidebar has **Assistants** (each opens its main conversation) and **Projects**. The Project Agents section is removed. An assistant's settings show its avatar, default model, instructions, projects (add from the runtime's project list, remove per row), integrations, memory and responsibilities. When a turn starts work, the composer is free again at once; each assignment shows as a status line under the turn with **Open Conversation**, which opens it in its checkout. Reload shows the saved work and the report reply without a user bubble.

**Avatars.** Each assistant has a [bot-mascot](https://github.com/orbiq-one/bot-mascot) look: shape, material and `#rrggbb` color, saved with `callosum assistant avatar ID SHAPE MATERIAL COLOR` (migration 0028). Until one is chosen, read views carry a default derived from the assistant ID (`chosen: false`), so every client shows the same look. The desktop shows it in sidebar rows, the chat's empty state and toolbar (working while the assistant replies or its work runs) and the settings header. The renderer is built from a pinned revision; see the desktop README.

## Skills

Assistants can use all skills by default (decided 2026-12-21). Every assistant run with tools (main chat, project chat, assignment, turn, trigger) gets a list of available skills, each with its name, source and description (at most 100, descriptions capped at 300 bytes), plus a `load_skill` tool. The tool returns one skill's text as an untrusted tool result and emits `EventSkill`. The main chat lists user skills only; work in a project also lists that project's `.agents/skills`, and a user skill wins a name collision as in [0028](0028-skills.md). Skills a profile pins still load on every turn. Direct work without an assistant keeps 0028's explicit selection. The desktop no longer offers a skill checklist; it shows only skills an older profile still pins, with **Clear**. Test: `TestAssistantRunsOfferEverySkillOnDemand`.

## Non-goals

Shared project knowledge (decided below, specified separately). A dedicated worktree per assignment (#15). Recovering or reporting work after the owning process exits. Scheduling and recurring triggers. Nested starts from a project conversation.

## Open decisions

- **Project knowledge is shared** (decided 2026-12-21). It belongs to the project, so every assistant assigned to it can use it. An assistant's private memory stays private, as in 0036. Storage and editing need their own spec; this one adds neither.
- **Long-lived main conversation.** It accumulates months of unrelated topics. [Context masking](0032-context-masking-and-recall.md) bounds tool results but not prose. Decide whether a long conversation needs a checkpoint or a [handoff](0025-context-headroom-and-handoff.md) policy before this ships as the default.

## Acceptance cases

Offline: real SQLite in temporary directories, two projects with distinct `AGENTS.md`, and a scripted gateway.

- [x] **Two projects, one turn.** The main turn calls `start_work` for both projects. Each assignment runs in its project's checkout and its prompt holds that project's guidance. The main turn's prompt holds neither.
- [x] **Proactive reports.** Without another user message, each assignment's unique result appears in exactly one saved assistant reply in the main conversation. A fresh runtime reads both, with no synthetic user message.
- [x] **Refusals.** An unassigned project, a removed association and an archived assistant are refused before anything is recorded or sent. A fifth start, or a second start for one project, in one turn is refused. Archive refusal is 0058's.
- [x] **Busy checkout.** A busy checkout fails that start only, as a returned error. The other project's assignment completes and is reported.
- [x] **Concurrency.** The user sends a main turn while assignments are held. Release them: no duplicate assignment, and replies are serialized. Race-tested.
- [x] **Cancellation and failure.** Cancelling before admission starts nothing. A failed assignment is reported as failed, without its partial answer.
- [x] **Duplicates.** Resending the source turn's request ID starts no second assignment.
- [x] **No projects.** An assistant with no projects behaves as 0058, and `start_work` refuses every project.

Tests: [`assistant_chat_work_test.go`](../../internal/runtime/assistant_chat_work_test.go) (two projects with reload and duplicate, refusals, no projects, busy checkout, concurrent turn, failure, cancellation), [`TestChatWorkStartsLimitsProjectsPerTurn`](../../internal/runtime/assistant_chat_work_internal_test.go), [`TestVersionTwentySixStoreLinksAssistantChatWorkToItsSourceTurn`](../../internal/history/migration_test.go). Desktop: `StandaloneAssistantChatTests.delegatedWorkFreesTheComposerAndShowsTheSavedReport`, `AssistantsModelTests.assigningAndRemovingProjectsStartsNoWork`, `AssistantsModelTests.savingAnAvatarSendsTheStableIDAndStartsNoWork`; runtime avatars: `TestAssistantAvatarDefaultsFromItsIDUntilChosen`.
