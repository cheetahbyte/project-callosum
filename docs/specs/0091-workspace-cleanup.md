# 0091 — Manage workspaces and retire merged branches

**Status:** Accepted · M8 · [#15](https://github.com/cheetahbyte/project-callosum/issues/15)

See what is still using a checkout and let the runtime clean up finished work, even with the desktop closed. Ancestry merges need no model or GitHub connection; squash merges need provider proof.

At `bd8a336`, [runtime provisioning](../../internal/runtime/linked.go) supports detached and named [Git worktrees](../adr/0007-git-worktrees.md). [Parallel checkouts](0035-parallel-checkouts.md) deliberately omitted removal: an editor can write after the last clean check. A managed-looking path alone does not establish ownership.

## What the user sees

Open Workspaces in a project. Each row shows the exact checkout path, branch or detached commit, linked chats, current activity and cleanup status. Switching opens that checkout, never a substitute. For example:

| Checkout | Activity | Cleanup |
| --- | --- | --- |
| `fix/sidebar` | Idle | Merged into `main` · retires tomorrow at 09:00 |
| `feat/tabs` | Running tests | In use |
| `fix/login` | Idle | Untracked files |
| `feat/import` | Idle | Tip not contained in `main` |

The Mac overview always shows workspace status. A gear opens automatic cleanup settings. The workspace menu offers **Exclude from automatic cleanup** (Keep) and **Allow automatic cleanup** (Release). Retired checkouts appear under **Archived workspaces**, collapsed by default. **Restore workspace** returns the checkout to its original path and excludes it from further cleanup. A preview never changes Git. Show retirement in progress and record the time, checkout, branch, tip, target and actual outcome, including partial failures. Keep saved chats readable; don't silently resume them elsewhere.

## Defaults

- Off until enabled per project. Choose a local integration branch and a grace period (default 24 hours). Deleting the merged local branch is a separate opt-in. Never delete remote branches, the integration branch, the default branch or the primary checkout.
- Only automate named worktrees and branches the runtime can prove it created together. List manually created, detached and unverifiable legacy worktrees without touching them. No repository-wide branch pruning.
- The running runtime checks eligibility without a desktop client. Start the clock when it first verifies a merge below and all other checks pass. Display the reason for keeping it.
- **Ancestry merge:** the exact local branch tip is an ancestor of the chosen target. A newly provisioned branch still at its starting commit is not evidence of finished work; keep it.
- **Squash merge:** use a trusted pull request provider, initially GitHub. Require authenticated provider proof, not a commit message or branch name, that the head SHA at merge time of a squash-merged pull request equals the exact local tip, its base repository and branch match the project's remote and chosen target, and the resulting merge commit is reachable from the local target. Missing, stale or ambiguous proof keeps the checkout with that reason. A tip changed after the proven head is not merged.
- Reset the countdown on new work, changed tip, changed policy, lost eligibility or uncertain continuity. **Keep** or disabling cleanup cancels pending retirement. Never stop work to make a checkout eligible.

## No lost work

Recheck ownership, checkout identity, branch tip and merge proof at retirement; a squash proof must still name the current tip. Block on active or queued work, open managed terminals, locked worktrees, Git operations in progress, staged, unstaged, untracked or ignored files, or unknown state. Coordinate with new work so it either starts and blocks cleanup or sees the checkout as retired.

Retire the worktree before attempting branch removal. Preserve recoverable checkout contents and Git state against concurrent external writes; a final status check followed by deletion is insufficient. If preservation is unavailable, skip retirement. Show where to recover preserved data. Automatic permanent purging is out of scope.

Only remove the exact verified local ref if still merged and unused elsewhere, using a compare-and-delete against the verified tip so an advanced tip survives. On interruption, cancellation or conflicting Git updates, stop at a safe boundary, retain recovery data and report each completed step. Reconcile actual state after restart; never blindly repeat a deletion.

## Acceptance checks

Use a disposable local repository, a controlled clock and direct runtime calls without a client or credentials. Verify the same statuses in the desktop app.

1. Create two named checkouts with different chats. Switch twice and verify path, branch and chat. Merge one. Confirm preview and default settings leave both untouched.
2. Enable cleanup and branch deletion. Close the app. Verify no change just before the deadline, then retirement of only the merged checkout and its local branch. Reopen: inspect the outcome and read its chat. Repeat with branch deletion disabled; the branch remains.
3. Exercise Keep, an active job, ignored and untracked files, a squash merge without proof, a changed tip and a replaced directory. Confirm a specific reason, no removal and a fresh grace period after eligibility returns.
4. With a controlled provider fixture, retire a squash-merged checkout whose proof matches. Separately refuse proof naming another head, base repository or branch, an unreachable result commit, an unavailable provider and a tip advanced after the proven head (even an empty commit with an identical tree). Also keep a new unused branch at its starting commit.
5. Inject a late file write and separately advance the branch during retirement. Verify the exact bytes remain recoverable and the new tip survives. Interrupt between checkout and branch removal; restart and verify accurate partial status without replay.

## Decision

The user chose to support squash merges, only with the provider proof above. Ancestry merges remain the local, credential-free path.
