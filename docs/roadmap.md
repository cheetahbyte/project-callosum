# Roadmap

Each milestone ends in a demonstration. Order can change as we use Callosum. Keep Axon, Crumble and Cortex operational independently; no compatibility or cutover deadline.

| Milestone | Demonstration |
| --- | --- |
| M0 · Foundation | Build and test a standalone command offline. Trace the first proposed behavior to source research and acceptance checks. |
| M1 · Intelligence | Give the CLI a failing test in a disposable checkout. Watch the agent inspect, edit and retest it. Interrupt a separate run and inspect the outcome and reported usage. |
| M2 · Continuity | Reopen a conversation and recover interrupted work without blindly replaying side effects. |
| M3 · Agency | Answer a side question during active work, redirect that work and delegate a check. Run scheduled commands without invoking a model unless needed. |
| M4 · Connectivity | Observe one hosted execution from two clients and reconnect without duplicating work. |
| M5 · Computers | Provision an isolated computer, perform remote actions on a paired computer and handle a disconnect. |
| M6 · Everyday use | Use the [terminal](specs/0020-terminal.md) for routine Callosum development. Start using earlier slices as soon as practical. |
| M7 · Persistent assistants | Assign an ongoing responsibility, leave, and inspect results and decisions on return. |
| M7.1 · Project Agency | Work directly, then ask an assistant assigned to the project to pick up that work. Add another agent without replacing the first. |
| M8 · ADE | Review an agent’s work and continue in the exact checkout from the native desktop. |
| M9 · Access | Use web and messaging clients with a self-hosted runtime. |

## M7.1 · Project Agency

An [assistant](../GLOSSARY.md) assigned to a project is an optional way to work with Callosum. One per project is a convenient starting point, not a requirement or a maximum. Opening a project must not create an agent, invoke a coordinator or force a choice before direct work can start.

- **None:** start, inspect, steer and resume work directly. These paths remain available even after agents are added.
- **One:** ask the agent to start independent assignments, report progress and pick up a conversation started directly. Return the next day and continue with the same agent.
- **Several:** address a particular agent without routing through a primary agent. Project membership alone neither shares private memory nor transfers work. Removing an association leaves the project and its work accessible.

A takeover changes who is responsible for the next step. It must preserve attribution and [one runtime owner per active execution](adr/0003-execution-ownership.md), never duplicate an in-flight action. Limits on concurrent work are independent of how many agents can be associated with a project.

Proposed contract: [project agency](specs/0036-project-agency.md).

## M3 · Agency proposals

Start with explicit, deterministic controls before model interpretation, delegation or a daemon.

| Slice | Proof |
| --- | --- |
| [M3.1 Side questions](specs/0012-side-questions.md) | Answer a text-only question from another terminal while a run works, without waiting for or changing it. |
| [M3.2 Follow-ups and steering](specs/0013-follow-ups-and-steering.md) | Answer a follow-up from a snapshot of live work, and redirect that work explicitly without a stale reply completing it. |

## M2 · Continuity proposals

**Complete.** Durable runs and explicit continuation are implemented. The [context experiment](../experiments/context-management/README.md) found no cost advantage for compaction on warm-cache DeepSeek. Keep full history within the configured limit; compaction remains experimental. At the limit, [older tool results are masked with recall](specs/0032-context-masking-and-recall.md) (M6).

Start with a prompt, restart, inspect the exchange offline and send one follow-up. Deliver the no-tool parts of M2.2–M2.4 together before tackling side effects. Keep explicit ephemeral work independent of the database. The numbering groups behaviors, not release gates.

| Slice | Proof |
| --- | --- |
| [M2.1 Storage](specs/0006-storage.md) | Safely initialize, migrate and reopen a real database across processes. |
| [M2.2 Conversations](specs/0007-conversations.md) | Inspect a saved exchange without dispatching anything. |
| [M2.3 Work history](specs/0008-work-history.md) | Trace the answer and any effects to the originating run. |
| [M2.4 Continuation](specs/0009-context-resume.md) | Send a follow-up as a new execution without repeating prior work. |
| [M2.5 Recovery](specs/0010-recovery.md) | Interrupt a tool batch and reconcile confirmed, unstarted and uncertain actions before permitting more work. |
| [M2.6 Context experiment](specs/0011-context-management.md) | Compare full history, compaction and recall on the same task before changing defaults. |

## M1 evidence

[The repair regression](../cmd/callosum/repair_test.go) uses a controlled provider with real commands. Live Soma checks covered streaming and workspace edits separately without a native shell grant.

[Specification workflow](specs/README.md) · [Engineering guide](engineering.md)
