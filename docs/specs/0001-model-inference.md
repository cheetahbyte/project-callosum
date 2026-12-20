# 0001 — Stream one model response through Soma

**Status:** Accepted · **Milestone:** M1

See the [first M1 slice](../roadmap.md#first-m1-slice) and [M0 Soma research](../research/soma.md).

## Observable behavior

- From a standalone terminal, a user explicitly starts an ephemeral run with one text prompt and an explicitly configured Soma endpoint, upstream and model. The same operation is callable through the headless runtime without a terminal. No workspace or conversation is required. (Since [trusted agents](../adr/0011-trusted-agents.md), the CLI's ephemeral prompt is an agent run in the current directory, its workspace; see [0005](0005-terminal.md).)
- The owning runtime reports that the user initiated the run, which model was selected, and whether it is requesting, waiting for Soma to return from a restart, streaming, or stopping. Text appears in order as it arrives, before completion. Keepalives, reasoning and tool payloads are not answer text.
- Each started run has one terminal outcome: completed, incomplete (output limit), cancelled or failed. Completion requires a valid final response with no provider error. The terminal result does not print streamed text a second time. Text already shown remains visible for the invocation and is marked partial on non-success. Report a usable final text response even if the provider sent no text deltas.
- Local observations correlate the run and model request with elapsed time, time from request start to first visible text (unknown if none), finish reason when supplied, and reported input, output and cache-read/write counts. Missing usage is unknown, not zero. If presenting cache share, use Soma's denominator; no input means unknown. Do not present zero cost as proof of a free request.

## Constraints

- One prompt, one logical inference request, at most one dispatch to an upstream. Only the Soma client's confirmed pre-dispatch retries are allowed; no Callosum retry, fallback or replay. The request has a finite deadline. Explicit cancellation stops new visible deltas and asks Soma to abort, with bounded settlement; cancellation does not guarantee no upstream work or charge.
- The runtime uses a provider-neutral streaming boundary; the adapter owns Soma credentials, transport and any discovery. Use an already provisioned credential, never a command-line secret. Require HTTPS except for loopback development/tests; do not follow redirects with credentials.
- Ephemeral mode writes no Callosum conversation, run history or persistent per-run diagnostics. Do not put credentials, raw prompts or raw provider payloads in diagnostics. Ephemeral mode does not imply remote non-retention. No Callosum daemon, database or monitoring service is required.

## Failure cases

- Reject empty input, missing configuration or an invalid endpoint before dispatch. Invalid credentials, unknown upstream/model or incompatible protocol get a safe diagnostic indicating what to check.
- Distinguish rate limits/quota, context overflow, service/transport failure, timeout and user cancellation. A quiet, malformed or prematurely closed stream is not success; after possible dispatch flag upstream outcome and unreported usage as unknown. Do not silently continue after a tool call or present a provider error as a finished answer.
- Cancellation accepted before submission sends no inference request. In flight, report stopping until settlement or the abort bound; retain any reported usage even if cancelled. A later prompt is a fresh run, not recovery of the previous stream.

## Acceptance tests

Use a loopback Soma fixture and scripted upstream; synchronize on observed events, not sleeps. No live model or real credential.

1. Gate completion until the observer receives the first text fragment. Verify ordered text, one terminal success, no duplicated output, and one upstream call. Check correlated timings and usage, including a reported zero cache count; repeat without usage and without text deltas.
2. Exercise invalid config, rejected auth, incompatible protocol and unknown model. Verify actionable diagnostics, no unauthorized upstream call, and no fake credential in output or diagnostics even if echoed in an error or redirected. Check that the ephemeral run leaves no Callosum history or trace on disk.
3. Cancel before dispatch and after a fragment. Verify no dispatch in the first case; in the second, observe stopping, upstream abort, retained partial text and reported usage, and one cancelled outcome. Repeat with no abort reply and verify bounded settlement and unknown usage.
4. Simulate an explicit drain then readiness: observe waiting, recovery and one upstream dispatch. Simulate an ambiguous gateway response, malformed stream and EOF after text: no replay, one failed outcome, partial text remains partial. Exercise timeout, quota/context rejection and output-limit completion; a subsequent fresh invocation succeeds.

## Non-goals

Tools or agent loops, multi-turn history, durable runs or crash recovery, interactive login or model browsing, cache control, billing reconciliation, and remote client protocols.

## Configuration

Start with `SOMA_TOKEN` in the process environment and explicit `SOMA_URL`, `SOMA_UPSTREAM` and `SOMA_MODEL`. Default to a five-minute deadline; `--timeout` accepts a positive Go duration. See the [implementation plan](../plans/2026-12-20-first-stream.md).
