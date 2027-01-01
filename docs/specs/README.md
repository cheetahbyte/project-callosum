# Capability Specifications

Active behavioral contracts for Callosum, consolidated into five domain specs. Historical and retired specs (former SwiftUI/iPhone/MyGo clients, retired home server, legacy interactive terminal, superseded markdown memory) live in git history.

| Spec | Scope |
| --- | --- |
| [Runtime](runtime.md) | Model inference, agent loop, observability, recovery, live control (steering, queues, side chats, delegation, interactive questions), configuration, models, guidance, skills, automation, background jobs, external triggers, proof of finished work |
| [Storage & Tools](storage-and-tools.md) | SQLite storage, conversations, work history, continuation, context headroom/handoff/masking/recall/checkpoints, feedback journal, local tools, Code Mode, MCP servers, attachments & reply files |
| [Hosting & Computers](hosting-and-computers.md) | Local socket host, remote paired clients, device onboarding, managed hosting, background services, public Go client, paired Computers, parallel checkouts, checkout review & automatic cleanup |
| [Assistants & Projects](assistants-and-projects.md) | Persistent assistants, `SOUL.md`/`MEMORY.md`/`avatar.json`, responsibilities, check-ins, recurring schedules, cross-project orchestration, peer messaging, projects & coding sessions |
| [Clients](clients.md) | One-shot CLI, Axon terminal cutover & slash commands, web interface, cross-runtime review & continuation |

## Workflow

1. **Ground in evidence.** Read relevant [decisions](../adr/) and [research](../research/). Check owning source, failure tests, and reversals before proposing changes.
2. **Propose the smallest end-to-end behavior.** Add or update a **Proposed** section in the matching domain spec covering user outcome, constraints, visible progress, failure/cancellation, non-goals, and reproducible acceptance checks.
3. **Resolve consequential choices.** Ask only about meaningful trade-offs, with a recommendation and a concrete example where alternatives differ. Record resolutions before marking **Accepted**.
4. **Slice and plan.** Split accepted work into independently verifiable slices. For multi-agent work, record file ownership, dependencies, and checks in `docs/plans/`.
5. **Verify and record proof.** Implement test-first against controlled fixtures (keep paid live-model evaluations separate from local checks), verify the integrated result, and record any meaningful divergences.

Specs describe behavior, not package layouts. Keep the planning horizon to the [current milestone](../roadmap.md).
