# Run budgets and long checks

Spec: [0026](../specs/0026-run-budgets-and-long-checks.md). Evidence: [daily parity, first P0](../research/axon-daily-parity.md).

Shared contract, fixed before dispatch:

- `inference.Config.Budget` is `Budget{MaxRequests, MaxCalls int}`. Zero fields use `DefaultMaxRequests = 8` and `DefaultMaxCalls = 16`; a negative field is an `*InputError`. The per-reply cap (4) and result cap (64 KiB) do not change.
- `shell.timeout_seconds` is 1..1800 in both the model-facing schema and the handler. The default stays 30.
- A dispatched tool call that is still running sends `Event{Kind: EventTool}` with `Tool.Phase == ToolRunning` and `Tool.Elapsed` at a fixed interval (30 s), never after its `ToolFinished`. It is not recorded and does not count as a call.
- Shell results keep the same strict JSON shape. A stream over its budget keeps its head and its tail around one marker line; `truncated` is true.

Tasks:

1. Opus, `internal/localtools` only: timeout maximum, head and tail capture, tests with real processes.
2. Opus, `internal/inference` only: `Budget`, schema maximum, `ToolRunning` progress, tests with the loopback fixture. No dependency on task 1.
3. Opus, `cmd/callosum`, `internal/delegation` and their tests, after 1 and 2: `--max-requests`, `--max-calls`, the default `--timeout`, the tree request limit, the `phase=running` line, CLI tests in a temporary checkout with the fixture provider.
4. Lead: spec, README, usage and limit documentation; full checks; commit.

## Checkpoint notes

- The CLI applies the budget flags to tool-enabled root runs. A delegated child uses the library defaults; the shared tree budget is checked when recording each request, not reserved across tool batches.
- The optional `CALLOSUM_LONG_CHECK=1 go test -count=1 ./cmd/callosum -run '^TestLongCheckShowsProgress$'` uses a loopback provider and a real 125-second subprocess. It observes stderr while the subprocess runs and checks that only model-requested commands start.
- Hosted tool runs and TUI integration are outside this checkpoint. No live model proof.
