# 0047 — Host-owned background jobs

**Status:** Accepted; implemented · **Milestone:** M4 / M6

A local client can start a long check, disconnect, and inspect its output and actual ending from another local client. The host owns the job, not the connection. No model is involved. At `7d31938` the [job supervisor](0031-background-jobs.md) already supports multiple clients and reports owner loss; only the terminal hosts it. The [host](0016-hosted-connectivity.md) already owns agent runs independently of clients.

## Contract

On a durable host's private Unix socket, `POST /v1/jobs` accepts an explicit request ID, argument vector and optional timeout in milliseconds. There is no shell interpretation. The job runs as the host's OS user in its configured checkout, taking the existing writer slot. Neither jobs nor coding runs can take an occupied writer slot. Refusal does not use a request ID. Only the local socket exposes these operations; pairing, browser access and model tools do not grant command execution.

The job ID, state, exit code if recorded, and output size are inspectable using `GET /v1/jobs/{id}`. `GET /v1/jobs/{id}/output` returns bounded stored output, with optional byte offset and omissions as in ordinary jobs. `POST /v1/jobs/{id}/stop` records a stop request for the owning supervisor. Command arguments, paths and internal launch errors are not returned in status. No jobs are attached to a client connection and no streaming protocol is required for this slice.

`GET /v1/jobs` lets a fresh local client discover jobs without a saved ID. It returns `jobs` newest accepted first (including active, ended and `unknown` jobs in this checkout) and `truncated` when older rows were omitted. The optional `limit` is an integer from 1 to 50, default 50. An empty checkout returns an empty list. Each job has the same metadata as status; listing does not read command arguments or return output and cannot start, stop or recover work. Ownership and unknown outcomes are determined from the same saved records and owner locks as status, not from an in-memory cache.

The same request ID and effective input in a checkout report the original job, even after restart or accepted launch failure. Conflicting input is refused. Acceptance and the receipt commit together before launch. The host does not replay a job. Clean shutdown stops and settles owned jobs; when a host dies without settling, status reports `unknown` with no exit code. This follows [one runtime owner](../adr/0003-execution-ownership.md) and [no blind recovery](../adr/0009-recovery.md).

## Design

A host-local receipt cache could wrap the existing start call, but would lose the very receipt needed after a crash. Persist the receipt in the same transaction as job acceptance, behind the existing manager (`StartOnce`), and keep the socket adapter responsible only for transport and host lifetime. In particular, do not implement jobs as prompts or merge their supervisor with the agent loop.

## Acceptance

- Start from one client without provider settings; reconnect from another with no saved ID, discover the active job, and read its actual output and exit status.
- List across restart and after owner loss; show `unknown` without an exit code. Check newest-first ordering, truncation, local-only access, and checkout isolation.
- Retry an identical start during a run and after host restart without launching twice; refuse different input for that receipt.
- Stop work from another client and see the recorded ending. Kill the owner and verify `unknown`, no replay, and a released writer slot.
- Keep remote access and desktop changes, scheduling, and automatic retries out of scope.

Proof: [local socket integration, restart and crash tests](../../internal/hosted/jobs_acceptance_test.go) and [direct runtime receipt and writer coordination tests](../../internal/runtime/jobs_test.go). No live provider is required.
