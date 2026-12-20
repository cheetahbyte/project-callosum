# First local tool round trip · M1.2

**Goal:** `callosum --ephemeral --read-only "prompt"` can list and read the current directory and answer using the observations. Without explicit opt-in preserve inference-only behavior.

**Source:** [execution](../specs/0002-agent-execution.md), [tools](../specs/0004-local-tools.md), [observability](../specs/0003-observability.md). Limit this increment to inspection. No writes, shell, persistence or new dependencies. A grant allows workspace data to reach the configured model.

## Tasks and proof

1. Opus, internal/localtools only: implement `Open(path string) (*Workspace, error)`, `Close() error`, `Call(ctx context.Context, name string, args json.RawMessage) (string,error)` on the workspace. Test relative containment, denied escapes, malformed arguments, paged list and UTF-8 reads with bounded results. Inputs: `path` required (use `.` for root), optional zero-based `offset` (entries or bytes).
2. Opus, internal/inference only: implement `RunWithTools(ctx context.Context, cfg Config, prompt string, obs Observer, call func(context.Context,string,json.RawMessage)(string,error)) (Result,error)` with fixed list/read schemas. Use offline Soma tests to prove complete valid batches, serial feedback, cancellation, safe metadata and capped work. No dependency on task 1. Limit to 8 logical requests, 16 calls total, 4 per reply; reject oversized batches before dispatch.
3. Coordinator, cmd/callosum: bind both contracts under the explicit grant, render activity and verify the actual round trip. Sol, README: document scope. Verify build, tests, race tests and vet; only use disposable synthetic data for the optional live smoke test.
