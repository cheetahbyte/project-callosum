# 0026 — Run budgets and long checks

**Status:** Accepted; implemented with the gaps listed below · **Milestone:** M6

An ordinary edit–test–repair turn finishes within its budget, and a test suite that takes minutes runs to its real exit status while the terminal shows that it is still working. Evidence: [daily parity, first P0](../research/axon-daily-parity.md). Builds on [agent execution](0002-agent-execution.md), [local tools](0004-local-tools.md) and [delegation](0014-delegation.md). [Plan](../plans/2026-12-20-run-budgets.md).

## Contract

- **Explicit, bounded budgets.** The run a user starts takes `--max-requests N` (1–64, default 32) and `--max-calls N` (1–256, default 64). They apply to a new prompt, `resume ID "message"` as a new run, `--ephemeral`, and each ordinary turn of an [interactive session](0020-terminal.md) started with them, never its contextual questions or steering. A value out of range, or either flag on `ask`, `steer`, `history` or a listing `resume`, is a usage error before anything is contacted. A message that becomes a follow-up of a working run refuses them like tool flags. The limits are fixed when the run starts; steering, model output and resume never change them.
- **Per-tree budgets stay bounded.** A delegated child keeps 8 requests and 16 calls whatever the root was given. The tree shares 64 model requests, the root included, so `--max-requests` can never exceed the tree. Nesting resets nothing. All of it runs under the original `--timeout`, which now defaults to 30m.
- **Admission before dispatch.** A batch is refused before any call starts if the run has no request left to use its results or the batch would exceed the run’s call limit. A limit refusal ends the run as `failed` with the limit named; operations already recorded stay settled.
- **Long foreground checks.** `shell.timeout_seconds` is 1–1800 (default 30). The command stays a supervised foreground child of the run: it holds the workspace writer slot, is killed with its process group on timeout, cancellation or the run deadline, and is reaped before the call settles. Nothing is detached, queued or retried. A stopped command may have changed state; nothing is rolled back.
- **Status without polling.** While a dispatched tool call is running, the runtime reports `phase=running elapsed=…` for its operation every 30 s on stderr. A timer drives it: it makes no model request, is not a tool call, is not recorded and never follows the operation's `finished` line. The finished line carries the actual `shell_status` and `exit_code`.
- **The end of the log survives.** A stdout or stderr stream over its share of the 64 KiB result keeps its start and its end around one line `[... N bytes omitted ...]`, with `truncated` true. Capture memory is bounded however much the command writes. The omitted part is not retained anywhere.
- **Unchanged.** At most 4 calls per reply, 64 KiB per result, the authority rules (a tool flag grants one run; resume restores nothing), recovery without replay, and the delegation concurrency limits.

## Limits

| Limit | Default | Range | Set by |
| --- | --- | --- | --- |
| Model requests, root run | 32 | 1–64 | `--max-requests` |
| Tool calls, root run | 64 | 1–256 | `--max-calls` |
| Model requests, delegated child | 8 | fixed | — |
| Tool calls, delegated child | 16 | fixed | — |
| Model requests, whole tree | 64 | fixed | — |
| Tool calls in one reply | 4 | fixed | — |
| Tool result | 64 KiB | fixed | — |
| Shell command | 30 s | 1–1800 s | `timeout_seconds` |
| Run and its tree | 30m | positive | `--timeout` |
| Running status interval | 30 s | fixed | — |

## Non-goals

Background or detached jobs, task IDs, a task list, stopping one command without stopping the run, retaining full output, a project finish check, cost budgets, and configuration files. These need a durable owner for the job first; see the parity research.

## Gaps

- A long check blocks its run: the model cannot do other work meanwhile, and only interrupting the run stops the command.
- A root at `--max-requests 64` can leave no tree budget for its children, which then stop at the shared limit. The tree limit is enforced at request admission, not reserved for a pending tool batch; another run can take the last shared request before that batch’s results can be sent.
- The limit flags are accepted on a prompt without a tool flag, where they have no effect.
- Running status reaches stderr only. The hosted contract carries tool phases but hosts no tool runs yet.
- Not checked against a live model.

## Proof

Offline: a scripted loopback provider, temporary checkouts and real subprocesses.

- [CLI](../../cmd/callosum/budget_test.go): a repair turn of 10 requests and 17 calls completes by default and shows its exit codes; small `--max-requests` and `--max-calls` fail before the unusable batch starts, with every recorded operation settled; flag validation; children stop at 8 requests and 16 calls under a larger root; a tree of 64; `timeout_seconds` 600 accepted; interrupting a running command cancels it with no further request. `CALLOSUM_LONG_CHECK=1` runs a real 125 s failing check, then the repair, and asserts live status lines, exit codes, and exactly two model-requested command starts.
- [Interactive session](../../cmd/callosum/terminal_test.go): limits and `--timeout` given at launch bound every ordinary turn on a pseudo-terminal, while a question and `/steer` during a limited turn still work; see [0020](0020-terminal.md#proof).
- [Inference](../../internal/inference/budget_test.go): budget resolution and limits, the 1800 s schema maximum, status events ordered between started and finished, none after cancellation, one recorded operation for a long durable call.
- [Shell](../../internal/localtools/shell_test.go): the timeout range, head and tail capture with escaping and multi-byte text, and the result size bound.
