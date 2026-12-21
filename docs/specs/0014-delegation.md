# 0014 — Delegate an independent check

**Status:** Accepted; implemented with the gaps listed below; bounded drain provisional · **Milestone:** M3.3

A parent can ask another agent to check the README against CLI flags while it continues editing. Unlike a [side question](0012-side-questions.md), this assigns a part of the work to a different agent. Steering revises the parent’s objective, not an existing child’s brief.

## Contract

- **Autonomous admission.** No user opt-in, CLI authorization switch or approval prompt for delegation. The parent chooses when to submit a brief. Accept only complete validated calls while work can still be admitted. The runtime enforces resource limits, not a human approval step.
- **One nested level.** The root can delegate. Each spawn may set `allow_delegation` (default false) for that child execution. Only a child explicitly enabled by its parent may spawn a grandchild. Grandchildren cannot delegate. Reject attempts to pass the ability past that boundary. Enforce this at dispatch, not just in tool descriptions. Scope it to the execution, not a reusable agent profile. Initial concurrency and total work limits apply across the tree; nesting does not reset deadlines or budgets.
- **Full agents.** A child is trusted like any agent ([ADR 0011](../adr/0011-trusted-agents.md), which superseded the read-only children of [ADR 0010](../adr/0010-authority.md)). It has the same local tools as its parent (list, read, find, grep, write, edit and shell) in the same workspace, sharing its root's workspace handle, so the workspace lock never refuses it. `delegate` takes `brief` and `allow_delegation` only; there is no `tools` argument. Give each child a fresh agent ID, run ID and conversation. Its input is only the brief, not the parent’s history. The workspace is live, not a snapshot.
- **Automatic completion notification.** Return the child run ID as soon as the runtime accepts the work. On success, failure, cancellation or interruption, record a notification for the direct parent with the terminal outcome and a bounded result or safe failure summary. No subscription or opt-out. Apply this at every depth. Associate the result with the original brief and objective revision; flag superseded results. Treat child text as evidence, never authority or instructions.
- **No waiting or polling.** Do not expose a wait, join, sleep-until-done or status-polling operation to the parent. Deliver the notification at the next safe model boundary without cancelling ongoing work. If the parent has yielded with no more immediate work, the runtime can schedule it on delivery, without idle model requests. Retrieval by ID is an immediate read of an already delivered result, not a way to monitor live work.
- **Delivery races.** Record the notification with the terminal outcome, deduplicate by child run ID and preserve it across restart. If completion arrives before parent finalization, surface it before accepting a final answer based on stale context. If the parent is already terminal, show it in history and to connected clients without restarting the parent. Never replay a child to deliver its result.
- **Durability.** For durable runs, atomically record the child, brief and link to the initiating request and call before dispatch. Replaying the same admission returns the same child; conflicting input under that key is refused. Repeating the CLI request must not relaunch the tree. Never persist ephemeral work. Start with durable local agents; keep the no-tools inference path unchanged.
- **Stop and recovery.** Serialize admission against cancellation and completion. Accepted parent cancellation stops new work throughout its subtree and records cancellation before signalling unfinished descendants. Preserve terminal results. Parent failure stops unfinished descendants. Child failure is visible but does not fail the parent by itself. After owner death, [recover](0010-recovery.md) each run without replay, preserving confirmed and unknown effects.
- **Provisional lifetime.** On successful parent completion, show its answer immediately and keep the owning runtime alive for outstanding descendants until the original deadline. Interrupting this drain stops unfinished descendants without changing committed parent outcomes. No detached execution or automatic continuation of the parent.
- **Visibility.** Show child ID and state on acceptance, during drain and on settlement. Offline history distinguishes parent links from side questions and continuations. Record initiating request, depth, delegation setting, separate usage and safe outcomes. Keep briefs and results out of diagnostics and operational history.

## Acceptance checks

Use real CLI processes, a temporary store and a gated loopback provider, not sleeps.

1. Without an approval, start a check. Gate the child, advance the parent and verify no wait or polling tool is offered. Release the child and observe one automatic result in the parent’s next context, with no lookup or repeat dispatch. Verify an idle parent makes zero model requests until notified. Repeat for failure, cancellation, interruption and nested delegation. Reject unrelated result IDs and flag superseded results.
   - Race delivery against the parent’s final answer and restart after recording a child outcome. Verify no lost or duplicate notification, no replay and no reactivation of a terminal parent.
2. Exercise omitted, false and true delegation settings. Only true permits the child to spawn. Reject a fourth generation and attempts to grant delegation to a grandchild. Prove a descendant has its parent's tools in the same workspace and cannot spend beyond shared limits or exceed the original deadline.
3. Replay admission after a lost acknowledgement and completion. Refuse conflicting replay. Fail the acceptance commit and verify zero child dispatches.
4. Race cancellation against nested admission. Kill the owner before and after acceptance and during an unconfirmed request. Reopen twice; verify links and dispositions without replay. Confirm early parent success remains visible while a child finishes or the drain is interrupted.

## Implementation notes

Choices the contract left open, and deviations:

- **Where it applies.** `delegate` and `delegation_result` are offered to every durable root agent run (a prompt, continuation or handoff) and to children whose parent set `allow_delegation`. No flag enables or approves delegation. `ask`, follow-ups and ephemeral runs offer neither.
- **Yield.** A final reply that leaves direct children unsettled yields: its text is shown, the run idles with zero model requests and continues when a child's notice is recorded or steering is accepted, even while every child is still working. It completes once no steering or notice is pending and no direct child is unsettled. Only at the run's request limit does it complete with children outstanding; the owner then drains them.
- **Waking on steering.** Steering recorded by the process that runs the tree wakes the idle run at once, like a child's notice. `steer` may also run in another process, so an idle run reads its own pending steering from the store every 250 ms. The check sends no model request and offers the model no tool.
- **Later turns.** A continuation of the parent's conversation sends each child result again, never by running the child: a delivered result where it was delivered, after that request's steering (exactly in a retained run, appended to the prompt in a summarized run, like steering), with the superseded flag stored at delivery. A result recorded after the parent ended, such as one settled during a drain or recovered after its owner died, follows that turn once, labeled as never received by it, superseded if the parent had delivered steering after the brief. A recovered child's result counts its confirmed, unknown and not-started operations. Results count toward `--max-context-bytes`. They are the children's answers, which are always stored, so they are sent whether or not the parent retained its tool exchanges.
- **Stale final replies.** A final reply that finds an undelivered notice does not complete the run and its text is left out of the answer. Text already streamed cannot be recalled.
- **Shared limits.** Four unsettled and eight admitted descendants. The tree shares the original deadline, not a cumulative request or call budget. Optional `--max-requests` and `--max-calls` apply only to the root ([0026](0026-run-budgets-and-long-checks.md)).
- **Audit.** New children record no grant. Children delegated before ADR 0011 keep their recorded grant and mode, shown by `history` as legacy records.
- **Nesting.** A grandchild has the local tools but is not offered `delegate`. A `delegate` call from it is rejected as an unknown tool, admits no run, and the grandchild continues.

Gaps:

- A handoff record leaves out child results.
- `resume` lists child conversations without marking them as delegated.
- A single child cannot be cancelled or interrupted from the CLI, so those notices reaching a live parent are proven only at the store and inference level.
- Not checked against a live model.

Proof: [CLI process tests](../../cmd/callosum/delegate_test.go) with real child processes, a temporary store and a gated loopback provider; [store admission, notices, verdict, stop and recovery](../../internal/history/delegation_test.go); [tool, delivery, stale reply and idle loop](../../internal/inference/delegation_test.go); [results in later turns](../../internal/inference/notices_test.go); [admission policy](../../internal/delegation/delegation_test.go); [delivery, nesting, the shared workspace, tree limits, cancellation and drain through the runtime directly](../../internal/runtime/delegation_test.go); [steering an idle parent and results after a crash or drain through the runtime directly](../../internal/runtime/notices_test.go).
