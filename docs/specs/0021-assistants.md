# 0021 — Persistent assistants

**Status:** Proposed · **Issue:** [#18](https://github.com/cheetahbyte/project-callosum/issues/18) · **Milestone:** M7

Give a named assistant an ongoing responsibility, trigger work on it, leave, and on return inspect what each trigger did in shared work history. An assistant is a persistent, named **Agent** with explicit **Memory** and **Responsibilities** ([glossary](../../GLOSSARY.md)). Its work is ordinary agent runs of the headless runtime, under [trusted agents](../adr/0011-trusted-agents.md), [recovery](../adr/0009-recovery.md) and [connected work history](../adr/0005-connected-work-history.md). It is not a separate application: an earlier slice with its own command, tables, worker and grants (`4401e24`) is superseded.

## Contract

- **Identity.** An assistant has a stable ID and a unique name, created only by an explicit call. Identity gives it no tool, grant or initiative.
- **Memory is explicit and scoped** (superseded by [assistant files](0070-assistant-files.md): one `MEMORY.md` per assistant, without responsibility scope or tombstones). Only an explicit call records an entry, scoped to the assistant or to one of its responsibilities. No run writes memory, and no new tool exists for it. [Markdown memory](0042-markdown-memory.md) defines storage, editing and migration. Forgetting removes the managed note and leaves a tombstone; earlier prompts and external backups are unchanged.
- **A responsibility** is an objective of one assistant in the workspace it was assigned in. It is assigned, triggered, ended and given memory only from that workspace. Ending it is explicit, and ending it again is refused. An ended responsibility admits no new work or memory. Its memory and earlier work stay inspectable.
- **Work starts only on an explicit trigger.** `Trigger` is the single entry point. A caller can trigger immediately or submit a [foreground check-in](0037-assistant-check-ins.md). There is no daemon or persistent timer. In one store transaction, it refuses an unknown responsibility, one in another workspace or an ended one before anything is recorded or sent. Otherwise it records the trigger. It then starts one durable agent run through the runtime's ordinary run path, in a new conversation. The run's prompt names the assistant and its ID and the responsibility and its objective. It quotes the assistant-scoped memory and that responsibility's memory only, never another responsibility's or forgotten text. The run has exactly the tools of any durable agent run.
- **Attribution.** The run's request ID is `assistant-trigger:` followed by the trigger ID. Acceptance checks that the responsibility is still active and commits the run, conversation and trigger link together. Ending the responsibility first prevents admission. Ending it afterward does not cancel accepted work. A matching request ID alone is not evidence of attribution. Resending a trigger ID whose run was accepted starts nothing and is refused as a duplicate naming that run. A trigger whose run was never admitted (busy workspace, refusal) stays recorded without a run. Resending its ID tries again.
- **Outcome from shared history.** Status reports each trigger's run outcome as the history records it: `completed`, `failed`, `cancelled`, `incomplete`, `interrupted` or `stopped` after recovery, or `unfinished` with whether its process is live. Recovery is the runtime's: the next durable run records a dead run as interrupted. Nothing is re-run. `RunRecord` works for every linked run.

Runtime API (`internal/runtime`): `CreateAssistant`, `Assistants`, `AssistantByName`, `Assign`, `EndResponsibility`, `Remember`, `Forget`, `InspectAssistant`, `Trigger(ctx, responsibilityID, TriggerOptions{TriggerID, Model, Observe})`. Refusals: `ErrAssistantNotFound`, `ErrAssistantExists`, `ErrResponsibilityNotFound`, `ErrResponsibilityEnded`, `ErrResponsibilityElsewhere`, `ErrMemoryNotFound`, `ErrTriggerReused`, and a `*RefusalError` (`RefusedDuplicate`) for a resent trigger. Storage is history migration `0011_assistants.sql`: `assistants`, `assistant_responsibilities`, `assistant_memory`, `assistant_work`.

## Visible behavior

`status` shows the assistant, its memory by scope (tombstones without text), each responsibility (`active` or `ended`) and each trigger with its time, run, conversation, outcome and liveness. A trigger without a run shows `run=none outcome=not_accepted`. Status contacts no model. `trigger` streams its run like a prompt. Then it prints `trigger=ID responsibility=… run=… conversation=… outcome=…` on stderr.

## Try it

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

## Non-goals

Grants, approvals or any authority beyond an ordinary agent run. Initiative, intervals or scheduling. Memory written by runs, and memory search. Hosted wire endpoints for assistants. Continuing an assistant's earlier conversation: each trigger starts a new one.

## Gaps

- A run that was already sent a memory entry keeps it in its own saved prompt. Forgetting does not redact earlier runs.
- A trigger recorded just before an `end` still starts its run.
- Assistant names are global to the data directory; responsibilities are per workspace.

## Acceptance cases

Offline, with real SQLite in temporary directories and a scripted gateway.

- [x] **Restart.** One Runtime creates, remembers and assigns. A new Runtime sees the same IDs, memory and responsibility and triggers once. A third inspects one work row whose run's `RunRecord` completed with the trigger's request ID. [`TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun`](../../internal/runtime/assistants_test.go)
- [x] **Ordinary run.** The triggered run appears in conversations and turns. Its prompt holds the objective and in-scope memory, and it offers the default durable toolset. [`TestTriggeredRunIsAnOrdinaryAgentRunInSharedHistory`](../../internal/runtime/assistants_test.go)
- [x] **Scoped memory.** Triggering A sends A's and assistant-scoped entries, not B's or forgotten text. Forgotten text is absent from the database files. [`TestTriggerSendsOnlyInScopeMemoryAndForgottenTextLeavesTheFile`](../../internal/runtime/assistants_test.go)
- [x] **Ending.** After the end, a trigger returns `ErrResponsibilityEnded`, the gateway gets no request, and no work row or conversation is added. Earlier work and memory stay. [`TestEndedResponsibilityRefusesTriggerBeforeAnythingIsRecordedOrSent`](../../internal/runtime/assistants_test.go)
- [x] **Duplicates, workspaces, unknown IDs.** [`TestResentTriggerIDStartsNothingNew`](../../internal/runtime/assistants_test.go), [`TestResponsibilityIsUsedOnlyFromItsWorkspace`](../../internal/runtime/assistants_test.go), [`TestUnknownIDsAndInvalidInputAreClearErrors`](../../internal/runtime/assistants_test.go)
- [x] **Failure and recovery.** A run that failed at the gateway shows `failed`. A run whose process died shows `unfinished`, not live, then `interrupted` after the next trigger's recovery. Neither is sent again. [`TestFailedTriggeredRunIsInspectableAndNotRerun`](../../internal/runtime/assistants_test.go), [`TestCrashedTriggeredRunIsShownInterruptedAndNotRerun`](../../internal/runtime/assistants_test.go)
- [x] **Storage.** A version 10 store upgrades to 11 with its history intact; an older build refuses a version 11 store unchanged. [`TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact`](../../internal/history/migration_test.go), [`TestOlderBuildRefusesAssistantStoreUnchanged`](../../internal/history/migration_test.go)
- [x] **Command.** [`TestAssistantCommandTriggersARunAndShowsItsOutcome`](../../cmd/callosum/assistant_test.go), [`TestAssistantCommandRefusesTriggerAfterEnd`](../../cmd/callosum/assistant_test.go)
