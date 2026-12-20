# 0036 — Project agency

**Status:** Proposed · **Issue:** [#18](https://github.com/cheetahbyte/project-callosum/issues/18) · **Milestone:** [M7.1](../roadmap.md#m71--project-agency)

Work directly in a project, then ask a [project agent](../../GLOSSARY.md) to pick up that work. Add another agent without replacing the first. A project agent is an existing [persistent assistant](0021-assistants.md) associated with a project. Its work is ordinary agent runs of the headless runtime under [trusted agents](../adr/0011-trusted-agents.md), [one owner per active execution](../adr/0003-execution-ownership.md) and [connected work history](../adr/0005-connected-work-history.md).

## Contract

- **Project identity is explicit.** A project has a stable ID and a unique name and is created only by an explicit call, which attaches the current workspace. Other checkouts are attached explicitly. A workspace belongs to at most one project, so the project of a directory is unambiguous. Creating or attaching creates no agent and changes nothing about direct work.
- **Zero to many agents.** Associating an assistant makes it a project agent; associating it twice is refused. There is no limit, primary agent or coordinator: each agent is addressed by its name. Removing an association refuses new work for that agent and keeps the project, its work and every conversation accessible. Associating it again is allowed.
- **Memory stays private.** An agent's run quotes only that agent's own assistant-scoped memory. Membership shares nothing with other agents, and responsibility-scoped memory stays with its responsibility.
- **Assignment.** `AssignWork` starts one agent run of the agent through the runtime's ordinary run path, in a new conversation of the current workspace, which must be attached to the project. The request ID is `project-assignment:` followed by the assignment ID. Resending an accepted assignment ID starts nothing and is refused as a duplicate naming that run.
- **Takeover.** `TakeOver` makes an agent responsible for the next step of a saved conversation of the current workspace, started directly or by another agent. It starts nothing. Earlier runs keep their attribution: a run is a project agent's only if it was requested as one. While the conversation has an active run, the takeover is refused with `ErrConversationActive` under the conversation lock, so the active run keeps its owner and is never duplicated. Taking over again by the same agent records nothing new; another agent's takeover moves responsibility to it.
- **Agent turn.** `AgentTurn` asks the responsible agent to take the next step as a new agent run continuing that conversation. It refuses an agent that is not responsible (`ErrNotResponsible`) and a conversation with an active run (`ErrConversationActive`) before anything is recorded or sent. A run that starts after that check is caught on admission (`NextTurn`, the same rule a host uses): the turn is still refused, nothing is sent and its record is removed, so a refused turn leaves no trace and its ID can be resent. It never turns into a text-only follow-up. Its request ID is `project-turn:` followed by the given ID.
- **Direct work stays.** Prompts, resume, steering and side questions work in every conversation, with or without agents. A direct continuation of a taken-over conversation stays direct and does not change who is responsible.
- **Outcome from shared history.** Status reports each agent run's outcome as the history records it, as for assistant triggers. A run whose link was lost in a crash is found by its request ID. Recovery belongs to the runtime: a dead run reads `unfinished`, not live, then `interrupted` after the next durable run. Nothing is re-run.

Runtime API (`internal/runtime`): `CreateProject`, `AttachToProject`, `Projects`, `ProjectByName`, `ProjectHere`, `AddProjectAgent`, `RemoveProjectAgent`, `AssignWork`, `TakeOver`, `AgentTurn`, `InspectProject`, `ConversationAttribution`. Client read views, versioned with `ReadVersion`: `ReadProjects`, `ReadProject`, `ReadAttribution`. They hold IDs, names, states and outcomes, never prompts, answers or memory text. Refusals: `ErrProjectNotFound`, `ErrProjectExists`, `ErrWorkspaceTaken`, `ErrNoProject`, `ErrNotProjectAgent`, `ErrAlreadyProjectAgent`, `ErrConversationActive`, `ErrNotResponsible`, `ErrWorkReused`, and `RefusedDuplicate`. Storage is history migration `0012_project_agency.sql`: `projects`, `project_workspaces`, `project_agents`, `project_work`, `project_agent_runs`.

## Visible behavior

`callosum project` is a thin client for programs such as the desktop app. Every subcommand except `assign` and `turn` prints one JSON object with a `version` field and contacts no model. `assign` and `turn` stream like a prompt and end with an `agent-run request=… work=… run=… conversation=… outcome=…` line on stderr. With `--json`, they print `{"version","run"}` instead of the answer. Usage errors exit 2; refusals exit 1.

## Try it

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

## Non-goals

A coordinator, routing or agent-to-agent messaging. Shared or project memory. Taking over an active run, or moving a run between runtimes. Scheduling or initiative. Hosted wire endpoints for projects. Limits on concurrent work beyond the existing one-agent-run-per-workspace rule.

## Gaps

- A workspace attached to a project cannot be detached or moved to another project, and projects cannot be renamed or deleted.
- A conversation is taken over and continued from its own workspace only, as conversations are bound to their workspace.
- A direct agent run that starts after an agent turn's admission check but before it takes the workspace refuses the turn as workspace busy, not `ErrConversationActive`; it too leaves no record. A refused assignment still leaves its work recorded without a run (`not_accepted`).
- Ending an association does not end the agent's responsibility for a conversation; another agent's takeover does.
- No desktop UI consumes the views yet.

## Acceptance cases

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
