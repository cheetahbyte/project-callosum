# Evaluate a skill

Use `skillbench` to answer two questions separately: did the model read the skill when needed, and did the answer improve? Use [agentbench](../agentbench/README.md) for tasks that need a real workspace.

## Validate a suite offline

From the repository root, validate the bundled example:

```sh
go run ./scripts/skillbench
```

To test the `straight-answer` skill against the other skills in your shared directory, validate the second suite:

```sh
go run ./scripts/skillbench -skills "$HOME/.agents/skills" \
  -suite scripts/skillbench/straight-answer.json
```

Without `-model`, both commands check inputs and print the trial count and fingerprint without connecting to Soma. They don't grade a model.

## Run a comparison

Replace `PROVIDER/MODEL` with an advertised Soma model. Add `-thinking LEVEL` if the model doesn't support `medium`. Replace `LEVEL` with a supported effort.

```sh
go run ./scripts/skillbench -model PROVIDER/MODEL -repeat 1 > trials.jsonl
```

Live runs can incur charges. The provider receives prompts, skill metadata, and the contents of any indexed skill the model reads. Review the directory first. Results include final answers. Keep them private.

Each trial starts a fresh conversation with the Axon base prompt and the selected index. The model can only read indexed `SKILL.md` snapshots under virtual paths. It can't run commands or read project files, skill references, or other local paths. This isolates text-based skill use, not full agent behavior.

The runner rotates the order of these conditions for each prompt and repetition:

- `without`: remove the target from the index and deny reads of its file. Keep other skills available.
- `current`: use the original index.
- `candidate`: replace only the target's index description in memory. Keep the same skill file. Omit `candidate` from the suite to skip this condition.

By default, each case runs three times per condition. Each trial allows six model requests and two minutes (`-timeout`). Start with one repetition to check the grading rules, then repeat to measure variation.

## Write cases

Copy [the example suite](testdata/suite.json). Set `target` to the frontmatter name. Put skills under `skills/NAME/SKILL.md` next to the suite or pass `-skills DIR`. Replace `NAME` with a skill name and `DIR` with a trusted directory. Only that directory contributes skills. Manual-only skills stay hidden.

For each case, provide a unique `id`, a `prompt`, and a Boolean `trigger`. Include direct requests, indirect requests, near misses, and unrelated prompts. Grade the trimmed final answer with one or more Go regular expressions in `match`. Every pattern must match. No pattern in optional `reject` can match. Use anchors for exact answers. The model never receives these checks.

## Read results

Each JSON line records a trial. Group by `suite_sha256`, model, and thinking level. Pair by `case` and `repeat`. The fingerprint covers the suite bytes, visible skill snapshots, and rendered system prompts. Record the Axon revision separately.

- **Hits** count successful target reads on positive cases. **False triggers** count target reads on negative cases. A read doesn't prove the model followed the skill.
- **Passes** count answers satisfying the checks, regardless of reads. Review failures and a sample of passes for grading mistakes.
- **Wins and losses** compare matched trials. A win means only the tested condition passed. Equal outcomes count toward the denominator. Divide wins minus losses by pairs for the pass-rate difference.
- **Errors** count incomplete trials. They don't enter scores or paired comparisons. Inspect them before drawing conclusions. A run exits nonzero on errors, not ordinary grading misses.

Keep a shorter description only if quality and discovery hold up on unseen prompts. Compare reported tokens and `wall_ms` separately. Don't infer a general model ranking from a few cases. See [benchmark methods](../../docs/research/skill-eval-methods.md).
