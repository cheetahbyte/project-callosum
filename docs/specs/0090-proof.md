# 0090 — Proof for finished work

**Status:** Proposed, on hold until [the study](../../experiments/proof-of-done/README.md) decides what the judge is for · **Milestone:** M8 · Related: #19

When an agent says it has implemented a spec, the user sees which checks prove each acceptance case and whether they still apply to the current code. A model also judges whether the evidence covers each case. At first that verdict is only recorded, so we can learn whether to trust it.

This applies to work that has a spec. Large tasks get one before implementation starts, so the user has already agreed what must be true. Small tasks need no decider.

Today the runtime stores each shell command's exit code and each file change made with `write` or `edit` ([work history](0008-work-history.md)). It does not record which code a command ran against, or which command is meant to prove what.

## Who decides what

| Question | Decided by |
| --- | --- |
| Did the check pass, and has the code changed since? | The runtime, from its own records |
| Does the evidence cover each acceptance case of the spec? | The decider, a model |
| Is the code correct? | Tests, review and the user |

The decider is never asked to find bugs. A passing but wrong implementation is a gap in the tests, not a wrong verdict.

## Contract

- **Declare.** A coding run gets one new tool to name the spec file it implements and, for each acceptance case, the tests and the shell commands of this run that prove it. The runtime reads the cases from the spec, so the agent cannot shorten the list. A case may have no proof, with a reason. The agent refers to commands the runtime ran and cannot supply results itself. The latest declaration counts.
- **Protect the spec.** If the run changed or removed an acceptance case, the proof shows the old and new text. The agent must not make work look finished by weakening its spec unnoticed.
- **Bind to code.** The runtime records a digest of the checkout before each shell command: `HEAD`, plus the paths, modes and contents of changed and untracked files that Git does not ignore. Computing it must not modify the repository or run programs it configures. If it cannot be computed within its limits, the state is unknown.
- **Apply the rules.** A case that names a test which does not exist has no proof. When the run completes, each declared check is `passed`, `failed`, `stale` or `unknown`. It is stale if the current digest differs from the recorded one, also when the command itself changed files. Only `passed` counts as evidence. Later edits, by anyone, make a passed check stale when the proof is next read.
- **Ask the decider.** Only if the run completed, changed the checkout and declared a spec, and every declared check passed. It gets the acceptance cases, the source of the named tests, and the commands with their output. For each case it answers with a probability whether the evidence shows all of it. Whether it also needs the implementation is open.
- **Record.** Save the verdict with the run, the digest, the model, the exact question version, latency and cost. In this slice it changes nothing: it does not block, continue or restart work, and the agent never sees it.

## What the user sees

Under a finished answer, live and after a reload: the acceptance cases, the check behind each, and its state. A run that implements no spec shows nothing extra. The verdict is not shown there, because it is unproven and could bias the user's own judgment.

The user can mark an answer "Done" or "Not done", with an optional reason of missing work, missing evidence or a bug. These marks are what verdicts are compared with. A bug does not count against the decider.

## Failure, cancellation and privacy

- The answer never waits for the decider. An error, refusal, timeout or oversized input is saved as "no verdict" with its reason, never as acceptance, and is not retried automatically. The run's outcome stays unchanged.
- A stopped, failed or incomplete run is not judged. If the runtime exits before the verdict is saved, there is none.
- An ephemeral run shows its checks live, but is neither saved nor sent to the decider.
- The decider receives code. It is off until the user picks its upstream and model. Logs carry the run ID, outcome and timing, never the content.

## Leaving shadow mode

This needs its own decision. Compare at least 50 marked answers, including at least 15 "Not done" for reasons other than a bug, and choose the threshold on earlier cases than those used to test it. On five finished Callosum specs with single tests hidden, [DeepSeek](../../experiments/completion-decider/README.md) missed at most 1 of 45 gaps per run and raised no false alarm on a complete spec. Hidden tests are cleaner than real gaps, so this does not replace shadow mode. Saved inputs can be replayed against another model, but only with the user's consent to send that code there.

## Non-goals

Finding bugs, blocking or continuing work, showing the verdict in chat, running extra checks on the runtime's own initiative, proof for commands on paired Computers, and proof for work without a Git checkout. Assistants that own outcomes will build on this later.

## Acceptance

Test through the runtime directly, with a controlled provider and real commands:

- A passing check followed by an edit from the agent, the user or another command reads as stale. Reverting that edit makes it pass again. A failed check stays failed.
- A declaration naming an unknown command, or one from another run, is refused.
- Staged, unstaged, untracked, deleted and mode-only changes alter the digest. Ignored files do not. The index and object database stay untouched.
- The decider is not called when a rule fails, when nothing changed or when the run is ephemeral. With a hanging or failing decider, the answer arrives normally and "no verdict" is recorded.
- Checks, verdict and marks survive a restart. The desktop shows the same check states live and after a reload.
- Separately, one live DeepSeek check without fallback.

## Decisions

- **The spec supplies the criteria** (user, 2026-12-25). Large tasks are specified before implementation anyway, and those are the ones that need a decider.
- **Finding bugs is not the decider's job** (user, 2026-12-25).

## Open questions

**What if the test is made up?** A passing test proves nothing if it asserts nothing, checks a mock, or would pass without the implementation. The contract above does not catch that. The study tests whether coverage and deliberately broken code do, and what is left for a judge.

**Which model runs in shadow mode?** Recommended: DeepSeek through Soma. On Callosum's own specs it accepted at most 1 of 45 gaps per run, against 3 for Perplexity Decider v1.3. Decider answers in about half a second instead of about five, but would add a provider that receives code.
