# Project Callosum

- Backend behavior belongs in the headless Go runtime, never exclusively in a client. Require a direct, non-CLI test before merging. See [runtime ownership](docs/engineering.md#runtime-ownership).
- For a new capability, follow [the specification workflow](docs/specs/README.md). Check [the roadmap](docs/roadmap.md) for scope.
- Before changing behavior, check the relevant section of [README.md](README.md) and its linked decisions. Use [GLOSSARY.md](GLOSSARY.md) when naming domain concepts.
- For tooling, dependencies, configuration or benchmarks, see [the engineering guide](docs/engineering.md). For model-dependent experiments, see [experiments](experiments/README.md).
- For a new run path, test what a user can observe during progress, failure and recovery. Correlate effects with the run without logging secrets or defeating ephemeral mode.
- Test observable behavior. Keep live-model evaluations separate. Use DeepSeek for live inference tests, without falling back to another provider model. Once the Go module and command exist, verify changes with `go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...` and `golangci-lint run ./...`. Fix lint findings at the source; keep any exception specific and explain it inline. Report any checks not run.
