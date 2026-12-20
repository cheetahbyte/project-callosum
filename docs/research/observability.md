# What Callosum should learn about observability

Source review only; no sibling benchmarks or tests rerun. Citations are repository-relative paths at the pinned commits below. The recommendations are interpretations, not claims about Callosum today.

## Cortex NG client: time what the user actually waits for

At `cortex-ng@735c8425f3e6034bc0f3fdc55c4dcd9cd38270fc`:

- `internal/app/live.go` (`Sessions.spawn`) times the handshake, history fetch and parse, then the wait to enter the main thread. `internal/desktop/bench.go` separately measures cold first paint and warm switches, forcing layout and display rather than stopping the clock at selection. `internal/trace/trace.go` collects phase distributions in the benchmark without needing a monitoring service. **Takeaway:** measure from explicit boundaries; distinguish provider TTFT from what the client shows and benchmark both when investigating lag.
- `internal/desktop/exitlog.go` and `internal/desktop/lifecycle.go` log why a quit was requested and separately report completion of shutdown. **Takeaway:** record why work stopped as well as that it stopped; an absent completion record is not proof of clean shutdown. Don't copy free-form diagnostics or their file permissions.

## Crumble: preserve uncertainty across reconnects and restarts

At `crumble@4b00d6f07af42c65ef289b2da30854aba50a7624`:

- `apps/web/app/activity-stream.ts` exposes connection status and invalidates bot state when the stream reopens. **Takeaway:** mark a stale view as disconnected, not the underlying run as stopped; refresh authoritative state on reconnect.
- `apps/server/src/axon/usage-ledger.ts` records growth since the last session total to avoid counting resumed totals twice, and marks unread or lost usage pending or incomplete. `apps/server/src/axon/usage-ledger.test.ts` tests missing usage and later catch-up. **Takeaway:** attribute usage to request attempts; keep missing fields distinct from measured zero and label partial totals.
- `apps/server/src/axon/engine.test.ts` tests that recovery after an uncertain dispatch can report “may already have run” without duplicating the guest call. `apps/server/src/bots/crash-recovery.test.ts` kills a child process and checks that recovery preserves one user turn. **Takeaway:** test restart behavior against persisted facts and count effects, not just status labels.

## Axon: correlate runtime work without copying its payload policy

At `axon@b2a3713e875221a15486abb641046e4283f5a91a`:

- `internal/agent/agent.go` (`startRunTrace`) opens a root run span and records its outcome. `internal/agent/trace_test.go` (`TestRunTracingAndSessionTelemetry`) checks model/tool correlation, nested tool parentage and retry IDs in retained history with a scripted provider. **Takeaway:** make correlation a runtime invariant and prove it without a live model or collector.
- `internal/trace/otlp.go` makes export conditional on endpoint configuration, but `internal/agent/tools.go` (`spanInput`, `spanErrorText`) can put truncated commands, paths and error text in spans. **Takeaway:** optional export and truncation aren't privacy controls. Use allowlisted metadata and stable error codes; leave export out of M1.
- `cmd/axon/interactive_tools_test.go` tests compact activity alongside ordered per-call detail and checks that unknown durations aren't shown as known. **Takeaway:** keep live progress terse without making the underlying evidence inaccessible.

See the [proposed M1 acceptance criteria](../specs/0003-observability.md).
