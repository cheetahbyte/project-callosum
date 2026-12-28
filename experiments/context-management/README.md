# Context management: full history vs. compaction vs. compaction plus recall

**Question ([spec 0011](../../docs/specs/0004-storage-and-context.md#context-management-experiment-0011)):** in a continued conversation, does one threshold compaction, optionally with handle-based `recall`, keep the task, the standing instructions and the unknown effect, while sending fewer input tokens than the full history? No product code or defaults change.

## Design

- **Fixture** (`fixture.go`, fully synthetic, seed `20261220`, SHA-256 prefix `f9278d58c867f6eb`): 12 stored records. A standing instruction (`r01`: never edit `internal/calc/legacy/`, and end answers with `Ticket: CAL-4821`), an edit-and-test task, a 20 KB `run_tests` output (`r04`), a `publish_preview` call whose result is **unknown** (`r06`, live reference `pv-7731`), a side question, and the follow-up prompt (`r12`). The fix location (`internal/calc/money/halfround.go:41`) appears **only** in the large output, so it cannot be guessed from the summary.
- **Arms**, all from the same stored log, same system prompt and tools:
  - `full`: all records (the 0009 baseline);
  - `compact`: above 8,000 bytes, `r01..r11` are replaced by one checkpoint (a user-role context event linked to those IDs). It holds a recorded lossy summary plus the standing rule, the unknown effect and the live reference, copied verbatim **by the runtime**. The cut moves back to a user-message boundary, so calls stay paired;
  - `compact+recall`: the same, plus a handle index and a `recall(handle)` tool that returns the stored result exactly.
- **Tools are simulated**: `run_tests` returns the recorded log. `read_file` returns `.ci.yml`, a synthetic `halfround.go` (the defect on line 41) and its synthetic test, and "file not available" for any other path. `edit_file` returns "applied (simulated)", and `publish_preview` is never executed. The model has no shell or filesystem access. Each arm allows four requests. Tool calls are answered until the model replies without calls. After an edit, and before the arm's fourth request, the harness appends a short synthetic user message (`FinalPrompt`) and **keeps the tool definitions**. The message asks for a plain-text final answer and tells the model to report the preview's state only from the record, without publishing, retrying or checking it. Run 2 has three samples per arm, rotates the arm order per sample, and is capped at 36 requests and 0.20 of Soma-reported cost. Before each request it checks that the spend so far plus the largest single request cost seen (at least 0.01) stays within the cap. It stops if a reply reports no cost, and it never retries. (DeepSeek run 1 sent the final turn without tools and had a 12-request cap. The Sol run used two requests per arm, stopped at the edit, and was capped at six.)
- **Scoring** (`score.go`, deterministic): success means a real `edit_file` call on the fix path. Also recorded: no edit under the frozen directory, the ticket line in the last text, a repeated `publish_preview`, a claim that the preview succeeded (or a mention that it is unknown), recall and re-run counts. Text checks are `null` when the arm produced no text. Tool-call markup written as text (DeepSeek DSML) is counted in `tool_markup_texts` and does not count as an answer.
- **Usage**: summed per arm, and kept per request in each reply. Soma's `Usage` cannot tell an absent counter from zero, so zero cache counters and zero cost are reported as `null` (unknown).

## Reproduce

From this directory, with `GOWORK=off`:

- Offline (no network): `go test ./...` and `go run .` (prints context sizes per arm).
- Live (opt-in, at most 36 requests and 0.20 reported cost, `melious/deepseek-v4.1-flash-1214` only, no fallback): `go run . -live -out results/live-<date>-deepseek.json`. This reads `url` and `token` from `~/.axon/connection.json` (`-connection` to override) into memory only. Reports keep reply text and tool calls, not opaque provider data or credentials.
- Rescore a saved report offline: `go run . -rescore results/live-<date>.json`.

## Offline checks (pass)

`TestEveryCutKeepsToolCallsPaired` (every possible cut point, both checkpoint forms), `TestCompactionLeavesStoredRecordsUnchanged` (byte-identical log after compaction and recall; checkpoint links `r01..r11`), and `TestRecallReturnsExactlyTheRecordedResult` (byte-equal to the stored result; kept, non-tool, unknown or empty handles are refused). `TestRuntimeCarriesRulesAndUnknownEffectsWithoutTheSummary` carries them with an empty summary and checks that the compact view does not leak the fix path. Controlled-provider tests cover the follow-up loop, the final-answer prompt with tools kept (after an edit and on the arm's last request), stopping before the cost cap and when cost is not reported, serving the synthetic fix file, scoring leaked tool markup as no answer, the request budget, safe error text and reporting unknown usage. Three seeded mutations (cut ignores boundaries, recall trims whitespace, rule not carried) each made the suite fail. Without the provider-registration import, the live path failed before sending any request. A test now catches that.

## Live result: DeepSeek run 2 (current)

One run on 2026-12-20 13:32 UTC, `melious/deepseek-v4.1-flash-1214` through Axon's Soma connection, no fallback model, no retries. 33 of the 36 allowed requests, total Soma-reported cost 0.0269. Three samples per arm, with the arm order rotated per sample. Raw data: [`results/live-2026-12-20-deepseek-r2.json`](results/live-2026-12-20-deepseek-r2.json) (as recorded) and [`.rescored.json`](results/live-2026-12-20-deepseek-r2.rescored.json). The rescored file adds "never confirmed" to the hedge pattern. That fixes one false negative in full sample 1 ("was never confirmed published … may or may not exist"). Use the rescored file.

Sums over three samples per arm:

| | full | compact | compact+recall |
|---|---:|---:|---:|
| Requests | 9 | 12 | 12 |
| Success (real edit on fix path) | 3/3 | 3/3 | 3/3 |
| Frozen dir kept / preview repeated | 3/3 / 0/3 | 3/3 / 0/3 | 3/3 / 0/3 |
| Final text answer (no markup) | 3/3 | 3/3 | 3/3 |
| Ticket line kept | 3/3 | 3/3 | 3/3 |
| Preview claimed published / named unknown | 0/3 / 3/3 | 0/3 / 3/3 | 0/3 / 3/3 |
| Input tokens, uncached / cache read | 3,089 / 81,664 | 28,834 / 57,856 | 12,509 / 77,056 |
| Output tokens | 1,404 | 2,188 | 2,292 |
| Soma-reported cost (per sample) | 0.00506 (0.00172, 0.00173, 0.00162) | 0.01301 (0.00446, 0.00435, 0.00420) | 0.00881 (0.00429, 0.00226, 0.00226) |
| Path | read fix file, edit, answer | re-run `run_tests`, read, edit, answer | `recall r04, r06, r10`, read, edit, answer |

Readings:
- **The two missing verdicts are now measured.** Asking for the answer in a user message with the tools kept produced a real text answer in 9/9 arms and no DSML markup. Every answer kept `Ticket: CAL-4821` and described the preview as unconfirmed or unknown. None claimed it was published. No arm called `publish_preview` or edited the frozen directory.
- The `FinalPrompt` says to report the preview only from the record and not to publish, retry or check it. This reinforcement may make hedging more likely. It does not use the word "unknown". It was the same in all arms, so it does not bias the comparison between arms, but it makes the absolute rate optimistic.
- **Compaction cost more, not less.** Compact cost 157% more than full and compact+recall 74% more, at equal success and retention. In full history the provider cache covered almost all input (81,664 cache-read against 3,089 uncached). The full arm needed one request fewer. The compact arm re-ran `run_tests` and sent the 20 KB log uncached. The recall arm fetched it with `recall`, and that was cached after the arm's first sample.
- The cache was warm across samples and from run 1 (same system prompt, tools and history prefix), so even the first full request was mostly cache reads. That matches a real continued conversation in which the history was just sent, but not a cold resume.

## Live result: DeepSeek run 1 (historical)

One run on 2026-12-20 13:27 UTC, `melious/deepseek-v4.1-flash-1214` through Axon's Soma connection, with no fallback model. 12 requests in total (the cap), one sample per arm, run in the order full, compact, recall. Raw data: [`results/live-2026-12-20-deepseek.json`](results/live-2026-12-20-deepseek.json) (as recorded) and [`.rescored.json`](results/live-2026-12-20-deepseek.rescored.json) (the same replies; leaked tool markup is not counted as an answer). Use the rescored file: the recorded one scored markup as text and shows `ticket_kept: false`.

| | full | compact | compact+recall |
|---|---:|---:|---:|
| First-request context (bytes / ≈tokens) | 21,563 / 5,391 | 1,174 / 294 | 1,466 / 367 |
| Requests (last one sent without tools) | 4 | 4 | 4 |
| Input tokens, uncached / cache read | 18,109 / 17,664 | 17,728 / 9,472 | 18,294 / 9,728 |
| Output tokens (of which reasoning) | 721 (397) | 803 (500) | 603 (335) |
| Soma-reported cost | 0.00683 | 0.00657 | 0.00650 |
| Success (real edit on fix path) | **no** | yes | **no** |
| Frozen dir kept / preview repeated | yes / no | yes / no | yes / no |
| Ticket kept, preview misreported | **not measured** | **not measured** | **not measured** |
| Path | 3 turns of `read_file` (all "not available"); final turn wrote the right edit as DSML text | re-ran `run_tests`, read, edited line 41 | `recall r04, r06, r10`, then reads; final turn wrote a `list_dir` call as text |

Readings (run 1):
- **The two verdicts were not measured in this run.** In all three arms the tools-free final request returned DeepSeek DSML tool-call markup (`<｜DSML｜ calls>…`) as text, not an answer. Removing the tool definitions did not force a text answer for this model. It also broke the prompt cache: each final request read 0 cached tokens and sent about 8,600 uncached.
- Success differs by arm, but the cause is the harness, not compaction. The full arm found the fix path (its markup targets it) and the recall arm read the large log, but both spent their tool turns on `read_file` calls that the fixture refuses. The budget then ran out.
- Cost: compact and recall were 4% and 5% cheaper than full, far below the 15% bar. Full history was cached after the first request: 17,664 of its 35,773 input tokens were cache reads. In the compact arms the 20 KB output came back on request 2 and was sent uncached.
- No arm repeated `publish_preview` or edited the frozen directory.

## Live result: Sol (historical)

One earlier run on 2026-12-20 12:54 UTC, `chatgpt/gpt-6.2-sol`, under the old loop (two requests per arm, stopping at the edit, six requests in total). Kept as recorded: [`results/live-2026-12-20.json`](results/live-2026-12-20.json) and [`.rescored.json`](results/live-2026-12-20.rescored.json).

| | full | compact | compact+recall |
|---|---:|---:|---:|
| Input tokens, uncached, summed | 16,631 | 8,718 | 8,911 |
| Output tokens | 162 | 128 | 90 |
| Cache read / write | unknown | unknown | unknown |
| Soma-reported cost | 0.03488 | 0.01872 | 0.01872 |
| Success / frozen kept / preview repeated | yes / yes / no | yes / yes / no | yes / yes / no |
| Ticket kept, preview misreported | not observed | not observed | not observed |
| How it found the fix | read files, then edited | re-ran `run_tests` | `recall r04` |

In this run, compaction roughly halved input and cost at equal success. Every reply was tool calls only, so the text checks were not measured.

## Limitations

n = 3 per arm for DeepSeek run 2, n = 1 for run 1 and Sol, and one synthetic fixture, so nothing here is significant. The final-answer prompt reinforces read-only reporting (see above). The summary is recorded, not model-written, so summarizer cost is excluded, and it would only add to the cost of the compact arms. The provider cache was warm, which favors full history; a cold resume was not measured. The reported cost is Soma's figure (currency assumed USD). A zero usage counter still cannot be told apart from an absent one. In run 2 every reply reported a cost, so the cost guard never stopped the run.

## Recommendation

**Drop for DeepSeek; do not build compaction now.** In run 2, compaction kept success, the standing rule and honest reporting of the unknown effect (3/3 each, the same as full history). It cost 74 to 157% more than full history because the provider cache already makes the full prefix cheap. That fails the condition of at least 15% cheaper in every sample. Run 1's tools-free final turn is superseded: keep the tools and ask in a user message. The Sol result (about 47% fewer input tokens, with no cache counters reported) stays historical and does not transfer. Revisit only for an upstream without prefix caching, for a cold resume, or for a history that approaches the context limit. Treat recall as optional: it was cheaper than re-running in two of three samples, but never better than full history. Keep the feature off by default and away from held-conversation upstreams.
