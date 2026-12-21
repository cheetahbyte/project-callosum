# Remove a persistent assistant

**Status: Accepted**

`callosum assistant remove NAME` archives a named assistant in `CALLOSUM_HOME`, without contacting a model. After commit, the CLI prints `archived=ID name="NAME"` and exits 0. Active listings and ordinary name lookup omit the identity. Its name stays reserved, so an old reference cannot resolve to a different assistant. Notes, assignments, run history, and attribution remain; historical inspection by ID still works.

Removal is refused if the assistant has an unended responsibility, an active project membership, or live attributed work, across all workspaces. The error tells the user what to end, detach, or wait for before retrying. Removal does not stop work, end responsibilities, detach memberships, delete notes, or restore identities. Unknown or already archived names fail without changing anything. Checks and archival share a write transaction with admissions; cancellation before commit leaves no archive.

## Evidence and decision

At `8dace3c`, `internal/history/assistants.go` and `internal/history/project.go` retain ended responsibilities and removed associations; the assistant ID anchors their history and notes. See [Persistent assistants](0021-assistants.md), [Project agency](0036-project-agency.md), [connected work history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), and [persistence research](../research/work-history.md). The requested archive behavior resolves retention in favor of preserving history. Hard deletion would either destroy attribution or fail on those references. An archive preserves the connected record and only withdraws permission to use the identity for new assistant work.

## Acceptance

Use local SQLite and scripted inference where needed. Verify cross-workspace refusal, archive after cleanup, persistence across reload, preserved notes and runs, and rejection of new work through a stale ID. From the CLI verify exit status, guidance and the active JSON list, without model settings.

Verified locally with `go test ./internal/runtime ./internal/history ./cmd/callosum -run 'Assistant|Migration|Project' -count=1` and `go test -race ./internal/runtime -run '^TestRemoveAssistant' -count=1`. The runtime tests cover both directions of the admission race: already live work prevents archival; an archive before a prepared assignment is admitted prevents dispatch. The older-store upgrade test preserves the existing assistant and its ability to join a project.
