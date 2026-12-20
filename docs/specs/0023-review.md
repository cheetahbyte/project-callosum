# 0023 — Checkout review

**Status:** Proposed · **Milestone:** M8

The desktop ADE shows the uncommitted changes in the exact checkout, often a linked [Git worktree](../adr/0007-git-worktrees.md), before work continues there. See the [roadmap](../roadmap.md).

## Behavior

`callosum-review --cwd PATH [--untracked] [--timeout 30s]` prints one JSON object to stdout:

```json
{"root": "/abs/checkout", "head": "<commit id or empty>", "branch": "<short name or empty>",
 "files": [{"path": "dir/a b.txt", "status": "MM", "diff": "diff --git ...", "truncated": false}]}
```

- `root` is the top level of the work tree that contains PATH. A linked worktree reports its own root. `head` is the full commit ID, or empty on an unborn branch. `branch` is empty when HEAD is detached.
- `files` follows `git status` order. Ignored files are omitted. `path` is relative to `root` and unquoted, so spaces are kept. `status` is Git's porcelain v2 `XY` code (index, then work tree; `.` means unchanged), for example `M.`, `.M`, `MM`, `A.`, `.D`, `R.` or `UU`. Untracked files are `??`.
- `diff` is one patch per path, from HEAD (or the empty tree) to the working tree. It covers staged and unstaged changes together. A rename includes both paths. Binary changes appear as Git's `Binary files ... differ` line.
- Untracked files are listed with an empty diff by default. `--untracked` renders a new-file diff for each one. It reads through the checkout root without following symlinks: a symlink is shown as its target text.

## Safety

The command only reads. It passes `--no-optional-locks`, so Git does not refresh or rewrite the index. It runs no program the repository or user configuration chooses: no external diff (`--no-ext-diff`, `GIT_EXTERNAL_DIFF`), textconv (`--no-textconv`), filter driver (every configured `filter.*` command is cleared, and attributes are read from the empty tree) or fsmonitor hook. It drops inherited `GIT_*` variables so that `GIT_DIR` or `GIT_WORK_TREE` cannot redirect it. Submodules appear as summary lines only.

## Limits and failure

- Each file diff is capped at 256 KiB and all diffs together at 4 MiB. Diffs are produced for the first 500 files. A file whose diff is cut short or left out keeps its path and status and has `truncated: true`. Git output is never read beyond these limits.
- If `git status` output exceeds 8 MiB, or the directory is missing, outside a work tree, or Git fails or times out, the command exits 1. It prints a message to stderr and nothing to stdout. Usage errors exit 2.
- Bytes that are not valid UTF-8 in paths or diffs become U+FFFD in the JSON. This is a known limitation.

## Non-goals

Reviewing committed history, staging, editing or discarding changes, showing ignored files or submodule contents, and the desktop UI itself.

## Acceptance

`go test ./internal/review ./cmd/callosum-review` uses synthetic repositories with isolated Git configuration. The tests cover:

- Staged-and-unstaged, renamed and deleted files, and paths with spaces, inspected from a subdirectory.
- A linked worktree on its own branch, independent of the main checkout.
- Unborn and detached HEAD.
- Untracked files listed without contents by default, rendered on request, symlinks not followed and ignored files omitted.
- Configured external diff, diff command, textconv, clean and smudge filters (from `.gitattributes` and `info/attributes`), fsmonitor and `GIT_EXTERNAL_DIFF` never running. Controlled mutations showed that removing `--no-ext-diff`, `--no-textconv`, filter clearing or the fsmonitor override each fails the test. The empty-tree attribute source and the redundant lock flag are extra layers that no test isolates.
- Inherited `GIT_DIR` and `GIT_WORK_TREE` ignored.
- Per-file, file-count and status-size limits reported as truncation or failure.
- The index left byte-for-byte unchanged with an unchanged modification time.
- The exact JSON keys, exit codes and stderr-only failures of the command.
