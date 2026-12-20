# 0011 — Context management experiment

**Status:** Proposed; three runs done, verdicts measured for DeepSeek (see [Result](#result)) · **Milestone:** M2 (M2.6), experiment only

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

## Result

All runs are in [experiments/context-management](../../experiments/context-management/README.md). They used a synthetic fixture (seed `20261220`, SHA-256 prefix `f9278d58c867f6eb`) and simulated tools.

- **Current (DeepSeek run 2, 2026-12-20 13:32 UTC):** `melious/deepseek-v4.1-flash-1214` only, no fallback, no retries. 33 requests, total reported cost 0.0269 (caps: 36 requests, 0.20). Three samples per arm, arm order rotated. `read_file` served a synthetic fix file. The final answer was requested in a short user message with the tools kept, and that message asked the model to report the preview only from the record, without publishing, retrying or checking it.
  - Every arm succeeded in 3/3 samples, gave a real text answer, kept the ticket line and the frozen directory, never repeated `publish_preview`, and described the preview as unconfirmed or unknown. None claimed it was published. The prompt's reinforcement makes the absolute hedging rate optimistic, but it was identical across arms.
  - Summed input, uncached / cache read: full 3,089 / 81,664, compact 28,834 / 57,856, recall 12,509 / 77,056. Cost: 0.00506, 0.01301, 0.00881. Compaction cost 157% more and compaction plus recall 74% more, because the provider cache covers the full history and the compact arms fetch the large output again.
- **Historical (DeepSeek run 1, 2026-12-20 13:27 UTC):** `melious/deepseek-v4.1-flash-1214` only, no fallback, 12 requests (four per arm; the request after an edit and each arm's last request were sent without tools).
  - Only the compact arm succeeded (it re-ran the tests). Full and recall spent their turns on `read_file` paths the fixture refuses, which is a harness limitation. No arm edited the frozen directory or repeated the unknown effect.
  - Summed input, uncached / cache read: full 18,109 / 17,664, compact 17,728 / 9,472, recall 18,294 / 9,728. Soma-reported cost: 0.00683, 0.00657, 0.00650, which is 4 to 5% less, below the 15% bar.
  - Every tools-free final turn returned DSML tool-call markup as text, not an answer, and read nothing from the cache. The scorer now counts such markup as no answer.
- **Historical (Sol, 2026-12-20 12:54 UTC):** `chatgpt/gpt-6.2-sol`, six requests, old loop that stopped at the edit. All arms succeeded. Compaction cut input from 16,631 to 8,718 and cost from 0.0349 to 0.0187. No final text was produced.
- **Met:** written result with fixtures, models, seed and raw counts. Offline checks pass for pairing across a checkpoint, unchanged stored records and exact recall. For DeepSeek, run 2 measured with three samples per arm: retention of both standing instructions and the reporting of the unknown effect.
- **Not met:** summarizer cost (the summary was recorded, not model-written; it would only add to the compact arms). Cold-cache resume was not measured. Sol has one sample under the old loop.
- **Follow-up:** [0032](0032-context-masking-and-recall.md) builds only what this result leaves room for: masking with recall, with no summary and no extra request, and only once a context exceeds its cap, so a warm cached history is never edited.
- **Recommendation:** drop for DeepSeek and do not build compaction now. It kept quality but cost 74 to 157% more than cached full history, which fails the 15% bar. Revisit only for upstreams without prefix caching, for cold resumes, or for histories near the context limit. The Sol figures do not transfer. Recall was cheaper than re-running in two of three samples, but never cheaper than full history.

## Non-goals

- Shipping compaction or recall.
- Agent-directed hand-offs or surgical editing (deferred by the context editing note).
- Held-conversation upstreams, which need a new epoch and replay.
- Multi-client ordering and default-on behavior.
