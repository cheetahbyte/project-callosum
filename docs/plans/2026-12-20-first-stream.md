# First stream implementation plan

**Goal:** One explicitly ephemeral prompt streams a response from Soma, locally observable and cancellable.
**Architecture:** A Go headless inference operation owns lifecycle and reporting. The command renders it and supplies environment configuration; Soma wire details stay in the adapter.
**Source:** [0001](../specs/0001-model-inference.md), [observability](../specs/0003-observability.md), [terminal](../specs/0005-terminal.md).

## Decisions and constraints

Use `SOMA_TOKEN` only for credentials, `SOMA_URL`, `SOMA_UPSTREAM`, `SOMA_MODEL` for explicit target and `--timeout` (default 5m, positive Go duration). No real credentials or paid requests in tests. Go 1.27, no daemon. Follow AGENTS.md. No tools, persistence, agent loop or interactive login.

## Acceptance and tasks

1. Opus owns internal/ and go.mod, go.sum. No blockers. Produce a headless streaming interface. Test 0001 cases 1–4 with controlled Soma streams: ordered output before completion, usage and timings, safe errors and no ambiguous replay, abort and timeout. Verify with `go test -race ./internal/...`.
2. Coordinator owns cmd/callosum. Parsing and process cancellation can start independently; integration consumes task 1. Test flags, credential handling, stdout/stderr separation, partial outcomes, exit codes and cancellation. Build, test, race and vet from the root.
3. Sol owns README usage and configuration. No blockers. Verify documented invocations against the final command after task 2. Live model smoke test is optional and manual.

## Deviations

No scope changes. Offline verification passed: build, tests, race detector and vet. A separate loopback smoke test observed exit 0 for completion, 1 for a truncated response and 130 with an abort request for Ctrl-C. Live smoke test passed using Axon’s Soma connection and `chatgpt/gpt-6.2-sol`: the CLI streamed the exact requested answer and exited 0. No tool round trip was tested.
