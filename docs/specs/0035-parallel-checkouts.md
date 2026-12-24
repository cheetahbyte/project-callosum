# 0035 — Parallel checkouts

**Status:** Proposed; implemented and verified locally (see [Proof](#proof)), not yet seen on screen · **Milestone:** M8 ([#15](https://github.com/cheetahbyte/project-callosum/issues/15), [#19](https://github.com/cheetahbyte/project-callosum/issues/19))

While an agent works in one checkout, the user starts a second assignment in a separate, clean checkout of the same repository, from the desktop app, reviews exactly what it changed and moves between the two. Evidence: [Git worktrees](../adr/0007-git-worktrees.md), the [single-writer rule](../../README.md#computers-and-capabilities), [trusted agents](../adr/0011-trusted-agents.md), [the ADE](0022-ade.md). The workspace code is adapted from the unmerged `callosum/m5-workspaces` branch (52cd1cf), without its removal.

## User outcome

- **Desktop.** The sidebar's New Checkout button (icon `plus.square.on.square`, below the selected project's checkouts) creates a checkout of the selected one's commit. The new checkout is listed with the project's other checkouts, selected, and opens a new conversation. A refusal is shown with the command's message and changes nothing. Review shows the new checkout's own changes. Selecting a checkout returns to its own conversations and review.
- **Command.** `callosum workspace create [--revision REV]` creates the checkout from the current directory and prints one JSON object and a newline: `{"version":1,"path":"…","base":"<full commit>","source":"…"}`. It contacts no model and needs no `SOMA_*` settings. On failure it prints to stderr only and exits 1. A usage error exits 2.

## Behavior and constraints

- **Runtime owns it.** `Runtime.CreateWorkspace` (`internal/runtime/linked.go`) picks the location (`workspaces/` in the data directory, outside every repository a user works in) and calls `workspace.Provision`. The command only parses arguments and encodes the result; the app only runs the command and navigates. Neither chooses a grant, a shell or a location ([ADR 0011](../adr/0011-trusted-agents.md)).
- **Clean, exact and separate.** The new checkout is a detached linked Git worktree at the full commit `REV` (default `HEAD`) resolved to. It has no modified, untracked or ignored files, even when the source has uncommitted work. `git worktree list` shows it, so the app lists it with no extra interface.
- **The source does not change.** Its files, index, `HEAD` and branches stay as they were. No branch or commit is created. Creating works while an agent run holds the source checkout.
- **A second assignment.** An agent run in the new checkout has its own writer slot, conversations and work history. A second agent run in the busy source is still refused.
- **Git is contained.** Callosum's Git commands run without repository hooks. Ambient `GIT_*` variables such as `GIT_DIR` are ignored. A root inside the repository, its Git directory, any of its checkouts, or reached through a symbolic link or another letter case is refused.
- **Navigation follows the user.** The app selects the new checkout only if the source is still selected when creation ends. If the user moved on, the new checkout is listed but the selection is kept. Only one creation runs at a time.

## Failure

Outside a Git repository, an unknown or option-like revision, a missing or relative data directory, or a root inside the repository: nothing is created and the error says why. If `git worktree add` fails, the reserved directory is removed only while it is still empty.

## Non-goals and gaps

- **No removal.** Neither Callosum nor the app deletes a created checkout. The unmerged branch's removal checks could not exclude a writer outside Callosum changing the checkout between the checks and the delete, so this slice deletes nothing. Remove one with `git worktree remove PATH`, which refuses a dirty checkout.
- **Review covers uncommitted changes only.** `callosum-review` compares against the checkout's `HEAD`. If an agent commits in the new checkout, Review no longer shows those changes against the base. The base is in the JSON, but nothing diffs against it yet.
- No branch management, merging back or pushing. No choice of revision in the app. No record of created checkouts in work history. Checkouts are not tied to a conversation.

## Acceptance

Deterministic, with temporary synthetic repositories, the installed Git and no model unless stated:

1. A created checkout is at the exact requested commit (also an older one, given abbreviated), detached, clean and listed by the source; the source's state, including uncommitted and untracked work, is unchanged; no branch is added.
2. Two created checkouts accept simultaneous writes and commits without seeing each other's files.
3. Each refusal above creates nothing and leaves the source unchanged. Ambient `GIT_DIR` and a `post-checkout` hook have no effect.
4. While an agent run holds the source, the runtime creates a checkout, and a second agent run there (through a loopback provider) writes only there. Its conversation belongs to the new checkout.
5. The command prints the JSON view, reports a refusal on stderr with empty stdout, and rejects other forms as usage errors.
6. The kit runs exactly `workspace create` in the selected checkout and decodes the view. A failing command, a different version and malformed JSON are distinct errors.
7. The app model lists and selects the created checkout with a new conversation. A refusal is shown and changes nothing. A selection changed during creation is kept. Nothing starts without a checkout or a command.
8. Against built binaries (`scripts/desktop-e2e.py`): from the main checkout with uncommitted work, the app creates a checkout. Its review is empty at the main checkout's commit. A confirmed new conversation there writes a file that only its review shows. The main checkout keeps its own changes.

## Proof

- 1–3: `go test ./internal/workspace` (`linked_test.go`).
- 4: `go test ./internal/runtime -run 'CreateWorkspace|CreatedWorkspace'` (`linked_test.go`).
- 5: `go test ./cmd/callosum -run TestWorkspaceCreatePrintsJSON`.
- 6–7: `swift test` in `apps/desktop-old` (`WorkspaceTests`, `WorkspaceCreationTests`).
- 8: `python3 scripts/desktop-e2e.py CALLOSUM CALLOSUM_REVIEW`.
- Controlled mutations each failed the suite: checking out `HEAD` instead of the base, dropping the root check, passing ambient `GIT_*`, reporting the unresolved source, skipping the new conversation, and navigating after the user moved on.
