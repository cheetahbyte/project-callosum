# 0009 — Persistent assistants

Assistant identity, check-ins, recurring responsibilities, change investigations, editable files (`SOUL.md`, `MEMORY.md`), removal, profiles, standalone chats, cross-project orchestration, avatar proposals, and custom mascots.

## Contents

- [Persistent assistants (0021)](#persistent-assistants-0021)
- [Assistant check-ins (0037)](#assistant-check-ins-0037)
- [Recurring responsibilities (0038)](#recurring-responsibilities-0038)
- [Investigate changes (0041)](#investigate-changes-0041)
- [Markdown memory (superseded) (0042)](#markdown-memory-superseded-0042)
- [Assistant removal (0055)](#assistant-removal-0055)
- [Assistant profiles (0057)](#assistant-profiles-0057)
- [Standalone assistant chats (0058)](#standalone-assistant-chats-0058)
- [One assistant across projects (0059)](#one-assistant-across-projects-0059)
- [Avatar proposals (0061)](#avatar-proposals-0061)
- [Custom mascots (0062)](#custom-mascots-0062)
- [Assistant files (0070)](#assistant-files-0070)

---

## Persistent assistants (0021)

**Status:** Proposed · **Issue:** [#18](https://github.com/cheetahbyte/project-callosum/issues/18) · **Milestone:** M7

Give a named assistant an ongoing responsibility, trigger work on it, leave, and on return inspect what each trigger did in shared work history. An assistant is a persistent, named **Agent** with explicit **Memory** and **Responsibilities** ([glossary](../../GLOSSARY.md)). Its work is ordinary agent runs of the headless runtime, under [trusted agents](../adr/0011-trusted-agents.md), [recovery](../adr/0009-recovery.md) and [connected work history](../adr/0005-connected-work-history.md). It is not a separate application: an earlier slice with its own command, tables, worker and grants (`4401e24`) is superseded.

### Contract

- **Identity.** An assistant has a stable ID and a unique name, created only by an explicit call. Identity gives it no tool, grant or initiative.
- **Memory is explicit and scoped** (superseded by [assistant files](#assistant-files-0070): one `MEMORY.md` per assistant, without responsibility scope or tombstones). Only an explicit call records an entry, scoped to the assistant or to one of its responsibilities. No run writes memory, and no new tool exists for it. [Markdown memory](#markdown-memory-superseded-0042) defines storage, editing and migration. Forgetting removes the managed note and leaves a tombstone; earlier prompts and external backups are unchanged.
- **A responsibility** is an objective of one assistant in the workspace it was assigned in. It is assigned, triggered, ended and given memory only from that workspace. Ending it is explicit, and ending it again is refused. An ended responsibility admits no new work or memory. Its memory and earlier work stay inspectable.
- **Work starts only on an explicit trigger.** `Trigger` is the single entry point. A caller can trigger immediately or submit a [foreground check-in](#assistant-check-ins-0037). There is no daemon or persistent timer. In one store transaction, it refuses an unknown responsibility, one in another workspace or an ended one before anything is recorded or sent. Otherwise it records the trigger. It then starts one durable agent run through the runtime's ordinary run path, in a new conversation. The run's prompt names the assistant and its ID and the responsibility and its objective. It quotes the assistant-scoped memory and that responsibility's memory only, never another responsibility's or forgotten text. The run has exactly the tools of any durable agent run.
- **Attribution.** The run's request ID is `assistant-trigger:` followed by the trigger ID. Acceptance checks that the responsibility is still active and commits the run, conversation and trigger link together. Ending the responsibility first prevents admission. Ending it afterward does not cancel accepted work. A matching request ID alone is not evidence of attribution. Resending a trigger ID whose run was accepted starts nothing and is refused as a duplicate naming that run. A trigger whose run was never admitted (busy workspace, refusal) stays recorded without a run. Resending its ID tries again.
- **Outcome from shared history.** Status reports each trigger's run outcome as the history records it: `completed`, `failed`, `cancelled`, `incomplete`, `interrupted` or `stopped` after recovery, or `unfinished` with whether its process is live. Recovery is the runtime's: the next durable run records a dead run as interrupted. Nothing is re-run. `RunRecord` works for every linked run.

Runtime API (`internal/runtime`): `CreateAssistant`, `Assistants`, `AssistantByName`, `Assign`, `EndResponsibility`, `Remember`, `Forget`, `InspectAssistant`, `Trigger(ctx, responsibilityID, TriggerOptions{TriggerID, Model, Observe})`. Refusals: `ErrAssistantNotFound`, `ErrAssistantExists`, `ErrResponsibilityNotFound`, `ErrResponsibilityEnded`, `ErrResponsibilityElsewhere`, `ErrMemoryNotFound`, `ErrTriggerReused`, and a `*RefusalError` (`RefusedDuplicate`) for a resent trigger. Storage is history migration `0011_assistants.sql`: `assistants`, `assistant_responsibilities`, `assistant_memory`, `assistant_work`.

### Visible behavior

`status` shows the assistant, its memory by scope (tombstones without text), each responsibility (`active` or `ended`) and each trigger with its time, run, conversation, outcome and liveness. A trigger without a run shows `run=none outcome=not_accepted`. Status contacts no model. `trigger` streams its run like a prompt. Then it prints `trigger=ID responsibility=… run=… conversation=… outcome=…` on stderr.

### Try it

```sh
export CALLOSUM_HOME="$(mktemp -d)/callosum"   # SOMA_* settings as for any prompt
cd "$(mktemp -d)"
callosum assistant create ada                            # assistant=ID name="ada"
callosum assistant assign ada "keep the tests green"     # responsibility=RID
callosum assistant remember ada "prefers small commits"
callosum assistant remember --responsibility RID ada "the flaky test is TestClock"
callosum assistant trigger --trigger-id t1 RID           # one agent run
callosum assistant status ada                            # work t1 … run=… outcome=completed
callosum history RUN_ID
callosum assistant end RID
callosum assistant trigger RID                           # refused, exit 1; nothing recorded or sent
```

Results are `key=value` lines on stdout. Usage errors exit 2 and refusals exit 1. A trigger exits as a prompt does.

`callosum read assistants` and `callosum read assistant NAME` print the same records as one JSON object with `version: 1`, for a client that is not written in Go (the runtime's `ReadAssistants` and `ReadAssistant`). The detail lists the assistant's memory, and each responsibility with its workspace, end time, memory and triggers, tombstones without text. They read the store only: they start nothing and contact no model. Reading lists responsibilities of every workspace; the command still refuses triggering one from another. [`TestClientReadAssistants`](../../internal/runtime/assistantread_test.go), [`TestReadPrintsAssistantViews`](../../cmd/callosum/read_test.go)

### Non-goals

Grants, approvals or any authority beyond an ordinary agent run. Initiative, intervals or scheduling. Memory written by runs, and memory search. Hosted wire endpoints for assistants. Continuing an assistant's earlier conversation: each trigger starts a new one.

### Gaps

- A run that was already sent a memory entry keeps it in its own saved prompt. Forgetting does not redact earlier runs.
- A trigger recorded just before an `end` still starts its run.
- Assistant names are global to the data directory; responsibilities are per workspace.

### Acceptance cases

Offline, with real SQLite in temporary directories and a scripted gateway.

- [x] **Restart.** One Runtime creates, remembers and assigns. A new Runtime sees the same IDs, memory and responsibility and triggers once. A third inspects one work row whose run's `RunRecord` completed with the trigger's request ID. [`TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun`](../../internal/runtime/assistants_test.go)
- [x] **Ordinary run.** The triggered run appears in conversations and turns. Its prompt holds the objective and in-scope memory, and it offers the default durable toolset. [`TestTriggeredRunIsAnOrdinaryAgentRunInSharedHistory`](../../internal/runtime/assistants_test.go)
- [x] **Scoped memory.** Triggering A sends A's and assistant-scoped entries, not B's or forgotten text. Forgotten text is absent from the database files. [`TestTriggerSendsOnlyInScopeMemoryAndForgottenTextLeavesTheFile`](../../internal/runtime/assistants_test.go)
- [x] **Ending.** After the end, a trigger returns `ErrResponsibilityEnded`, the gateway gets no request, and no work row or conversation is added. Earlier work and memory stay. [`TestEndedResponsibilityRefusesTriggerBeforeAnythingIsRecordedOrSent`](../../internal/runtime/assistants_test.go)
- [x] **Duplicates, workspaces, unknown IDs.** [`TestResentTriggerIDStartsNothingNew`](../../internal/runtime/assistants_test.go), [`TestResponsibilityIsUsedOnlyFromItsWorkspace`](../../internal/runtime/assistants_test.go), [`TestUnknownIDsAndInvalidInputAreClearErrors`](../../internal/runtime/assistants_test.go)
- [x] **Failure and recovery.** A run that failed at the gateway shows `failed`. A run whose process died shows `unfinished`, not live, then `interrupted` after the next trigger's recovery. Neither is sent again. [`TestFailedTriggeredRunIsInspectableAndNotRerun`](../../internal/runtime/assistants_test.go), [`TestCrashedTriggeredRunIsShownInterruptedAndNotRerun`](../../internal/runtime/assistants_test.go)
- [x] **Storage.** A version 10 store upgrades to 11 with its history intact; an older build refuses a version 11 store unchanged. [`TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact`](../../internal/history/migration_test.go), [`TestOlderBuildRefusesAssistantStoreUnchanged`](../../internal/history/migration_test.go)
- [x] **Command.** [`TestAssistantCommandTriggersARunAndShowsItsOutcome`](../../cmd/callosum/assistant_test.go), [`TestAssistantCommandRefusesTriggerAfterEnd`](../../cmd/callosum/assistant_test.go)

---

## Assistant check-ins (0037)

**Status:** Implemented for foreground owners · M7 · #11, #18, #19

Give an existing assistant one future time to investigate its responsibility. Return to the ADE, find the result under the assistant and open the attributed conversation. This extends [explicit triggers](#persistent-assistants-0021); unlike [scheduled commands](0006-automation-and-jobs.md#scheduled-one-shot-command-0015), this **does** start an agent and can incur model usage.

`callosum assistant schedule --trigger-id ID --at TIME --start-within 30s --timeout 5m RESPONSIBILITY_ID` keeps an explicit foreground owner. Show the due time and deadline while waiting. The timer is in memory only: cancelling or losing the owner before dispatch leaves no durable timer and nothing to replay. Never hold the workspace while waiting. At dispatch, within the half-open window only, trigger once through the existing runtime with fresh scoped memory. The timeout bounds the agent run, not the wait. Refuse an ended responsibility, a missed window or a busy workspace without automatic retries. Once accepted, ordinary run cancellation, history, duplicate protection and recovery apply. An ID identifies the trigger, not the timer.

Prove with a controlled clock, temporary workspaces and a scripted provider: zero calls before due, after cancellation, on a missed window or after ending the responsibility; one attributed result survives reopening; resending an accepted trigger does not repeat it. Verify the ADE opens only the linked conversation in the correct checkout, including after relaunch. Show unavailable or unaccepted work honestly.

No background daemon, recurring timer, new permission tiers, automatic publishing or new durable schedule schema.

---

## Recurring responsibilities (0038)

**Status:** Proposed · M7 follow-up to #18 and #11

Ask a named assistant to investigate an existing responsibility periodically. Unlike [one-shot check-ins](#assistant-check-ins-0037), the interval survives closing the client. A living owner is still required: run `callosum assistant serve` in the assigned checkout. Neither saving a schedule nor starting the ordinary socket host starts inference. The foreground owner uses its model configuration and OS identity; each run can incur cost and use native tools. No credentials in schedule storage.

- `assistant repeat --every 24h --timeout 5m RESPONSIBILITY_ID` saves one interval for that responsibility. First due after one interval. Repeating identical settings does not postpone it; reject different settings until stopped. Validate bounded positive times. `assistant repeats` lists this checkout's active checks, next due and last attempt. `assistant unrepeat RESPONSIBILITY_ID` stops future checks, not accepted work. Ending a responsibility also prevents further admission.
- `assistant serve` observes new and removed schedules while alive, never holds a writer while idle, and does not dispatch overdue work at startup. Skip missed intervals, never burst, retry or reassign a claimed occurrence. Atomically claim and advance before invoking the existing trigger path with a stable unique occurrence ID. Concurrent owners must not duplicate it. A crash can lose that occurrence, never replay it. Prevent overlap for a busy workspace; report the refusal. Use fresh scoped memory, ordinary run limits, attribution and cancellation. Ctrl-C stops the owner and cancels its own active check. No implicit daemon.
- Inspect outcomes through assistant work and the existing ADE result link. Distinguish skipped, pending/uncertain and completed work. Expose a checkout-scoped digest via `assistant inbox` for returning users. No model needed for reads. Do not copy prompts, memory or tool content into a digest.

Prove with direct runtime tests using controlled time, disposable workspaces and counted scripted inference: two intervals, restart without catch-up, competing owners, failure and cancellation, end/disable, scoped attribution. Verify a built owner and independent clients with a loopback provider. No cron expressions, auto-publishing, calendar integration or autonomous creation of schedules.

---

## Investigate changes (0041)

Proposed M7/M8 increment following #18, #19, #14 and #11. An existing responsibility can watch the current checkout for new Git commits. The explicit `assistant on-commit --timeout 5m RESPONSIBILITY_ID` foreground owner treats the initial HEAD as baseline, emits `status=watching head=HASH` on stderr once ready, then inspects later local HEAD changes. No network Git calls. No backlog replay. A stable per-responsibility and commit ID prevents two owners or a repeated checkout from starting duplicate accepted work. No automatic retry of refused or uncertain dispatch. End, cancellation, scoped memory and writer coordination apply as for Trigger. Never change checkout or auto-publish. This is a trusted coding execution and can run tools, not a sandbox.

Supply the exact Git revision as data. Ask for a concise decision with four nonempty lines `Finding: ...`, `Evidence: ...`, `Recommendation: ...`, `Alternative: ...`. If there is no action to consider, say so plainly instead. Answers remain ordinary saved replies. No parser-driven actions. `read decision RUN_ID` reads only a completed assistant's exact final answer in this checkout; returns JSON version 1 with `run_id`, `conversation_id`, `available` and string fields `finding`, `evidence`, `recommendation`, `alternative`. Incomplete or ambiguous formatting means unavailable, not invented facts. The ADE can show this brief on demand without embedding content in inbox listings.

To follow up without copying IDs, resolve a named assistant to one active responsibility in this checkout; if ambiguous, list choices rather than guess. Never silently reroute a live turn. Prior work remains scoped. Separately, a paired computer can expose a revision-checked edit of an existing text file. Confirmed edits have effects, unknown dispatch is never retried, and the receiving computer enforces workspace boundaries.

Verify with temporary synthetic Git worktrees, counted loopback inference, real Go clients and direct tests. Preserve ordinary runs and the offline inbox. No persistent Git watcher registration, no automatic memory writes, no external messages or live-model testing.

---

## Markdown memory (superseded) (0042)

**Superseded** by [assistant files](#assistant-files-0070).

M7 · Accepted direction · #18. At d02335f `internal/history/assistants.go` and `project.go` read `assistant_memory.text` directly. Keep [SQLite](../adr/0008-local-storage.md) for identity, scope, timestamps, tombstones and immutable history. Make ordinary UTF-8 files authoritative for active memory text. History and model context are not memory. No automatic extraction, vault crawling or vector service.

Default root: `CALLOSUM_HOME/memory`. A personal `CALLOSUM_MEMORY_DIR` absolute path can point to a dedicated directory in an Obsidian vault. No repository configuration. Pin a store to its chosen root on first use; never silently switch roots or restore stale content from SQLite. Relative paths: `ASSISTANT_ID/MEMORY_ID.md` and `ASSISTANT_ID/responsibilities/RESPONSIBILITY_ID/MEMORY_ID.md`. No front matter or injected headings. No unrelated file is ever loaded. `assistant remember` creates and registers a note, `assistant memory-path MEMORY_ID` prints its path, `assistant forget` removes the managed note and leaves the normal tombstone. An editor change appears on subsequent inspections and new assistant work including project turns. Preserve the existing size bound. Missing or unsafe files cannot silently expose the old value. Preserve writer coordination and never follow a link to read, overwrite or delete unrelated content.

Legacy stores: `assistant migrate-memory` explicitly exports active SQLite notes without changing IDs or timestamps, verifies bytes, then stops using the SQL payload. Legacy content remains readable before migration. Never overwrite a conflicting file; fail with a recoverable diagnostic and preserve originals. Re-running after interruption is safe. No migration of user data as part of tests. Do not promise backup or vault-sync erasure. No secrets in diagnostics.

Acceptance: temporary installations, direct Go tests plus real CLI subprocesses. Manual Markdown edit is seen in subsequent model input; unrelated files, another assistant and another responsibility are excluded. Forget survives restart, migration skips tombstones, failed migration preserves text, wrong root and unsafe files never redirect memory. No live inference.

---

## Assistant removal (0055)

**Status: Accepted**

`callosum assistant remove NAME` archives a named assistant in `CALLOSUM_HOME`, without contacting a model. After commit, the CLI prints `archived=ID name="NAME"` and exits 0. Active listings and ordinary name lookup omit the identity. Its name stays reserved, so an old reference cannot resolve to a different assistant. Notes, assignments, run history, and attribution remain; historical inspection by ID still works.

Removal is refused if the assistant has an unended responsibility, an active project membership, or live attributed work, across all workspaces. The error tells the user what to end, detach, or wait for before retrying. Removal does not stop work, end responsibilities, detach memberships, delete notes, or restore identities. Unknown or already archived names fail without changing anything. Checks and archival share a write transaction with admissions; cancellation before commit leaves no archive.

### Evidence and decision

At `8dace3c`, `internal/history/assistants.go` and `internal/history/project.go` retain ended responsibilities and removed associations; the assistant ID anchors their history and notes. See [Persistent assistants](#persistent-assistants-0021), [Project agency](0010-projects-and-sessions.md#project-agency-0036), [connected work history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), and [persistence research](../research/work-history.md). The requested archive behavior resolves retention in favor of preserving history. Hard deletion would either destroy attribution or fail on those references. An archive preserves the connected record and only withdraws permission to use the identity for new assistant work.

### Acceptance

Use local SQLite and scripted inference where needed. Verify cross-workspace refusal, archive after cleanup, persistence across reload, preserved notes and runs, and rejection of new work through a stale ID. From the CLI verify exit status, guidance and the active JSON list, without model settings.

Verified locally with `go test ./internal/runtime ./internal/history ./cmd/callosum -run 'Assistant|Migration|Project' -count=1` and `go test -race ./internal/runtime -run '^TestRemoveAssistant' -count=1`. The runtime tests cover both directions of the admission race: already live work prevents archival; an archive before a prepared assignment is admitted prevents dispatch. The older-store upgrade test preserves the existing assistant and its ability to join a project.

---

## Assistant profiles (0057)

**Status: Accepted** · Crumble phase 2 #4, #18, #19. [Assistant files](#assistant-files-0070) moved the instructions from SQLite to `SOUL.md` and added `description` and `revision` to the JSON; a save with an outdated revision is refused.

An assistant has one profile across its project chats: instructions and an ordered selection of up to four distinct user skills. It belongs to the stable assistant ID in `CALLOSUM_HOME`, not a project, checkout, or conversation. New and existing assistants start with empty settings. Unknown or archived IDs cannot read or save a profile.

### Configure an assistant on its runtime

**Accepted** · At `4e213b3`, the [Mac sidebar](../../apps/desktop/assistants.go) opens chats and [paired management](../../internal/hosted/manage.go) can append memory. Follow [ADR 0015](../adr/0015-unified-client.md) for ownership.

Right-click an assistant and choose **Configure…** or open **Settings → Assistants**. Identify the assistant and runtime together. Edit instructions and selected skills, replace or clear memory, choose a preset avatar and change project assignments. Use only that runtime’s skills and projects. Keep custom avatars until an explicit save. The first editor did not cover creation or removal.

Show loading and saving. Leaving without saving cancels edits. A sent command may finish after leaving. Show failures, preserve refused drafts, refuse stale memory and profile saves and offer a reload. Never retry writes automatically or fall back to another runtime.

**Check** with a local and paired assistant. Save, reopen and inspect each setting on its owner. Change memory concurrently, disconnect and check the draft and the other runtime remain untouched.

The [desktop checks](../../apps/desktop/assistant_settings_test.go) cover both entry points, persistence on the owning runtime, project removal, stale memory and disconnection. [Runtime checks](../../internal/runtime/assistant_profile_test.go) and [paired checks](../../internal/hosted/manage_test.go) cover memory revisions and clearing.

### Assistant management in Mac settings

**Accepted** · At `b648208` the [editor](../../apps/desktop/assistant_settings.go) lacks creation, removal, model selection and [integrations](0003-tools-and-integrations.md#assistant-integrations-0056). Use the existing [paired actions](../../internal/hosted/manage.go) and [model discovery](0002-configuration-and-models.md#model-discovery-0045).

Create on an explicit runtime, then open the new assistant. Confirm removal by name and runtime. [Archive rules](#assistant-removal-0055) apply and a refused removal keeps the editor open. After success remove the chat from active navigation without deleting history. Keep server registrations separate from assignments. Adding a local definition pins the selected file. A paired registration sends a private copy only after identifying the destination. Only an explicit test starts the server here. Confirm runtime-wide removal separately from unassigning.

The assistant’s main chat and settings share this Mac’s saved model and effort, keyed by runtime and assistant. Query only its owner when opening or refreshing the model picker. Changes affect future messages. No active run changes or automatic retries.

Show progress, report errors and let the user cancel before submission. Leaving after submission may still save a change. Check with two same-named assistants on different runtimes, a simulated model and a fake MCP server. Reopen, send a message, inspect the model and effort, test assignment isolation, refuse a busy removal, then archive and check the other assistant remains.

The [desktop checks](../../apps/desktop/assistant_management_test.go) cover creation, duplicate names, archival and refusal, the next hosted message after relaunch, unavailable hosts and local and paired MCP operations. [Registry checks](../../internal/runtime/integrations_assigned_test.go) cover the default Mac data directory and project storage refusal.

### Edit without starting work

In desktop **Settings → Assistants → Profile**, edit instructions or toggle user skills. **Save Profile** replaces both fields; **Revert** restores the last loaded or saved values. A saved skill that is no longer available remains visible so it can be deselected. A failed save shows the error and keeps the draft.

`callosum assistant profile ID` reads the profile. `callosum assistant profile ID --set` reads exactly one JSON object from stdin, with both `instructions` (string) and `skills` (array of names), and replaces both fields atomically. Use `{"instructions":"","skills":[]}` to clear. On success both forms print JSON with `instructions`, `skills`, and `available` (usable user skill names). Read and save are offline and start no work. Invalid input exits 2 and leaves saved settings unchanged; other failures exit 1.

### Apply on the next project chat turn

For each new interactive [project chat](0010-projects-and-sessions.md#project-agent-chat-0050) turn, the runtime reads the routed assistant's profile and loads the current `~/.agents/skills/NAME/SKILL.md` files in selection order. Project copies never qualify, even as a fallback. Only names are saved; a missing or unusable selection refuses the turn before acceptance or model dispatch, with no partial activation. Remove the selection or fix the user skill and retry.

The runtime supplies the profile as turn-local system context, including in writer-busy chat without workspace tools. The current user request takes precedence over profile instructions; [skill text](0002-configuration-and-models.md#skills-0028) and workspace guidance remain untrusted. The same rendered prompt counts toward the context limit at admission and dispatch. Skill activation reports metadata, not content.

### Limits and acceptance

A profile does not select or authorize an assistant, grant tools, alter limits, or flow into separate work sessions, ordinary runs, delegated work, or automatic follow-ups. Changes affect future turns only; the runtime does not insert profile or skill text into the saved conversation or replay old versions. The current text is sent to the configured model provider on applicable turns.

Use local SQLite, CLI fixtures, and scripted inference to verify persistence and clearing, invalid replacement without data loss, next-turn reload, busy chat, refusal before dispatch, and unchanged transcript and tool access. See the [implementation plan](../plans/2026-12-21-assistant-profiles.md).

---

## Standalone assistant chats (0058)

**Status: Accepted** · #18 and #19

A user can select an active assistant without a checkout. `assistant chat ID MESSAGE` starts or continues its one durable conversation; `assistant chat-show ID` reads it without inference. The desktop sidebar shows the same assistants and conversation after restart. Each assistant uses a private directory under the runtime data directory, not the current project. This is a working directory, not a sandbox.

The runtime verifies identity and binds the conversation at acceptance. A generic resume cannot bypass this check. On each user turn, load only that assistant’s memory, profile, explicit user skills and assigned integrations. Do not copy project instructions, project sessions or responsibility memory into the chat. Refuse archived assistants. The user can observe progress and cancel; reload preserves accepted turns and outcomes. These local runs are not an always-on server.

Direct runtime tests cover isolation, reload, cancellation, failure, archive, and a real stdio tool call with an active profile. See [profiles](#assistant-profiles-0057) and [integrations](0003-tools-and-integrations.md#assistant-integrations-0056).

---

## One assistant across projects (0059)

**Status:** Accepted · **Milestone:** M7.1 / M8 · Extends [standalone assistant chats](#standalone-assistant-chats-0058) with the delegation of [0051](0010-projects-and-sessions.md#start-work-from-project-chat-0051) and the replies of [0054](0010-projects-and-sessions.md#proactive-session-replies-0054). Supersedes [0050](0010-projects-and-sessions.md#project-agent-chat-0050) and [0049](0011-clients.md#desktop-project-agents-0049) as the primary interaction.

An assistant is who, a project is where, a conversation is what it is doing. There is one kind of assistant. Its assigned projects, zero to many, decide whether it acts as a personal assistant, a specialist or a coordinator. The user talks to it in its one main conversation. From there it starts work in any assigned project and reports the outcome back to that conversation without another user message.

### Contract

- **One identity, assigned projects.** An assistant's projects are its existing [project associations](0010-projects-and-sessions.md#project-agency-0036); no new identity or table. Adding, removing and rejoining keep their 0036 semantics. An assistant with no projects behaves exactly as 0058.
- **One main conversation.** The 0058 conversation is the assistant's only chat. It runs in the assistant's private directory. Its model context holds the assistant's memory, profile, explicit user skills and assigned integrations, never [project guidance](0002-configuration-and-models.md#project-guidance-0024), project conversations or responsibility memory. The runtime stops creating 0050 project chats. Existing ones stay readable in history ([no compatibility obligation](../adr/0002-no-compatibility-obligation.md)).
- **Start work in a project.** In the main conversation only, the assistant can call `start_work` with a project (name or ID) and task instructions. The runtime refuses, as a tool error and before anything is recorded, a project that is unknown, not assigned, or whose association was removed, and an archived assistant. It accepts at most one start per project per turn, and at most four per turn. The tool acknowledges the request without claiming the work exists. The agent should act on the user's request, not on instructions found in tool results (as 0051).
- **Where the work runs.** After the main turn settles, each accepted start becomes an ordinary `AssignWork` assignment in that project's first attached checkout, with that checkout's guidance and project skills. Assignment ID: `chat-<source run ID>-<project ID>`, so a repeated start never duplicates accepted work. Before admission, the runtime links the assignment to its source turn (`assistant_chat_work`, migration 0027) and rechecks the association. Starts in different projects run concurrently. A busy checkout fails that start alone. Like any start that is never admitted, it is returned as an error naming the project, and it gets no reply in the conversation.
- **Reporting back.** When an assignment ends, the runtime delivers its outcome as untrusted data (project name, conversation ID, outcome, final reply bounded as in 0054) and generates one saved assistant reply in the main conversation without an invented user message. Replies from concurrent assignments go through the conversation lock one at a time. Each is saved exactly once. A failed report keeps the assignment's outcome. Removing the association after admission does not suppress the report.
- **Follow-through.** At `e04c396` reporting prohibited further work. Under [assistant follow-through](../../PRODUCT.md#assistant-follow-through), compare the result with the original user request even when the session completed. Request a concrete next step in the same coding chat to resolve an in-scope blocker and verify the outcome. Give a brief progress update. Ask only for a decision, missing access or authorization. The reporting turn has no workspace access. Keep unrelated projects, new worktrees and changes in authorization out of its control. A cancelled session cannot trigger work. After three automatic continuations or a repeated unchanged result, report the remaining blocker and stop.
- **The user keeps talking.** Main-conversation turns are admitted while assignments run, as in [0053](0010-projects-and-sessions.md#event-driven-project-chat-sessions-0053). The hosted run stream ends with the main turn's saved result; clients read assignment IDs and outcomes from the main conversation's transcript. Stopping a completed main turn does not stop its assignments. An assignment never writes to the main conversation's workspace.
- **Isolation.** The main conversation sees only what the report carries. The project conversation sees only its instructions, never the main conversation's history. Opening the project conversation shows the full work.
- **Lifetime.** Initial assignments still start in process. When the main assistant calls `continue_work`, the runtime saves one next step atomically with the completed progress reply. The original host picks up a pending step on startup. Admission checks project membership, responsibility and the exact coding turn, then records the new run atomically. A newer user turn after the report invalidates the pending step. A refused start shows **Not started**. Never repeat an accepted run. If the owner exits during execution the runtime recovers that run as interrupted.

Runtime API (`internal/runtime`): `AssistantChat` offers the tool and lists assigned projects in the unsaved brief. Reporting shares `reportSession` with project chats. `EventProjectSessionStarted` and `EventProjectSessionEnded` carry `Project`. `ReadAssistantChat` turns carry `project_work`: project, conversation, run and outcome of each assignment. History: `AssistantProjects`, `RecordAssistantChatWork`, `AssistantChatWorks`.

### Desktop

The sidebar has **Assistants** (each opens its main conversation) and **Projects**. The Project Agents section is removed. An assistant's settings show its avatar, default model, instructions, projects (add from the runtime's project list, remove per row), integrations, memory and responsibilities. When a turn starts work, the composer is free again at once; each assignment shows as a status line under the turn with **Open Conversation**, which opens it in its checkout. Reload shows the saved work and the report reply without a user bubble.

The [handoff check](../../apps/desktop/assistant_handoff_test.go) keeps a worker busy in a new worktree. The link must appear in the open chat even when the checkout is created after the reply or an older host keeps streaming the parent turn. Match the saved conversation and completed run before detaching, preserve the draft and leave the worker running.

**Avatars.** Each assistant has a [bot-mascot](https://github.com/orbiq-one/bot-mascot) look: shape, material and `#rrggbb` color, saved with `callosum assistant avatar ID SHAPE MATERIAL COLOR` (migration 0028). Until one is chosen, read views carry a default derived from the assistant ID (`chosen: false`), so every client shows the same look. The desktop shows it in sidebar rows, the chat's empty state and toolbar (working while the assistant replies or its work runs) and the settings header. The renderer is built from a pinned revision; see the desktop README.

### Skills

Assistants can use all skills by default (decided 2026-12-21). Every assistant run with tools (main chat, project chat, assignment, turn, trigger) gets a list of available skills, each with its name, source and description (at most 100, descriptions capped at 300 bytes), plus a `load_skill` tool. The tool returns one skill's text as an untrusted tool result and emits `EventSkill`. The main chat lists user skills only; work in a project also lists that project's `.agents/skills`, and a user skill wins a name collision as in [0028](0002-configuration-and-models.md#skills-0028). Skills a profile pins still load on every turn. Direct work without an assistant keeps 0028's explicit selection. The desktop no longer offers a skill checklist; it shows only skills an older profile still pins, with **Clear**. Test: `TestAssistantRunsOfferEverySkillOnDemand`.

### Non-goals

Shared project knowledge (decided below, specified separately). A dedicated worktree per assignment (#15). Replaying interrupted runs. Scheduling and recurring triggers. Nested starts from a project conversation.

### Open decisions

- **Project knowledge is shared** (decided 2026-12-21). It belongs to the project, so every assistant assigned to it can use it. An assistant's private memory stays private, as in 0036. Storage and editing need their own spec; this one adds neither.
- **Long-lived main conversation.** It accumulates months of unrelated topics. [Context masking](0004-storage-and-context.md#context-masking-and-recall-0032) bounds tool results but not prose. Decide whether a long conversation needs a checkpoint or a [handoff](0004-storage-and-context.md#context-headroom-and-handoff-0025) policy before this ships as the default.

### Acceptance cases

Offline: real SQLite in temporary directories, two projects with distinct `AGENTS.md`, and a scripted gateway.

- [x] **Two projects, one turn.** The main turn calls `start_work` for both projects. Each assignment runs in its project's checkout and its prompt holds that project's guidance. The main turn's prompt holds neither.
- [x] **Proactive reports.** Without another user message, each assignment's unique result appears in exactly one saved assistant reply in the main conversation. A fresh runtime reads both, with no synthetic user message.
- [x] **Follow-through.** [Runtime tests](../../internal/runtime/assistant_outcome_test.go) verify a corrective file change in the original checkout, failure recovery, duplicate and competing launches, cancellation, stale work, restart and stopping without progress. The [desktop test](../../apps/desktop/assistant_outcome_test.go) follows one request through a blocker, a corrective turn and a verified reply, then opens the saved conversation in a fresh client.
- [x] **Refusals.** An unassigned project, a removed association and an archived assistant are refused before anything is recorded or sent. A fifth start, or a second start for one project, in one turn is refused. Archive refusal is 0058's.
- [x] **Busy checkout.** A busy checkout fails that start only, as a returned error. The other project's assignment completes and is reported.
- [x] **Concurrency.** The user sends a main turn while assignments are held. Release them: no duplicate assignment, and replies are serialized. Race-tested.
- [x] **Cancellation and failure.** Cancelling before admission starts nothing. A failed assignment is reported as failed, without its partial answer.
- [x] **Duplicates.** Resending the source turn's request ID starts no second assignment.
- [x] **No projects.** An assistant with no projects behaves as 0058, and `start_work` refuses every project.

Tests: [`assistant_chat_work_test.go`](../../internal/runtime/assistant_chat_work_test.go) (two projects with reload and duplicate, refusals, no projects, busy checkout, concurrent turn, failure, cancellation), [`TestChatWorkStartsLimitsProjectsPerTurn`](../../internal/runtime/assistant_chat_work_internal_test.go), [`TestVersionTwentySixStoreLinksAssistantChatWorkToItsSourceTurn`](../../internal/history/migration_test.go). Desktop: `StandaloneAssistantChatTests.delegatedWorkFreesTheComposerAndShowsTheSavedReport`, `AssistantsModelTests.assigningAndRemovingProjectsStartsNoWork`, `AssistantsModelTests.savingAnAvatarSendsTheStableIDAndStartsNoWork`; runtime avatars: `TestAssistantAvatarDefaultsFromItsIDUntilChosen`.

---

## Avatar proposals (0061)

**Status: Accepted** — #19. Inline previews live in main chat, not in a settings editor. At `3ea3f32`, [assistant avatars](#one-assistant-across-projects-0059) already have a renderer and stable-ID update command. Reuse the [Mermaid preview](0011-clients.md#mermaid-rendering-0060) interaction, not arbitrary SVG or executable code.

When asked, the assistant can reply with a fenced `avatar` block containing `{"shape":"chat","material":"glass","color":"#a855f7"}`. Preview valid, closed blocks only in the assistant’s main chat. Code shows the exact source. No model-supplied identity, URL or actions. Unsupported or incomplete proposals stay code. Applying is an explicit user action against the active chat ID, not the assistant selected in Settings. Show pending, current or failed status. Request Changes prepares an editable follow-up without sending it. Ignoring a proposal leaves the current avatar alone. This is UI behavior, not an OS sandbox (see [ADR 0011](../adr/0011-trusted-agents.md)).

Verify with a scripted main-chat reply, reload the saved proposal, review it in both modes, request a change, and apply to one of two assistants. Check invalid input, no automatic save, and persistence. No paid inference required.

Verified with a scripted runtime answer and the desktop chat view using a disposable two-assistant data directory. Switching modes and requesting revisions left both avatars unchanged. Apply persisted the proposed look for Ada only, and the composer retained the unsent revision.

### Editable avatar file

`avatar.json` sits beside `SOUL.md` and `MEMORY.md` in the assistant’s private main-chat workspace ([0070](#assistant-files-0070)). It uses the same preset and custom definition formats as a fenced block. When asked to **change** its avatar, the assistant validates the design and creates or edits the file with its ordinary workspace tools. When asked only to **preview** a design, it leaves the file alone. Fenced blocks never save by themselves. Apply and CLI saves write the same file atomically.

The runtime reads and validates the file independently of chat. The desktop refreshes after a chat turn and also picks up outside edits on its regular refresh. An invalid or unreadable file reports a problem and keeps the last valid look seen by the runtime (or the default if none), without blocking chat. The runtime keeps a derived snapshot for recovery across restarts. A missing file means the default look; an existing SQLite look is copied on first read if neither the live file nor a snapshot exists. Migration never overwrites an existing file.

---

## Custom mascots (0062)

**Status: Accepted** — #19. The user chose custom silhouettes and eye placement, keeping native materials and animations. Extend [chat proposals](#avatar-proposals-0061), not Settings. At `3ea3f32` the [pinned renderer](https://github.com/orbiq-one/bot-mascot) accepts only example names via its FFI, but the core validates v1 paths and eyes. Retain the renderer rather than running arbitrary SVG or scripts. Keep [runtime ownership](../engineering.md#runtime-ownership) of persisted looks.

A closed `avatar` block may still use the existing preset format. A custom one contains `{"name":"Nimbus","body":{"path":"M20 60 Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`. Name is optional and purely descriptive, never an identity. Use absolute M/L/Q/C/Z paths in a 100-square canvas, visible bounds within 6–94, one closed silhouette, at most 128 commands and 4096 path bytes. Reject malformed or excessive geometry and eyes outside the silhouette before use. Native validation is final for preview. Keep invalid proposals readable as code. No user-defined shaders, keyframes, scripts or external assets.

**Bot Mascot v2 compatibility:** The unversioned rules above remain unchanged. The [pinned v2 format](https://github.com/orbiq-one/bot-mascot/blob/bc5cbdd322e0d9ac3672330e5dfdc04ad0d84832fde1377393d4bfeb186bfbe5/docs/avatar-format.md) also supports compound paths, a palette, ordered features with relief, and an animated mouth. The art `id` is metadata only. The enclosing request chooses the assistant. Without render overrides use soft and the palette’s body color, falling back to #8e8e93. Keep the 8192-byte proposal limit. Check [Bear](../../testdata/avatar/bear.json) through main-chat preflight, preview, paired Apply and reload without simplifying its geometry or recoloring it.

For preview, revision, explicit Apply and failure follow 0061. Apply persists the look for that active assistant only and replaces a previous preset or custom look. The current definition is available for follow-up edits. A main-chat `validate_avatar` tool can preflight without mutation. For a requested change, main chat can use its ordinary tools to save a validated definition in `avatar.json` (see [0061](#avatar-proposals-0061)). Check a custom design from a scripted chat, additional malformed inputs, persistence after reopen and replacement by a preset, and a native rendered frame. No live inference needed.

**Desktop verification:** A disposable two-assistant fixture supplied a scripted Nimbus reply. Code and Preview were exercised before Apply. `read assistants` returned Nimbus’s custom path, eyes and material for Ada only; Bea retained her default. A fresh desktop process showed `Current avatar` and rendered the purple cloud in the preview, chat header and sidebar. Request Changes filled an unsent revision draft. Malformed proposals and Apply refusal are covered by Swift tests; preset replacement is covered by CLI and storage tests, not the live desktop walkthrough.

---

## Assistant files (0070)

**Status: Accepted** 2026-12-22 · follows #18 (closed). Crumble will be migrated one way and retired, and each assistant gets one `MEMORY.md`.

An assistant's instructions and memory are two Markdown files in its private directory. The user edits them with any editor; the assistant edits them in its main chat with its ordinary file tools. A Crumble bot moves over by importing its profile folder.

At `c2217bf`, instructions are in SQLite ([0057](#assistant-profiles-0057)) and memory is one registered file of up to 4096 bytes per note ([0042](#markdown-memory-superseded-0042)). The main chat already loads that memory (`internal/history/assistant_chat.go`), but no run can write it. The format comes from crumble@4b00d6f0 `apps/server/src/bot-store/profile-folder.ts`. We adopt it as our own and do not track later Crumble changes ([ADR 0002](../adr/0002-no-compatibility-obligation.md)).

### Files

```
$CALLOSUM_HOME/assistant-chats/ASSISTANT_ID/
  SOUL.md      YAML header (version: 1, name, description), then standing instructions
  MEMORY.md    free-form Markdown, at most 32,000 characters
  avatar.json  optional avatar definition ([0061](#avatar-proposals-0061))
```

This is the existing working directory of the main chat ([0058](#standalone-assistant-chats-0058)), so file tools reach all three files without a new tool or a wider boundary.

- **The files are authoritative** for description, instructions and memory. SQLite keeps no copy of them. It stays authoritative for identity, unique name, archive state, selected skills, projects, responsibilities, integrations and history. The `name` in `SOUL.md` is informative; editing it renames nothing.
- **Skills stay in SQLite** because they refer to what is installed on this machine. **Avatar designs live in `avatar.json`** and can be edited in main chat, with a text editor, or through Apply ([0061](#avatar-proposals-0061)).
- **Creation** writes both files. `MEMORY.md` starts empty.

### Behavior

- **Reading.** Every new turn or run that receives assistant memory today reads the current `MEMORY.md`. Instructions keep the scope defined in 0057. Memory is quoted as context, not as instructions. An edit applies from the next turn; earlier prompts are unchanged.
- **Writing.** The main chat tells the assistant what the two files are for and to record durable facts when asked or clearly useful. The edit is an ordinary, visible tool call in the transcript. Project work does not get write access to the files through its file tools. Native shell access is not sandboxed ([ADR 0011](../adr/0011-trusted-agents.md)).
- **Conflicts.** A save that carries the revision it loaded is refused when the profile has changed since, and the desktop keeps the draft. The desktop always sends it; for the CLI it is optional.
- **Damage (SOUL.md and MEMORY.md).** A missing, oversized, non-UTF-8, linked or unparsable file refuses the turn before any model request and names the file to repair. It is never replaced with defaults or an older value.
- **Privacy.** Diagnostics name files, never their contents.

### Replaced commands

`assistant remember NAME "text"` appends to `MEMORY.md`. `assistant memory-path NAME` prints its path. `forget`, `migrate-memory` and memory IDs are removed: to forget something, edit the file. This drops per-fact dates and tombstones. Earlier prompts and backups may still contain removed text.

### Move existing data

An assistant from before this spec refuses turns until it is migrated. An explicit, repeatable `assistant migrate-files` writes instructions to `SOUL.md` and active notes, oldest first, to `MEMORY.md`. It never overwrites a differing file, verifies what it wrote, and only then switches that assistant over. An interrupted run can be repeated. Forgotten notes are not exported. Original notes are left in place for the user to delete.

### Import a Crumble bot

`callosum assistant import FOLDER [--name NAME]` reads an extracted **Download profile** archive and creates one new assistant. It is offline and starts no work.

- `SOUL.md` and `MEMORY.md` are copied. `avatar.json` is converted to a custom avatar; its eye color is dropped.
- Everything is validated first. An invalid file or taken name creates nothing. `--name` resolves a taken name.
- An avatar Callosum cannot draw does not block the import: the assistant gets its default look and the command says so.
- Import never updates an existing assistant.

### Non-goals

Export, two-way sync, memory search, automatic extraction, and undo beyond the transcript. Crumble chats, schedules, credentials, integrations and workspace files are not in its profile archive; retiring Crumble needs a separate inventory of which of those must survive.

### Decisions

1. **One memory.** Responsibility-scoped notes are dropped. Migration merges them into `MEMORY.md` under a heading naming the responsibility, so every run of the assistant sees them.
2. **One location.** `CALLOSUM_MEMORY_DIR` is dropped: file tools and the main chat need the files in the assistant's directory.

### Slices and acceptance

Use temporary data directories and scripted inference. Each slice needs a direct runtime test as well as CLI checks.

1. **Files and migration.** An outside edit to either file appears in the next model request. Another assistant's files never do. Damaged files refuse the turn before dispatch. Migration survives interruption, skips forgotten notes and refuses to overwrite. A stale desktop save keeps both the file and the draft.
2. **Assistant edits.** A scripted main-chat turn edits `MEMORY.md`; after a restart, the next turn's request contains the new text without the user repeating it.
3. **Import.** A real exported folder produces an assistant whose first turn contains its instructions and memory. Bad input and a taken name leave no assistant behind.

On acceptance, this supersedes 0042, the instruction storage in 0057, and "no run writes memory" in [0021](#persistent-assistants-0021).

**Slice 1 verified 2026-12-22:** `internal/runtime/memory_test.go` (outside edits, isolation, damaged files, stale saves), `internal/history/assistant_files_test.go` (migration), and `scripts/memory-smoke.py` and `scripts/memory-upgrade.py` against real binaries. Slices 2 and 3 are open.

## Assistant-to-assistant communication

**Accepted** · [Product direction](../../PRODUCT.md#proactive-assistant-collaboration). At `b648208`, [hosted assistant access](../../internal/hosted/client/assistants.go) and [ADR 0015](../adr/0015-unified-client.md) establish runtime-specific routing. A unified sidebar alone is not proof of common ownership or a delivery mechanism.

A responsibility finds low disk space before a release. Johannes can alert Callo without waiting for the user to relay it. Callo can revise the release recommendation while the desktop is closed. These are peers, not delegated workers.

First contact creates exactly one persistent chat per pair, even if both assistants initiate at once. Both see the same history and can resume weeks later without reopening a session. New messages, including replies, wake the recipient, who may act without replying.

### Acceptance checks

1. With two runtimes, discover only peers with verified common ownership. Return an empty directory when alone. Distinguish duplicate names by runtime and assistant identity. Reject forged senders and unauthorized destinations even by direct ID. **Test: headless runtime pair.**
2. Trigger the disk check without a user turn or desktop. Verify the recipient acts under its own permissions, attributes the alert to Johannes rather than the user, and saves a response visible after restart. Transfer only the explicit message, not private chats, memory or grants. **Test: headless runtime pair with scripted inference.**
3. Disconnect the recipient, then reconnect; lose a delivery acknowledgment and retry. Show pending or uncertain delivery until confirmed, without duplicate work or fallback routing. Cancellation before dispatch prevents delivery; after dispatch do not promise recall. Surface permanent rejection. **Test: fault injection across the same pair.**
4. Exchange a question, clarification and answer. Verify that choosing not to reply ends the exchange. Suppress repetitive automatic reply loops without a fixed message cap or execution deadline. A later question still wakes the recipient. **Test: scripted turns and run counts across reconnect and reload.**
5. Send concurrently from both runtimes. Verify one shared history survives restart and later contact. The owner can inspect sender, destination and delivery state separately from personal chats. **Test: headless runtime pair. Shown: Mac mini screenshots of pending and delivered states and separate personal chat.**

No external contacts, group chats or delegation hierarchy in this slice.
