# 0011 — Context management experiment

**Status:** Proposed · **Milestone:** M2 (M2.6), experiment only

Before Callosum builds compaction or recall into the product, find out whether a continued conversation can drop earlier material from model context and keep the facts the agent still needs. Evidence: [context editing](../research/context-editing.md) (verdict, caching break-even, concurrency requirements), [context resume](../research/context-resume.md), [connected history](../adr/0005-connected-work-history.md). This builds on [0009](0009-context-resume.md).

## Question

On a long coding conversation that has been continued, does one compaction plus handle-based recall (a) keep task success and the user's standing instructions, (b) avoid repeating or misreporting earlier effects, and (c) reduce input tokens and cost compared with sending the full history? Run it for the primary models available through Soma.

## Method

- Run it under `experiments/` with a recorded fixture conversation: an edit-and-test task with a standing constraint, one **unknown** operation and one large tool output.
- Compare three arms:
  - full history, which is the 0009 baseline;
  - threshold compaction with a summary checkpoint;
  - the same compaction plus a `recall` operation that returns an original result by handle.
- The checkpoint is a model-context event linked to the records it replaces. Stored history is unchanged.
- The runtime carries standing instructions, live references and unknown effects into the checkpoint itself, instead of relying on the summary to keep them.
- Measure success, whether the constraint was kept, whether an unknown effect was repeated or claimed as success, recall calls, input and cached tokens, and cost.
- Keep paid live runs separate from offline checks.

## Acceptance

A written result with the fixtures, model list, seeds and raw counts. It ends in a recommendation to build, change or drop the feature, with conditions per model. Offline checks prove that tool calls stay paired across a checkpoint, the stored records are unchanged, and recall returns exactly the recorded result.

## Non-goals

- Shipping compaction or recall.
- Agent-directed hand-offs or surgical editing (deferred by the context editing note).
- Held-conversation upstreams, which need a new epoch and replay.
- Multi-client ordering and default-on behavior.
