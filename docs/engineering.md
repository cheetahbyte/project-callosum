# Engineering guide

These are development decisions, not a list of installed dependencies.

- Use one Go module for the backend, embeddable runtime and CLI. Start at `cmd/callosum`; add packages under `internal/` by function as needed. The one public package is [`client`](go-client.md), for programs that direct a running host.
- Prefer the Go standard library, including `net/http`, `encoding/json`, `log/slog`, `context` and `testing`. Choose established libraries over rebuilding infrastructure.
- Use explicit SQL and sqlc. Evaluate `modernc.org/sqlite` for FTS5, startup, binary size and representative workloads before settling on the driver.
- Start Code Mode evaluation with Starlark and compare JavaScript on real model tasks before a permanent choice. Interpreter selection does not replace isolation.
- Use OpenAPI for HTTP and explicit typed schemas for WebSocket messages. Generate client types and validators from authoritative contracts. Commit generated code where needed for ordinary builds.
- TOML configuration precedence, highest first: the request (CLI arguments), environment, project file, user file, Soma account preferences, defaults ([0027](specs/0002-configuration-and-models.md#configuration-and-model-selection-0027)). The runtime resolves it; a client supplies its environment as defaults. Project files cannot override credential protection, client authentication or limits, and cannot cause anything to execute at startup.

## Runtime ownership

A client can collect input, supply the workspace, credentials and limits, host the runtime, translate signals and render typed events. It chooses no grant: agents are [trusted by default](adr/0011-trusted-agents.md). The runtime validates the request and owns admission, argument validation, writer coordination, model configuration, tool selection, jobs, delegation, scheduling, recovery, cancellation and notifications. It must not depend on a terminal, CLI process, shelling out to Callosum, parsing diagnostics or a process-wide current directory. A client disconnect is not a request to cancel.

For every backend capability, demonstrate its operation in a Go test that imports no command and never launches Callosum. Include refusal, cancellation or failure where applicable. A CLI-only test is not sufficient. During integration check that a second client can reuse the same decision without copying it. Import lint catches structural violations, not duplicated policy.

## Verification

Run `golangci-lint config verify` and `golangci-lint run ./...` from the module root (tested with v2.15.0). This checks handwritten code and tests, including gofmt and goimports. `golangci-lint fmt` applies formatting. Generated code is recognized by its standard header. Run the full check, not just changed lines; avoid blanket suppressions.

Keep ordinary builds and deterministic tests independent of Docker, JavaScript tooling, generators and external databases. Combine focused unit tests with real SQLite, temporary directories, controlled model responses, interface contracts and crash recovery tests. Run real-model evaluations separately.

M0 reference (Go 1.27.5, darwin/arm64, default `go build ./cmd/callosum`): 2,429,986 bytes. The median wall time for 30 warm `./callosum --help` launches was 2.72 ms, measured around Python `subprocess.run` with stdout discarded after one warm-up. This includes process launch overhead and does not measure cold startup or inference.

Establish baselines before setting budgets: cold startup, idle CPU, memory, binary size, local tool overhead, long-history loading, request preparation and streaming overhead.

## Comment lint

Run `python3 scripts/check_comments.py` from the root, as CI does. It checks Go (including nested modules), Python, SQL, shell scripts and Git hooks. Go and Python use language parsers; SQL and shell use lexical patterns, so check quoted data and here-documents when diagnosing a finding. Generated Go, build/embed/generate directives, explained lint suppressions, cgo preambles, interpreter lines and sqlc query names are operational inputs. Keep public API guidance in [the client guide](go-client.md) and design rationale in `docs/adr/`.

`--list` shows remaining prose, including historical SQL. `scripts/comments.lock` records one path and content fingerprint per exception. Deleting a comment cannot buy a different comment or another copy. Use `/delete-comment` and `--shrink` to retire entries; the lock should only lose lines. `scripts/axon-comments.lock` does the same for comments that arrived with the `apps/axon/` import and cannot exempt any other path. `python3 scripts/check_comments_test.py` tests the guard. Leave released migration bytes intact.
