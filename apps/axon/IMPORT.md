# Import provenance

Snapshot of the Axon working tree, taken 2027-01-01. The source checkout remains the original; nothing was committed there or here.

- Source: `github.com/cheetahbyte/axon` (private), branch `main`, commit `145ffcb7d2c929e6952edda6864b91b6e6e61685`, plus uncommitted work.
- Destination base: `project-callosum` commit `7ac2b11`.
- 569 files copied byte for byte. SHA-256 of the sorted `shasum -a 256` manifest, before the edits below: `dd05aac30b49e6b744f5da1adf6b69f8b8c17a4be1a98ca7cf4506b3efb5294f`.
- Module path is still `github.com/cheetahbyte/axon`.

**After the import, the native engine was removed** and Axon became a client of Callosum only. Everything below describes the snapshot, not the current tree.

## Uncommitted source work included

Modified: `cmd/axon/{attach,hosted_agents,interactive_commands,interactive_view,terminal_callosum,terminal_callosum_events,terminal_callosum_input_test,terminal_callosum_test,terminal_session}.go`, `docs/callosum.md`, `internal/terminalapi/notification.go`.

New: `cmd/axon/terminal_callosum_agents.go`, `cmd/axon/terminal_callosum_agents_test.go`.

## Changed after copying

- `go.mod`: `replace github.com/cheetahbyte/project-callosum => ../..`, so the client SDK comes from this checkout.
- `go.sum`: `go mod tidy` dropped the two checksums for the replaced module.
- `IMPORT.md`: added.
- `cmd/axon/{attach.go,terminal_callosum_input_test.go}`: preserve Callosum drafts on Ctrl+E and test empty, multiline and attachment-only input.
- `cmd/axon/terminal_callosum{,_events,_test,_mcp,_mcp_test}.go`, `docs/callosum.md`: use Axon's MCP configuration through the local Callosum host.
- `cmd/axon/interactive_{commands,mcp,mcp_probe,mcp_probe_test}.go`, `cmd/axon/terminal_callosum_mcp.go`, `docs/callosum.md`: list and probe MCP servers with `/mcp` on a Callosum host.

## Left out

- Ignored files and the untracked `axon-callosum` binary.
- `docs/plans`, `docs/research`, `docs/evidence`, `docs/task-notes`, `board-plum-lagoon.excalidraw`: internal working notes.
- `scripts/historybench`, `scripts/agentbench`: benchmarks built on private repositories and Axon's own Git history.

Links and README sections that point to these paths are dead here. `go install ...@latest` and `axon update` still refer to the original repository.

## Bringing in the history

`project-callosum` is public and Axon is private. Get the owner's approval before pushing this snapshot or its history.

Run this from the `project-callosum` root, on a branch, before committing the snapshot. If Axon has moved past the commit above, compare the newer changes first.

```sh
work=$(mktemp -d)
git clone --no-local --single-branch --branch main --no-tags ../axon "$work/axon"
git -C "$work/axon" reset --hard 145ffcb7d2c929e6952edda6864b91b6e6e61685
git -C "$work/axon" filter-repo --force \
  --path .gitignore --path .golangci.yml --path AGENTS.md --path CLAUDE.md \
  --path CHANGELOG.md --path GLOSSARY.md --path README.md --path go.mod --path go.sum \
  --path cmd/ --path internal/ --path docs/designs/ --path-regex '^docs/[^/]+\.md$' --path scripts/
git -C "$work/axon" filter-repo --force --invert-paths \
  --path scripts/agentbench/ --path scripts/historybench/ --path internal/codemode/quickjs.wasm
git -C "$work/axon" filter-repo --force --to-subdirectory-filter apps/axon

mv apps/axon "$work/snapshot"
git fetch "$work/axon" main
git merge --allow-unrelated-histories FETCH_HEAD
rsync -a "$work/snapshot/" apps/axon/
git status --short apps/axon
```

These steps apply to the snapshot as imported. The current tree lacks the native engine and the scripts and designs that served it, so restoring it over the merged history also shows those deletions.

For the snapshot, the final status should list only the uncommitted source work and the changes above. Commit that separately on top of the merge.

The filter steps were tried in a disposable clone: 515 commits became 472, and the resulting files differed from this snapshot only as listed above. That trial did not yet drop `quickjs.wasm`, a deleted binary found in old commits. The fetch, merge and restore steps have not been run. Filtering rewrites commit IDs and keeps author emails and commit messages, so review those and run a secret scanner before publishing.
