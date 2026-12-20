# Should agents decide which history reaches the provider?

Research note, 2026-12-20. Independent opinion, no prototype. Question: beyond harness-triggered compaction, should a Callosum agent control which parts of its history are sent to the model provider?

Tags: **Doc** = vendor documentation, **Paper** = read as stated in Sources, **Axon** = sibling repository note, **Inference** = my reasoning. All web sources accessed 2026-12-20.

## Verdict

**Yes, but only in a narrow form, gated per model, and after one experiment.**

- Build **one model-callable operation at task boundaries**: the agent replaces everything before a chosen point with a hand-off it wrote itself, and names results to keep. Keep the automatic threshold path as a safety net.
- **Do not build free-form surgical editing** (delete or rewrite arbitrary messages) as a first-class feature. The one study that measures it finds small per-result drops roughly cost-neutral or negative, because each one invalidates the cache [P1].
- Treat it as a **cost and "no window to choose" feature, not a quality feature**. No source I read shows task success improving reliably; the best result is equal success at lower cost, on some models only [P1].
- Prefer, in this order: keep output from entering the context; delegate to a sub-execution whose trace never enters the parent; automatic masking with recall; model-written hand-off; surgical edits last.

## Evidence

**Model-decided compaction works for some frontier models, without training.** CTXAgent [P1] gives the model `compact_context(summary, keep_from, keep_ids)` and `curate_context(drop=[{id, note}])` plus one paragraph of guidance, and compares seven models with and without the tools on sessions of 35 to 212 turns, with billed cost by token class behind one proxy.
- Claude Opus 5.5 and GPT-6.1 Sol cut session cost by 16 to 58% with scores within a few percent. Opus compacted three to four times per session, at task boundaries, at 50k to 80k tokens, with 1k to 2k-token hand-offs.
- Against Claude Code on the same model, cost was 34% below its 200k configuration and 49% below its default, at about the same number of requests.
- Sonnet 5.5 used the tools in one session of three. Haiku 5.5 and Muse Wonder never compacted; their curate calls saved a few thousand tokens and broke the cache each time (cost ratio 0.99 and 1.20).
- Fable 5.1 kept its context small but saved about 0% at list price, because its cache reads cost a fortieth of input. It lost 11% of score on the hard sessions. Astra 6 lost 5 of 80 SciCode steps.
- Sol wrote hand-offs so long that output tokens rose up to five times; on the 212-turn session it cost $26.29 against Codex's $12.14.
- Limits the authors state: three seeds, success differences not significant, retention probes at ceiling, unoptimized prompt, vendor CLI and model confounded. Preprint from one group.

**Trained variants point the same way but do not transfer directly.** Context-Folding (branch into a sub-trajectory, return a summary) matches or beats ReAct with an active context ten times smaller, using reinforcement learning [P2]. Context as a Tool reaches 57.6% on SWE-bench Verified with a model trained to compress at milestones [P3]. Both train the model; Callosum would prompt one. Abstracts only.

**Open-weight models needed scaffolding.** P1 summarizes SelfCompact as finding that such models do not recognize degraded context unprompted and need a rubric, gates and a forced backstop. Not read first-hand.

**Shipped practice.** The opencode DCP plugin exposes a model-callable `compress` over contiguous ranges, never modifies stored history, and batches deduplication into the same call "so prompt cache is only impacted alongside compression" [S5]. Anthropic recommends on-demand compaction "wherever it is available", where the application decides when [S3]. That is the primitive a model-decided policy sits on.

**Cheap automatic masking is a strong baseline.** Observation masking matched LLM summarization on solve rate at about half the raw cost on SWE-bench Verified, without modelling the cache [A1, citing Lindenbauer et al.]. Any agent-directed scheme has to beat that, not append-only.

## Caching

Rules (Doc): a change invalidates the cache from that point on; Anthropic tool-result clearing "invalidates cached prompt prefixes", so "clear enough tokens to make the cache invalidation worthwhile" [S1]. Anthropic reads cost 0.1x base input (less on some models), 5-minute writes 1.25x, default lifetime 5 minutes refreshed on use [S2]. OpenAI defaults to 30 minutes on current models and matches on prefix [S4].

Break-even (Inference). Removing `D` tokens at a point with `S` tokens remaining after it costs a one-time re-write of `S` and saves `D` cached reads per later request:

```
requests to break even = S * (write - read) / (D * read)
  read 0.1x:   11.5 * S/D
  read 0.05x:  24   * S/D
  read 0.025x: 49   * S/D
```

Consequences:
- Cutting a large prefix and keeping a short tail (`S/D` small) pays back within a few requests. Removing one result deep in history (`S/D` large) rarely does. This matches P1: hand-offs saved, curate calls did not.
- The cheaper cached reads get, the weaker the cost case. P1's Fable result is this effect. Callosum's primary models through Soma decide the outcome.
- After the cache has expired (user idle past the lifetime), an edit costs nothing extra. That is the best moment for automatic cleanup and needs no model decision.
- Window occupancy is not helped by cache hits [A2], so editing still buys capacity when it does not buy money.
- On models with preserved thinking, client-side edits to earlier turns can invalidate thinking blocks in every later assistant turn; server-side editing does not [S1]. A hand-off that drops whole early turns is safer than editing inside them.

## Concurrent executions

Callosum allows several clients to direct one execution and one runtime to own it [L1]. Requirements that follow (Inference unless tagged):

1. **An edit is an event, not a mutation.** Durable history stays append-only; the edit changes only the model view, as Axon's collapse and compaction entries do [A2]. Clients keep seeing the full transcript.
2. **The owning runtime orders it.** Apply at the request-build boundary, never to a request in flight. Retries reuse the request already built [A3].
3. **Input that arrives during the edit lands after it.** A client's queued message or a finishing background job must not be swallowed by a hand-off written before it arrived. Axon delivers queued input after context maintenance [A2]; keep that order.
4. **References must survive.** Running background jobs, pending tool calls, open sub-executions and standing user instructions cannot be dropped. P1 cites work finding side constraints surviving compaction about 17% of the time; the runtime should carry these mechanically rather than trust the summary.
5. **Forks snapshot.** A sub-execution forked from the parent's context keeps the view from fork time; a later parent edit must not rewrite it. Parallel forks only share a cache once the first response has started [S2].
6. **Held conversations.** When the provider holds the conversation (Soma's Claude Code upstream), an edit cannot reach it without a new epoch and replay; Axon skips collapse there [A2, A3]. Agent-directed editing is unavailable or expensive on that path.
7. **Another human may want what the agent dropped.** A second client asking about an archived span forces a recall. Keep handles, as P1 and Axon do.

## Risks

- **Model-dependent.** Same prompt, behaviors from never to too often [P1]. Needs a per-model switch and a default of off.
- **Self-inflicted loss.** The agent drops what it later needs and does not know it existed. Mitigation: handle index in the hand-off, mechanical carry of rules and live references.
- **Cost regressions.** Over-frequent cuts, long hand-offs, or cheap cached reads erase the gain [P1].
- **Another tool and prompt paragraph** in every request, plus a decision the model must keep making.
- **Evidence is thin.** One preprint with three seeds carries the prompt-only case.

## Alternatives

| Alternative | Cache effect | Evidence | Opinion |
|---|---|---|---|
| Keep output out (bounded results, scripted filtering) | None | Vendor measurements [A1] | Do first |
| Sub-execution returns a summary | None in parent | Folding, trained [P2]; vendor practice [A1] | Do; this is forward-looking context control without rewrites |
| Automatic masking with recall | One invalidation per batch | Controlled study [A1] | Keep as baseline and safety net |
| Threshold compaction | One invalidation, extra summary call | Standard | Keep as backstop |
| Model-written hand-off at boundaries | One invalidation, no summarizer call | P1 | Build behind a flag after the experiment |
| Surgical per-message edits | Invalidation per call | Neutral to negative [P1] | Do not build |
| Server-side editing or compaction | Provider-managed, protects thinking [S1, S3] | Doc | Adapter-level option only; conflicts with provider independence |

## Decisive experiment

One question: on the model Callosum runs most through Soma, does a model-called hand-off lower billed cost at equal task success, against automatic masking plus threshold compaction?

- **Arms.** (A) masking and threshold compaction only; (B) A plus the hand-off tool and one paragraph of guidance; optional (C) B plus curate, to confirm it should be left out.
- **Workload.** P1's released benchmark sessions (mixed-dependency family), which plant facts, ephemeral observations and standing rules between coding tasks [P1]. At least three seeds per arm, same script across arms.
- **Measure.** Billed cost by token class (uncached, cache write, cache read, output), task success, rule adherence, recall calls, hand-off count and size, peak context.
- **Precondition.** Soma must report cache counters as present or absent; Axon's audit found that missing counters can read as zero [A3]. Without that the cost result is not interpretable.
- **Adopt** if B costs at least 15% less than A on every seed with success and rule adherence inside A's seed spread.
- **Reject** if the model skips the tool in two of three sessions, cost is within 10%, or any standing rule or live reference is lost.
- Exclude the held-conversation upstream, or run it as a separate arm.

## Not verified

- P2 and P3 beyond their abstracts; SelfCompact and the other papers P1 cites.
- Any measurement on Callosum or Axon. I found no data on how often Axon's `context_recall` is used, but searched only some of its research notes.
- Current cache prices for the specific models behind Soma.

## Sources

Local:
- [L1] `docs/adr/0003-execution-ownership.md`, `README.md` in this repository.
- [A1] Axon `docs/research/context-management.md` (2026-11-13), sections 2.1 to 2.5.
- [A2] Axon `docs/research/long-session-efficiency.md` (commit `768f9fa`).
- [A3] Axon `docs/research/prompt-cache.md`.

Vendor documentation:
- [S1] Anthropic, "Context editing", https://platform.claude.com/docs/en/build-with-claude/context-editing (first 50 KB read).
- [S2] Anthropic, "Prompt caching", https://platform.claude.com/docs/en/build-with-claude/prompt-caching (first 50 KB read).
- [S3] Anthropic, "Compaction" overview, https://platform.claude.com/docs/en/build-with-claude/compaction
- [S4] OpenAI, "Prompt caching", https://developers.openai.com/api/docs/guides/prompt-caching (first 50 KB read).
- [S5] opencode Dynamic Context Pruning README, https://github.com/Opencode-DCP/opencode-dynamic-context-pruning

Papers:
- [P1] Busch et al., "CTXAgent: Self-Controlled Context Management of LLM Agents", arXiv:2610.34425v1. Sections 1 to 6 read in full; appendix and figures not read. https://arxiv.org/abs/2610.34425
- [P2] Sun et al., "Scaling Long-Horizon LLM Agent via Context-Folding", arXiv:2510.11967. Abstract only.
- [P3] Liu et al., "Context as a Tool: Context Management for Long-Horizon SWE-Agents", arXiv:2512.22087. Abstract only.
