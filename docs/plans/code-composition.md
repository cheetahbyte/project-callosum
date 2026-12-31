# Code Mode composition (#6 follow-up)

Accepted scope: Axon-style parallel calls, discovery, MCP and conversation values in the existing worker. No client migration.

- Parallel owner: worker batch transport and internal/inference/code.go dispatch, with direct tests for ordered outcomes, overlap, effects, cancellation and parent operation history. Own internal/codemode except discovery.go and values.go. Wire discovery and value helpers into evaluate.
- Values owner: internal/codemode/values.go, internal/inference/code_values.go, run state and history/runtime persistence. Prove store/load across scripts, durable resume, isolation and ephemeral non-retention.
- Lead: discovery.go, MCP schemas and dispatch in internal/inference/code_catalog.go, prompt, tests, spec and combined checks. Existing runtime dispatch remains authoritative. Focused go tests per slice; build, full tests, vet and lint once together.
