# Connected work history · M2.3

**Goal:** Run a durable terminal execution with an opt-in tool grant, exit, and inspect it offline by run ID or by changed path. Each model request and tool operation is recorded before dispatch and settled before the run advances. See [work history](../specs/0008-work-history.md), [conversations](../specs/0007-conversations.md), [continuation](../specs/0009-context-resume.md) and [recovery](../specs/0010-recovery.md).

## Decisions and constraints

- Accepted: durable tool execution, recovery-safe persistence, same-model continuation, and operational records kept apart from the transcript and from tool payloads.
- Tool flags (`--read-only`, `--allow-write`, `--allow-native`) now work without `--ephemeral`. `resume` stays text-only and rejects tool flags: earlier grants are never restored.
- The prompt and the final answer live in the transcript (M2.2) only. Operational records hold IDs, kinds, times, outcomes, usage, decisions, workspace-relative paths, SHA-256 digests, sizes, shell status and exit codes. No arguments, file contents, commands, output or provider error text.
- Denied means a file-tool path that leaves the workspace lexically; it is refused before dispatch. Escapes that only `os.Root` detects stay handler errors.
- A write or edit that was cancelled has an unknown effect. One that returned an error has no effect only if the file digest is unchanged; otherwise unknown. Shell effects are untracked.
- Not in this slice: reconciliation, recovery decisions, liveness classification (M2.5), tool reconstruction in continuation (0009), compaction (0011), shell fingerprints.

## Tasks

1. **Opus, `internal/history` and `sqlc.yaml` only.** Migration `0002`, queries, regenerated sqlc code, the work-history API below and real-SQLite tests.
2. **Opus, `internal/inference` only.** `RunDurable`, `Recorder`, authority decisions, 128-bit IDs, `FailStore`, scripted-provider tests with a fake recorder.
3. **Opus, `cmd/callosum` and `internal/localtools` (a `Digest` method) only.** Depends on 1 and 2. Recorder adapter, effect classification, grants on durable runs, `callosum history`, CLI and child-process tests.
4. **Coordinator.** Spec, README and plan updates; review; full checks.

### Contract between 1 and 3 (package `history`)

```go
Begin(ctx, b Binding, id, prompt string, g Grant) (*Pending, error)
type Grant struct{ Mode, Granter string } // mode: none, read_only, allow_write, allow_native
// Pending gains GrantID string and Unknown []UnknownOperation{RunID, OperationID, Tool string}
(*Pending).BeginRequest(ctx, id string, number int) error
(*Pending).FinishRequest(ctx, id string, r RequestResult) error // RequestResult{Outcome, Upstream, FinishReason string; Usage Usage}
type Usage struct{ Input, Output, CacheRead, CacheWrite *int64 } // nil is missing
(*Pending).BeginOperation(ctx, op Intent) error // Intent{ID, RequestID, CallID, Tool, Decision string; Before *Digest}
(*Pending).FinishOperation(ctx, id string, s Settlement) error // Settlement{Outcome, Effect, ShellStatus string; ExitCode *int; Change *Change}
type Digest struct{ SHA256 string; Size int64 }
type Change struct{ Path string; Created bool; Before *Digest; After Digest }
(*Pending).Stopping(ctx) error
(*Store).Inspect(ctx, runID string) (RunRecord, error)
(*Store).Changes(ctx, workspace, path string) ([]PathChange, error)
```

### Contract between 2 and 3 (package `inference`)

```go
RunDurable(ctx, cfg Config, prompt string, obs Observer, d Durable) (Result, error)
type Durable struct{ RunID string; Prior []Turn; Access Access; Call toolHandler; Recorder Recorder }
type Recorder interface {
	BeginRequest(context.Context, RequestStart) error
	FinishRequest(context.Context, RequestEnd) error
	BeginOperation(context.Context, OperationIntent) error
	FinishOperation(context.Context, OperationEnd) error
}
```

## Checks

`go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run ./...`, all from the module root. Scripted loopback providers, temporary data directories and workspaces only.

## Deviations

None at draft time.
