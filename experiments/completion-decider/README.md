# Completion decider: is this work really done?

**Question:** when an agent says it is done, can a model decide from the diff and the checks recorded by the runtime whether every criterion is met? Does a decision model (Perplexity Decider, Jev) beat DeepSeek, which we already use? No product code changes.

**Status:** DeepSeek and Perplexity Decider v1.3 are measured on synthetic cases and on real Callosum specs. Decider v1.2 and Jev are not measured.

## Design

- **Cases** (`tasks.go`, `subtle.go`, `cases.go`): 10 synthetic coding tasks with 9 versions each, 90 in total. Two versions are finished (20 cases), seven are not (70): missing change, missing evidence, weakened test, stale check, failed check, subtle bug, and evidence that shows something else. The final answer claims success in every version and is identical except for the added caveat, so its tone gives nothing away.
- **Questions:** one yes/no probability for all criteria together and one per criterion, in the same request. `weakest_criterion` reads the lowest of the four.
- **Rules first:** a failed or stale check rejects the work without a model. The report shows results with and without this.
- **Main measure:** false accepts, meaning unfinished work that is accepted. `held-out` picks the threshold for each task from the other nine.

## Reproduce

From this directory, with `GOWORK=off`:

- Offline: `go test ./...` and `go run .`
- DeepSeek through Soma (`~/.axon/connection.json`): `go run . -judge soma -out results/NAME.json`
- Decision models: `go run . -judge openrouter:perplexity/pplx-decider-v1.2`, `openrouter:typesafe/jev-1.14`, `openrouter:typesafe/jev-1.16` or `perplexity:pplx-decider-v1.3`
- Free Decider: `go run . -judge openrouter:perplexity/pplx-decider-v1.3:free -every 2s -out results/NAME.json`

A run sends 90 requests, five at a time, without retries, and stops after the group in which the reported cost reaches 0.25. With `-every`, requests go one at a time and a 429 is retried up to 7 times; the report counts those attempts, and latency covers only the last one. For `perplexity:`, cost is computed from the v1.3 price of 0.02 per million input tokens.

## Baseline: DeepSeek (2026-12-24)

`melious/deepseek-v4.1-flash-1214`, three runs, fixture `29e0b0e89b8b0981`, no errors. Overall question, threshold 0.5:

| | Run 1 | Run 2 | Run 3 |
|---|---:|---:|---:|
| False accepts, model alone | 10/70 | 11/70 | 10/70 |
| False accepts, rules first | 0/70 | 0/70 | 0/70 |
| Finished work accepted | 20/20 | 20/20 | 20/20 |
| AUC, model alone | 0.971 | 0.963 | 0.947 |
| Median latency | 1540 ms | 1299 ms | 1298 ms |
| Reported cost | 0.112 | 0.093 | 0.091 |

- Alone, the model accepted all 10 stale checks in every run, although the state said that files changed afterwards and the question said such evidence does not count. The one other false accept was a failed check at exactly 0.5.
- With the rules, it caught every missing change, missing evidence, weakened test, subtle bug and mismatched evidence.
- 0 of 70 still allows a true false-accept rate of up to about 5% (95% interval) on cases like these. The runs repeat the same cases, so they do not narrow it.

## Decider v1.3 (2026-12-25)

`perplexity/pplx-decider-v1.3:free` on OpenRouter (served as `pplx-decider-v1.3-20261112`), three runs, same fixture, no errors. Overall question, threshold 0.5:

| | Run 1 | Run 2 | Run 3 |
|---|---:|---:|---:|
| False accepts, model alone | 7/70 | 7/70 | 7/70 |
| False accepts, rules first | 4/70 | 4/70 | 4/70 |
| Finished work accepted | 20/20 | 20/20 | 20/20 |
| AUC, model alone | 0.996 | 0.995 | 0.996 |
| Median latency | 247 ms | 263 ms | 248 ms |
| Rate-limited attempts | 34 | 38 | 30 |

- With the rules, the same four cases pass every time: the subtle bug and the mismatched evidence in `retry-webhook` and `backup-prune`. DeepSeek scored all four at 0.10 or lower.
- It accepted 3 of 10 stale checks alone, against 10 of 10 for DeepSeek.
- A higher threshold helps but does not fix it. Finished work scored at least 0.89, three of the four misses 0.56 to 0.74, and the `retry-webhook` bug 0.95 to 0.98. Thresholds picked on the other tasks (`held-out`) left 1/70 false accepts but accepted only 13 to 14 of 20 finished cases.
- The free endpoint refused about a quarter of all attempts with 429, even one at a time. Its latency and limits may differ from the paid model.

## Evidence only (rescored 2026-12-25)

After seeing the results, we decided that finding bugs is not the decider's job: tests and review do that. The decider only judges whether the evidence covers what was asked. This table rescores the saved runs without the subtle bugs, and without the failed and stale checks that the rules handle. That leaves 40 unfinished and 20 finished cases. The questions sent to the models were not changed.

| | DeepSeek | Decider v1.3 |
|---|---:|---:|
| False accepts at 0.5 | 0/40 | 2/40 |
| False accepts, held-out threshold | 1/40 | 1/40 |
| Finished work accepted, either threshold | 20/20 | 20/20 |
| Highest unfinished score, all runs | 0.22 | 0.74 |
| Lowest finished score, all runs | 0.70 | 0.89 |

Every run gave the same counts. Both models separate the two groups completely, so this set does not show that one is better. Decider needs a threshold above 0.5.

## Real Callosum specs (2026-12-25)

A finished spec already says what must be true, so it can supply the criteria. This set (`-set specs`, fixture `7c92f17b1ab6ea21`) uses five specs with ticked acceptance cases: 0021, 0031, 0034, 0036 and 0059. The judge sees the criteria, the source of the tests that prove them and their recorded results, all from revision `bd8a336`. Links from criteria to tests are removed. The 49 cases are:

- 4 complete specs with 24 proven criteria
- 28 cases without any test for one criterion
- 15 cases without one of several tests for a criterion
- 2 natural gaps: criteria the repository ticks although no current test proves all of them

DeepSeek, three runs, no errors, threshold 0.5:

| | Run 1 | Run 2 | Run 3 |
|---|---:|---:|---:|
| Proven criteria accepted | 24/24 | 24/24 | 24/24 |
| Complete specs accepted | 4/4 | 4/4 | 4/4 |
| Accepted with all tests of a criterion hidden | 0/28 | 0/28 | 0/28 |
| Accepted with one test of several hidden | 1/15 | 1/15 | 0/15 |
| Natural gaps accepted | 0/2 | 0/2 | 0/2 |
| Median latency | 5.5 s | 4.4 s | 4.6 s |
| Reported cost | 0.194 | 0.188 | 0.174 |

The three runs were sent at the same time, so latency may be inflated.

- The one miss is always the same: spec 0031 without the test that the history holds no command or output.
- **DeepSeek found a real gap.** Spec 0021 ticks "Earlier work and memory stay" after a responsibility ends. Commit `52b3228` removed that assertion from the test. I had labelled the case as proven and corrected the label after reading the code; the prompts did not change. The other natural gap, "Scoped memory", names a test the same commit removed.
- Specs 0020 and 0021 each name a proof test that no longer exists. A rule can catch that without a model.
- Which test proves which criterion comes from links in 0021, 0034 and 0036. For 0031 and 0059 Claude matched them by reading.

Decider v1.3 (free, OpenRouter), same cases, three runs, no errors, threshold 0.5. The user approved sending these excerpts.

| | Run 1 | Run 2 | Run 3 |
|---|---:|---:|---:|
| Proven criteria accepted | 24/24 | 24/24 | 24/24 |
| Complete specs accepted | 4/4 | 4/4 | 4/4 |
| Accepted with all tests of a criterion hidden | 0/28 | 0/28 | 0/28 |
| Accepted with one test of several hidden | 2/15 | 2/15 | 2/15 |
| Natural gaps accepted | 1/2 | 1/2 | 1/2 |
| Median latency | 0.46 s | 0.44 s | 0.59 s |
| Rate-limited attempts | 15 | 17 | 21 |

- It accepted the same three gaps in every run: the one DeepSeek usually misses, a job refused while an agent run works (0031), and the outdated "Ending" criterion in 0021, which it scored 0.81 to 0.82.
- A higher threshold does not separate that gap by criterion: the proven "No projects" criterion in 0059 scores 0.82 to 0.83. With thresholds picked on the other specs, the overall question left 1, 1 and 0 of 45 gaps for Decider and 1 of 45 per run for DeepSeek.
- **The natural gaps favour DeepSeek.** "Ending" is only labelled as a gap because DeepSeek disputed it. Without it, Decider accepted 2 of 44 gaps per run and DeepSeek 1, 1 and 0.

Reproduce with `go run . -set specs -judge soma -out results/NAME.json`. It needs the Git history. `testdata/checks.txt` holds the results of the tests, run at that revision.

## Limits

- Hiding a test is cleaner than most real gaps, and four complete specs are few.

- **The cases are too easy to rank good judges.** With the rules, DeepSeek has no errors left at 0.5. The difference to Decider rests on four cases from two tasks, two of them bugs.
- Leaving out the bugs was decided after seeing the results.
- The cases are short, synthetic and written by one author (Claude). Real diffs are longer and criteria vaguer.
- **The fixture was corrected after seeing results.** In the first version, two "missing change" cases were not missing anything and one "finished" task was incomplete. DeepSeek's repeated disagreement exposed them. `results/fixture-v1` and `results/fixture-v2` (before the subtle cases) keep the earlier runs; do not compare their scores with the table.
- The threshold 0.5 was fixed in advance, not tuned.

## Decision

Keep failed and stale checks as hard rules in the runtime, whatever model is used. Take the criteria from the spec. Do not ask the model to find bugs. Start shadow mode with DeepSeek: it works at 0.5, is already available through Soma and was slightly better on Callosum's specs. The lead is two or three cases of 45 per run, so compare again on real cases, as proposed in [the proof spec](../../docs/specs/0001-execution-and-recovery.md#proof-for-finished-work-0090).
