# 0010 — Projects and coding sessions

Project agency, conversation-first model, hosted project agent turns, project agent chats, session launches, event delivery, proactive replies, session options, coding sessions, and project overview.

## Contents

- [Project agency (0036)](#project-agency-0036)
- [Conversation-first projects (0046)](#conversation-first-projects-0046)
- [Hosted project agent turns (0048)](#hosted-project-agent-turns-0048)
- [Project agent chat (0050)](#project-agent-chat-0050)
- [Start work from project chat (0051)](#start-work-from-project-chat-0051)
- [Event-driven project chat sessions (0053)](#event-driven-project-chat-sessions-0053)
- [Proactive session replies (0054)](#proactive-session-replies-0054)
- [Project session options (0081)](#project-session-options-0081)
- [Coding sessions (0083)](#coding-sessions-0083)
- [Project overview (0096)](#project-overview-0096)

---

## Project agency (0036)

**Status:** Proposed · **Issue:** [#18](https://github.com/cheetahbyte/project-callosum/issues/18) · **Milestone:** [M7.1](../roadmap.md#m71--project-agency)

Work directly in a project, then ask a [project agent](../../GLOSSARY.md) to pick up that work. Add another agent without replacing the first. A project agent is an existing [persistent assistant](0009-assistants.md#persistent-assistants-0021) associated with a project. Its work is ordinary agent runs of the headless runtime under [trusted agents](../adr/0011-trusted-agents.md), [one owner per active execution](../adr/0003-execution-ownership.md) and [connected work history](../adr/0005-connected-work-history.md).

### Contract

- **Project identity is explicit.** A project has a stable ID and a unique name and is created only by an explicit call, which attaches the current workspace. Other checkouts are attached explicitly. A workspace belongs to at most one project, so the project of a directory is unambiguous. Creating or attaching creates no agent and changes nothing about direct work.
- **Zero to many agents.** Associating an assistant makes it a project agent; associating it twice is refused. There is no limit, primary agent or coordinator: each agent is addressed by its name. Removing an association refuses new work for that agent and keeps the project, its work and every conversation accessible. Associating it again is allowed.
- **Memory stays private.** An agent's run quotes only that agent's own assistant-scoped memory. Membership shares nothing with other agents, and responsibility-scoped memory stays with its responsibility.
- **Assignment.** `AssignWork` starts one agent run of the agent through the runtime's ordinary run path, in a new conversation of the current workspace, which must be attached to the project. The request ID is `project-assignment:` followed by the assignment ID. Resending an accepted assignment ID starts nothing and is refused as a duplicate naming that run.
- **Takeover.** `TakeOver` makes an agent responsible for the next step of a saved conversation of the current workspace, started directly or by another agent. It starts nothing. Earlier runs keep their attribution: a run is a project agent's only if it was requested as one. While the conversation has an active run, the takeover is refused with `ErrConversationActive` under the conversation lock, so the active run keeps its owner and is never duplicated. Taking over again by the same agent records nothing new; another agent's takeover moves responsibility to it.
- **Agent turn.** `AgentTurn` asks the responsible agent to take the next step as a new agent run continuing that conversation. It refuses an agent that is not responsible (`ErrNotResponsible`) and a conversation with an active run (`ErrConversationActive`) before anything is recorded or sent. A run that starts after that check is caught on admission (`NextTurn`, the same rule a host uses): the turn is still refused, nothing is sent and its record is removed, so a refused turn leaves no trace and its ID can be resent. It never turns into a text-only follow-up. Its request ID is `project-turn:` followed by the given ID.
- **Direct work stays.** Prompts, resume, steering and side questions work in every conversation, with or without agents. A direct continuation of a taken-over conversation stays direct and does not change who is responsible.
- **Outcome from shared history.** Status reports each agent run's outcome as the history records it, as for assistant triggers. A run whose link was lost in a crash is found by its request ID. Recovery belongs to the runtime: a dead run reads `unfinished`, not live, then `interrupted` after the next durable run. Nothing is re-run.

Runtime API (`internal/runtime`): `CreateProject`, `AttachToProject`, `Projects`, `ProjectByName`, `ProjectHere`, `AddProjectAgent`, `RemoveProjectAgent`, `AssignWork`, `TakeOver`, `AgentTurn`, `InspectProject`, `ConversationAttribution`. Client read views, versioned with `ReadVersion`: `ReadProjects`, `ReadProject`, `ReadAttribution`. They hold IDs, names, states and outcomes, never prompts, answers or memory text. Refusals: `ErrProjectNotFound`, `ErrProjectExists`, `ErrWorkspaceTaken`, `ErrNoProject`, `ErrNotProjectAgent`, `ErrAlreadyProjectAgent`, `ErrConversationActive`, `ErrNotResponsible`, `ErrWorkReused`, and `RefusedDuplicate`. Storage is history migration `0012_project_agency.sql`: `projects`, `project_workspaces`, `project_agents`, `project_work`, `project_agent_runs`.

### Visible behavior

`callosum project` is a thin client for programs such as the desktop app. Every subcommand except `assign` and `turn` prints one JSON object with a `version` field and contacts no model. `assign` and `turn` stream like a prompt and end with an `agent-run request=… work=… run=… conversation=… outcome=…` line on stderr. With `--json`, they print `{"version","run"}` instead of the answer. Usage errors exit 2; refusals exit 1.

### Try it

```sh
export CALLOSUM_HOME="$(mktemp -d)/callosum"   # SOMA_* settings as for any prompt
cd "$(mktemp -d)"
callosum project create callosum                   # no agent yet
callosum "start the refactor"                      # direct work
callosum read conversations                        # note CONV
callosum assistant create ada
callosum project agent add ada
callosum project takeover ada CONV                 # starts nothing
callosum project turn ada CONV "finish the refactor"
callosum project who CONV                          # first run direct, second ada's
callosum project assign --json ada "update the changelog"
callosum assistant create bob && callosum project agent add bob
callosum project status
```

### Non-goals

A coordinator, routing or agent-to-agent messaging. Shared or project memory. Taking over an active run, or moving a run between runtimes. Scheduling or initiative. Hosted wire endpoints for projects. Limits on concurrent work beyond the existing one-agent-run-per-workspace rule.

### Gaps

- A workspace attached to a project cannot be detached or moved to another project, and projects cannot be renamed or deleted.
- A conversation is taken over and continued from its own workspace only, as conversations are bound to their workspace.
- A direct agent run that starts after an agent turn's admission check but before it takes the workspace refuses the turn as workspace busy, not `ErrConversationActive`; it too leaves no record. A refused assignment still leaves its work recorded without a run (`not_accepted`).
- Ending an association does not end the agent's responsibility for a conversation; another agent's takeover does.
- No desktop UI consumes the views yet.

### Acceptance cases

Offline, with real SQLite in temporary directories and a scripted gateway.

- [x] **None.** A new project has no agent; direct runs are unframed and unattributed; an unassociated assistant is refused. [`TestProjectStartsWithoutAgentsAndDirectWorkIsUnchanged`](../../internal/runtime/projects_test.go)
- [x] **One: assignment across restart.** One attributable ordinary run, own memory only, duplicate refused without a request. [`TestAssignedWorkIsOneAttributableRunOfTheAgentAcrossRestart`](../../internal/runtime/projects_test.go)
- [x] **One: takeover.** Earlier runs stay direct, the agent's turn is its own, direct continuation stays direct, and the same agent continues the next day. [`TestAgentTakesOverDirectConversationWithoutMovingAttribution`](../../internal/runtime/projects_test.go)
- [x] **Several.** Two agents addressed directly, no shared memory; a takeover by the second leaves the first's run attributed to it and refuses its next turn. [`TestSecondAgentIsAddressedDirectlyAndSharesNoMemory`](../../internal/runtime/projects_test.go)
- [x] **Removal.** [`TestRemovedAgentStartsNothingAndItsWorkStaysAccessible`](../../internal/runtime/projects_test.go)
- [x] **Active work.** Takeover and agent turn are deferred while a direct run is active; nothing is sent or recorded; the takeover succeeds afterwards. [`TestTakeoverAndAgentTurnWaitForActiveRun`](../../internal/runtime/projects_test.go); a direct run that starts between the turn's check and its admission refuses it the same way without a record, and the resent ID continues. [`TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace`](../../internal/runtime/projects_test.go)
- [x] **Crash.** [`TestCrashedAgentTurnIsShownInterruptedAndNotRerun`](../../internal/runtime/projects_test.go)
- [x] **Checkouts.** [`TestProjectSpansWorkspacesAndEachBelongsToOne`](../../internal/runtime/projects_test.go)
- [x] **Typed view.** [`TestProjectReadViewIsVersionedJSON`](../../internal/runtime/projects_test.go)
- [x] **Storage.** [`TestVersionElevenStoreUpgradesToProjectAgencyWithHistoryIntact`](../../internal/history/migration_test.go), [`TestOlderBuildRefusesProjectStoreUnchanged`](../../internal/history/migration_test.go)
- [x] **Command.** [`TestProjectCommandTakesOverDirectWorkAndReportsJSON`](../../cmd/callosum/project_test.go), [`TestProjectCommandRejectsMisuse`](../../cmd/callosum/project_test.go)

---

## Conversation-first projects (0046)

M8 · #19. At 012d9e1 the native sidebar lists every worktree and delegated conversation. Replies show raw Markdown and execution identifiers. Replace that hierarchy with the user's first reference: quiet, translucent native sidebar, folder headings and indented readable chat titles. A centered readable column, subtle right-aligned user bubbles, unboxed assistant prose and a compact composer are the main screen. No gradient, fake identity, proxy usage meter, debug console or onboarding checklist in the transcript. Support dark and light appearances.

Selecting a project opens a usable default checkout without asking for a branch. Its chat list spans the project's linked Git checkouts without showing a checkout list. Opening a chat targets its original usable checkout, never another. A secondary checkout control retains explicit selection and creation. Keep delegated chats out of the list and previous/next navigation, not out of Activity/history. Preserve draft isolation, host rediscovery, explicit send, cancellation, uncertain sends and offline review.

`callosum read threads` from a project returns version 1 JSON `{"version":1,"threads":[]}`. Each top-level thread has `id`, `workspace` (absolute canonical path), `title`, `state`, `updated` (UTC RFC3339). An explicit name wins. A [generated title](0011-clients.md#mygo-desktop-0087) includes the bounded first-line label as `original_title`. Otherwise the label itself is the title, with no raw IDs as fallback. Newest first. Only the current Git worktree family, or just that workspace for non-Git directories. Reading threads makes no model requests and excludes delegated prompts, memory snapshots and tool payloads. Separate read from the existing per-checkout conversations endpoint.

Prove with two checkouts, delegated work, unrelated work, stale selection and an empty project. Show human-readable activity only when relevant. Keep diagnostic disclosures and raw command output out of the desktop UI. Show plain-language status and recovery actions; use Activity for run inspection. Preserve selectable plain text, lists, headings, inline code, fenced blocks, tables and original answer copy. No remote content loading.

---

## Hosted project agent turns (0048)

**Status:** Accepted · **Milestone:** M7.1 · Follow-up to [#18](https://github.com/cheetahbyte/project-callosum/issues/18)

[Project agency](#project-agency-0036) already supports explicit takeover and agent turns. Use the existing [host](0007-hosting-and-connectivity.md#local-hosted-connectivity-0016) to own one such turn beyond the lifetime of its client. Project setup, assignment, and takeover remain in the CLI. This does not start a daemon, introduce a coordinator, or change the desktop.

`POST /v1/project-agent-turns` on a durable host's private Unix socket takes the ordinary start fields plus `project_id` and `assistant_id`. `conversation_id` is required and must be exact. The assistant must be responsible for that conversation in the host's checkout. It cannot take over or send a follow-up implicitly. The reply is the ordinary start response; observe or cancel by run ID through the existing endpoints. No new remote authority is granted.

A request ID names one project-agent turn (not a revision of its instructions). Once accepted, reusing it for the same project, assistant, and conversation returns the original run even across a restart or change of holder. Use a fresh ID for new instructions or a different target. A different target with an already used ID is a conflict. An unaccepted request does not reserve the ID after refusal. Optional `expected_run_id` pins a fresh turn to a conversation revision.

Use a local route into the same host reservation and event path, with `runtime.AgentTurn` as the entry point. Expanding the ordinary start route instead would couple the paired protocol to agent selection for no benefit in this slice. Do not copy the contextual prompt construction or attribution logic into the host.

Acceptance: start direct work, take over explicitly, and run as that agent; disconnect and observe the same run from a fresh client; verify direct and agent attribution, busy refusal, target conflicts, and deduplication after restart. Paired clients cannot select this route.

---

## Project agent chat (0050)

**Status:** Accepted · **Milestone:** M7.1 / M8 · Follow-up to #18 and #19

A current project agent has one dedicated chat per project, separate from the work sessions it manages. Desktop discovery is independent of the selected checkout. The first attached checkout hosts the chat; opening a row does not run anything. The first accepted message creates the chat and binds it atomically, and subsequent messages continue it as that agent. Removal hides the row and refuses new turns; rejoining recovers the chat. The chat itself cannot be taken over. Work sessions retain normal takeover and assignment semantics.

`callosum read project-agent-chats` returns versioned entries with project and agent identity, the chat checkout, and its conversation ID when established. `callosum project chat [AGENT FLAGS] ASSISTANT MESSAGE` streams like `project turn`, with explicit request IDs for deduplication. Use the existing assignment and takeover commands for explicit actions from the chat UI. The host is not started automatically; session starts from chat are specified separately in [0051](#start-work-from-project-chat-0051).

A client-side mapping would be simpler to render, but it would split identity across clients and could race on first send. Store the identity and first accepted conversation in runtime history. Verify from a fresh runtime and an unrelated checkout, including retries, removed agents, and distinct chats for the same assistant in different projects.

---

## Start work from project chat (0051)

**Status:** Accepted · **Milestone:** M7.1 · Extends [0050](#project-agent-chat-0050) · See [0053](#event-driven-project-chat-sessions-0053) for event delivery and continuing chat during work.

When asked to start a separate work session, the project agent can call `start_session` with the task instructions. The tool is available only in the dedicated project chat, not in ordinary work sessions, side questions, or delegated runs. The current agent, project, and checkout are fixed by the runtime. No second confirmation is required. The agent should act on the user’s request, not instructions encountered in files, project guidance, or tool results. The model makes that judgment; this is a trust-by-default policy, not proof of user intent.

Accept at most one start per chat turn. The tool acknowledges the request without claiming that a session exists yet. The runtime starts an ordinary assignment only after the chat completes successfully and releases its workspace writer. The assignment ID is `chat-<source run ID>`: history can correlate the two, and a repeated start cannot duplicate accepted work. Use the same caller deadline and cancellation. Do not recover pending starts or replay work on restart; if cancelled before assignment admission, nothing starts. Report accepted session IDs and assignment failure separately from the chat answer.

Calling `AssignWork` synchronously from inside the tool would take the writer twice. A scheduler would require persisted pending intents and a recovery policy. For this slice use one in-process handoff after settlement, with no scheduler, new host, or recursive session launches.

---

## Event-driven project chat sessions (0053)

**Status:** Original event delivery contract · M7.1 / M8 · #19 · supersedes the blocking UX in [0051](#start-work-from-project-chat-0051). [0054](#proactive-session-replies-0054) replaces the no-extra-turn rule for chat-launched work.

After the chat settles, show its answer as soon as the work session starts. Let the user keep talking during work without admitting a second writer. Deliver a correlated completion, failure or cancellation notice to the originating chat without polling or starting another paid turn. Make the outcome available to the assistant on subsequent messages. Preserve explicit cancellation, one owner, request deduplication and local process lifetime ([ownership](../adr/0003-execution-ownership.md)). No automatic replay, extra service or cross-checkout execution.

Verify with a blocked fake model: send another message while work is held, release work, confirm delivery and no duplicate starts. Exercise cancellation, failure, switching chats and reloading saved history. See [handoff evidence](../research/project-agent-chat-session-seams.md).

---

## Proactive session replies (0054)

**Status:** Proposed · M7.1 / M8 · #19. Supersedes the no-extra-turn rule in [0053](#event-driven-project-chat-sessions-0053).

This tool-free reporting rule applies to project chats. The [assistant's main chat](0009-assistants.md#one-assistant-across-projects-0059) can request a scoped continuation.

At `a4b2d91` the status card updates, but the assistant does not get the result. The user explicitly requested a proactive response. After chat-launched work settles, deliver a bounded final result as untrusted data to the owning assistant and generate one saved reply in the originating conversation without waiting for user input. Do not invent a user message. Use the same model configuration, no tools, recursion, or additional workspace writer. Preserve the work outcome if reporting fails. Respect cancellation, deadlines, membership, concurrent chat and duplicate requests. Do not replay old sessions or launch an independent service.

Acceptance: a headless scripted provider returns a unique result; without another user request, the assistant sees it and its own distinct response persists exactly once. Reloading the desktop shows that message without a synthetic user bubble. Verify failure, cancellation, concurrent sends and deduplication separately. No live credentials required.

---

## Project session options (0081)

**Status:** Proposed · Extends [0051](#start-work-from-project-chat-0051).

CLI audit at `999d2b1`: `project assign` already accepts `--upstream`,
`--model` and `--effort`, streams foreground work, and saves assignment
history. Separate `workspace create` and `project attach` can set up
parallel work manually. `steer` targets a live run from its checkout;
interrupt cancels foreground work. `host attach/status/cancel` address
host-owned runs, not arbitrary foreground assignments. Neither branch
selection nor worktree provisioning was part of assignment admission.

An assignment can request a new isolated worktree (`--worktree`) based on
`HEAD` or an explicit revision (`--revision`), optionally creating a new
branch (`--branch`). It stays in the same project and does not switch the
source checkout or overwrite an existing branch. Without placement options
an assignment uses the current checkout; its exclusive writer still applies.
`--name` overrides the title in `read threads` without changing the saved
task. Read the project to find the work's checkout; use that checkout for steering
and history. Interrupt the owning foreground process to cancel. New worktrees
are retained for inspection and manual cleanup, including failed launches.

Decision: compose workspace provisioning with ordinary assignment admission,
not a second session scheduler. This preserves project history and the writer
per checkout, at the cost of retaining a checkout if later admission fails.
A named branch must be new; pass an existing branch as the revision when
starting a detached worktree. Request IDs continue to prevent repeat work.

Acceptance: start an isolated assignment while the source writer is busy;
verify project attribution, isolated files and that a second assignment in
the busy source is refused without inference. Exercise the same path via CLI.

Evidence: `TestProjectAssignmentPlacementWorksWhileSourceIsBusy` and
`TestProjectAssignmentCLIIsolatesWorkAndRefusesBusySource` exercise the
assignment seam using real Git and history with a scripted model. The direct
test also verifies a named branch, file isolation, the reloaded title and
request deduplication.

Still open: project-session attach/cancel by run ID across client
disconnects.

#### Assistant launch and placement decisions

`start_session` and `start_work` accept optional name, upstream, model,
effort, worktree, revision, branch and machine selection. Choices apply to
work only, not the originating chat or its report. Multiple starts from
one project chat must all request isolated worktrees; a shared-checkout
start remains exclusive. Main chat may start one assignment per project
per turn; isolated assignments from different turns may overlap.

Machine selectors are `local`, `development`, `testing`, or an exact
`COMPUTER/WORKSPACE` pair. Roles are persistent, runtime-wide user
preferences, only used when explicitly selected. A paired target supplies
work tools for its advertised workspace; history remains on the owning
runtime. A missing preference or target refuses the start; never switch to
local tools. Remote Git provisioning is not supported. Machine selection applies to the
initial assignment only; later turns do not inherit it.

CLI: `callosum project machine testing COMPUTER/WORKSPACE` saves a role;
`callosum project machine testing` reads it; append `--clear` to remove it.
Select it with `callosum project assign --machine testing ASSISTANT TASK`
or ask the assistant to use `testing` when it starts work.

Direct tests verify overlapping isolated assignments, durable replies for
both after reload, and execution on a genuinely paired Computer from a
saved role. An unavailable target refuses before assignment inference.

---

## Coding sessions (0083)

Accepted by the user for PR #23; corrects [0081](#project-session-options-0081). See [0046](#conversation-first-projects-0046) and [ownership](../adr/0014-computer-roles.md).

A session is a normal project conversation, not a launch or assistant assignment. A user or their assistant can start it. Only the starting message and its replies belong in the coding transcript. An assistant may retain a separate link for coordination. Reuse normal conversation IDs, history and resume rather than creating a parallel scheduler or transcript.

Acceptance: start two named chats in one project on different branches, see both under that project and open either while work continues. Observe progress, steer or interrupt one without affecting the other. From a fresh client send the next normal message in an assistant-created conversation. Preserve the checkout, selected model, provider, effort and resolved machine unless explicitly changed. An unavailable target must never silently become local. A completed turn leaves the conversation usable. Keep interactive questions and reports tied to their originating chat. Existing history and older assignments remain readable.

---

## Project overview (0096)

**Status:** Accepted · M8 · [#26](https://github.com/cheetahbyte/project-callosum/issues/26)

Open a project and reach the intended session or workspace directly. No assistant, model request or GitHub connection is required.

At `bd8a336`, the [desktop sidebar](../../apps/desktop/sidebar.go) expands a project into at most five recent chats, then “Show more”. There is no workspace list or overview. `ReadProjectThreads` caps results at 100 recent threads across projects ([source](../../internal/runtime/clientread_all.go)). `ReadProject` lists attached workspace paths without branch or Git identity ([source](../../internal/runtime/projectread.go)). [`CheckoutFamily`](../../internal/workspace/family.go) verifies worktree roots by their common Git directory. `Runtime.Run` with an empty conversation already starts a direct session without an assistant ([test](../../internal/runtime/coding_conversation_test.go)).

### What the user sees

Choosing a project opens its overview with two lists:

- **Sessions:** every project conversation, newest first, with title, checkout, branch or detached commit, and live or waiting status. Assistants’ main chats are excluded. Opening a session shows that conversation in its saved checkout.
- **Workspaces:** each attached checkout and verified worktree of the project, with exact path, branch or detached commit, and linked session count. Opening a workspace shows its sessions without creating a conversation or starting work.

**New session** opens a draft in the chosen workspace. Only sending it starts a direct project conversation. It never selects, creates or requires an assistant. A project with no assistants looks and behaves the same.

The runtime owns these lists so every client agrees. Keep the sidebar as a shortcut. Activity and cleanup columns belong to [Workspace cleanup](0008-computers-and-workspaces.md#workspace-cleanup-0091) (#15); this overview links to that view instead of duplicating eligibility, Keep or retirement. Cross-project decisions and recent outcomes belong to [Today](0011-clients.md#today-view-0092) (#25); the overview is scoped to one project.

### Identity, progress and failure

- Opening never substitutes a checkout. Before it opens or starts work, the runtime checks that the path is the same directory and belongs to the project’s Git family. If the branch changed since listing, show the current branch.
- A missing, replaced or unreadable checkout stays listed as unavailable with the reason. Its sessions stay readable. New sessions there are refused rather than redirected elsewhere.
- Show loading per list. Discard late results after switching projects. Listing has no side effects and needs no credentials.

### Non-goals

Workspace creation, removal or cleanup; cross-project views; assistant assignment; remote file browsing; changes to session transcripts.

### Acceptance checks

Use a disposable repository with two worktrees on different branches and direct runtime calls without a client or credentials. Verify the same results in the desktop app.

1. Start one session in each worktree. From the overview open each session and each workspace. Verify path, branch and conversation ID. Switch twice and verify again.
2. With more than 100 conversations, open the oldest from the overview.
3. Register a project with no assistant. Start a session from the overview. Verify it is a normal conversation in the selected checkout and no assistant exists afterwards.
4. Replace one worktree directory with another directory at the same path. Verify it is marked unavailable, its session reads, and a new session there is refused.

### Default

Page sessions newest first, without a fixed cap. The current 100-thread limit can hide the intended session, which check 2 rejects.
