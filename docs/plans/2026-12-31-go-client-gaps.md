# Public Go client: host launch, questions, tool recovery, history pages

Contract: [0007, Public Go client](../specs/0007-hosting-and-connectivity.md#proposed--public-go-client). Shared worktree `feat/public-go-client`; no commits. One owner, in the order below, because slices 2 to 4 edit the same route table, contract package and public package.

| Slice | Files | Proof |
| --- | --- | --- |
| 1 Host launch | `client/launch*.go` | built `callosum` binary: concurrent launch, reuse, survival, failed launch |
| 2 Questions, models | `internal/runtime/{runtime,durable}.go`, `wire`, `internal/hosted/{http,run}.go`, `client/{questions,models}.go` | runtime test without a client; answer through the public client |
| 3 Tool recovery | `internal/history` (query, page), `internal/runtime/clientread_operations.go`, `internal/hosted/operations.go`, `log.go`, `client/tools.go` | store paging, unsaved-finish overlay, window overflow, restart |
| 4 History pages | `internal/history` (query, page), `internal/runtime/clientread_pages.go`, `internal/hosted/history_pages.go`, `client/history.go` | more than 100 conversations, two workspaces, change while paging |

Each slice starts with a failing test at its public seam. The owner then updates `docs/go-client.md`, the example and the spec, and runs build, tests, vet and lint once on the combined change. No race suite, no live inference.
