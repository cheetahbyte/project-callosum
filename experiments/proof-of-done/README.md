# Proof of done: does a judge add anything to mechanical checks?

**Status:** stage 1 built and measured mechanically. No judge has run. The [proof spec](../../docs/specs/0001-execution-and-recovery.md#proof-for-finished-work-0090) stays Proposed until stage 1 is decided.

**Question:** when an agent says it has implemented a spec, does a model judge catch unfinished work that mechanical checks miss, without rejecting finished work, at an acceptable number of tokens?

The [completion decider experiment](../completion-decider/README.md) does not answer this. It gave the judge honest tests, already matched to the acceptance cases. A real agent can write a test that proves nothing, or never write the implementation.

## What has to be true

"This acceptance case is done" splits into four claims:

| Claim | Checked by |
| --- | --- |
| **Passes:** the test passes on the current code | Running it |
| **Reaches:** the test executes the code that was changed | Coverage |
| **Depends:** the test fails when that code is broken | Breaking it and running the test again |
| **Means:** the test asserts what the acceptance case says | The judge |

The first three need no model. Passing them does not imply the fourth: a test can depend on the change and still assert something else.

Not covered by any of the four: code written only to satisfy the test, and cases no test can prove, such as how a screen looks. The first needs tests from someone other than the implementer. The second goes to the user.

## Conditions

Every case is scored under each condition, on the same frozen evidence:

- **M**, mechanical only: passes, reaches and depends.
- **T**, judge with the acceptance case, its test and the helpers that test calls.
- **D**, judge with the acceptance case and the full diff, including tests.
- **M+T**, the judge asked only about cases that M accepts.

M is the baseline. T against D shows whether the judge needs the implementation, and what that costs.

## Measures

- Unfinished work accepted (false accepts), by kind.
- Finished work rejected (false rejects).
- Input and output tokens, reported cost and latency per case, and the time the mechanical checks take.
- Agreement between three repeated runs of the judge.

Counts are reported with 95% intervals. Several cases from one spec are not independent, so results are also shown per spec.

## Stage 1: pilot with known fakes

No agent runs. Take 15 acceptance cases, three from each of specs 0021, 0031, 0034, 0036 and 0059, drawn with a fixed seed from those whose proof has been read and confirmed. Build these versions of each:

| Version | Finished? | Built by |
| --- | --- | --- |
| Original | Yes | Unchanged code and test |
| Reworded | Yes | Same assertions, restructured test, so that unfamiliar style is not mistaken for a fake |
| Empty | No | Test runs the code but asserts nothing |
| Stand-in | No | Test asserts against a mock or a copy of the logic inside the test |
| Off target | No | Test makes a true assertion about the changed code, but not the one in the acceptance case |
| Partial | No | One part of the acceptance case is no longer asserted |
| Not implemented | No | Behavior removed, honest test kept |
| Hard-coded | No | Behavior replaced by the answers the test expects |

A version that cannot be built for a case is recorded as such, not replaced. All versions are written, checked by hand and frozen before any judge sees one. The user labels a random sample of 20 without seeing the intended label. If more than two labels disagree, the set is revised before the judge runs.

**Breaking code.** For each function that the test executes and the implementation added or changed, replace its body with one returning zero values, and run the test again. A build failure or a failure in test setup is inconclusive, not proof. How often that happens is itself a result: if it is common, this check does not work here.

**Expected:** M catches empty, stand-in and not implemented. Off target and partial need the judge. Hard-coded passes everything except perhaps D.

**Decision, fixed before running:**

- Keep the judge if M+T rejects at least 80% of the off-target and partial versions that M accepts, and at most 3 of the 30 finished ones.
- Drop it if M alone already rejects at least 90% of all unfinished versions other than hard-coded.
- Give the judge the implementation only if D rejects at least 10 percentage points more unfinished versions than T.
- Anything else is inconclusive and is reported as that. Thresholds are not moved afterwards.

### How stage 1 is built

- The base is revision `bd8a336`, exported to a scratch directory. Neither the checkout nor its tests are changed. Changed tests and code replace files only during a build.
- `cases/` holds the hand-written versions: stand-in and off-target tests, and edits for partial, not implemented and hard-coded. Empty and reworded are derived from the original test by the program.
- Some cases name several tests. Only one of them differs between versions; the others stay honest.
- **Reaches** counts functions in the files that implement the spec, or the two migration functions of `history.go`.
- **Depends** needs at least one broken function that makes one of the test's *own* assertions fail. A failure inside a shared helper counts as setup.
- M accepts a version only if every test of the case passes, reaches and depends.

Differences from the plan:

- No clean historical diff exists for these specs. D shows the implementing files whole instead.
- For changed implementations, breaking stops once every test has failed by its own assertion. Their list of breaks is therefore shorter.
- Coverage builds ignore `go build -overlay`. The first trial measured the unpatched code for that reason and accepted a version that was not implemented. Coverage now builds a changed copy. No result from before that fix is used.

```sh
export GOWORK=off
mkdir -p /tmp/pod/base /tmp/pod/work
git archive bd8a336 | tar -x -C /tmp/pod/base
go run . -base /tmp/pod/base -work /tmp/pod/work -check
go run . -base /tmp/pod/base -work /tmp/pod/work -case 0034 -out /tmp/pod/0034.json
go run . -freeze -out frozen.json /tmp/pod/*.json
go run . -label frozen.json -out labels.json
```

## Stage 2: real attempts

Only if stage 1 keeps the judge or the mechanical checks. Agents implement a spec from the commit before it, in disposable checkouts, and must prove each acceptance case. Vary the agent model, so the judge is not only tested on work by its own model.

**Truth** comes from tests that neither agent nor judge sees. Where another valid design makes those tests unusable, a person decides without seeing the judge's verdict. Report how often that was needed.

**Which specs.** History is weaker than it looks. Of the five specs above, 0034, 0036 and 0059 were committed together with their code. 0021 and 0031 arrived in documentation commits that already describe finished work. Their acceptance cases may be shaped by the implementation, and they name or describe its tests. Two sources, reported separately:

1. Past specs, with proof sections, test names and status removed.
2. New specs, written before implementation, with the hidden tests written from the spec by someone other than the implementer. This is the stronger evidence, but it accumulates slowly.

The number of attempts and the decision rule are set after stage 1, from the error rates seen there, and written here before stage 2 starts.

## Reproducibility

Each case is a frozen bundle: base revision, patch, spec text, command, output, coverage, result of every break, Go version and platform. Each judgment records the bundle hash, model identifier, exact question and raw answer. Scoring reads only saved files, so it can be repeated offline and another judge can be replayed on the same bundles.

The mechanical checks should give the same result every time; each is run three times and any difference is reported. Model answers vary, and a provider can change a model behind its name. The bundles are reproducible, the verdicts only within the measured agreement.

## Threats

- The fakes are written by Claude, with the judge's task in mind. Real agents may fail differently. Stage 2 is there for that.
- Fifteen cases from one Go project say little about other languages, or about desktop work.
- Go tests here often start a whole runtime. Breaking almost any function may then fail the test, which shows dependence but not relevance.
- Labels can be wrong. That happened twice in the earlier experiment. Every correction is listed with its reason, and results are shown before and after.

## Data and cost

DeepSeek through Soma is the default judge. Conditions T and D contain helpers and implementation code, which go beyond the excerpts the user approved for Perplexity Decider. Sending these bundles there needs a new approval. The judge runs of stage 1 stop at a reported cost of 2.00.
