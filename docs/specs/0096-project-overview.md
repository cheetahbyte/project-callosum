# 0096 — Project overview

**Status:** Accepted · M8 · [#26](https://github.com/cheetahbyte/project-callosum/issues/26)

Open a project and reach the intended session or workspace directly. No assistant, model request or GitHub connection is required.

At `bd8a336`, the [desktop sidebar](../../apps/desktop/sidebar.go) expands a project into at most five recent chats, then “Show more”. There is no workspace list or overview. `ReadProjectThreads` caps results at 100 recent threads across projects ([source](../../internal/runtime/clientread_all.go)). `ReadProject` lists attached workspace paths without branch or Git identity ([source](../../internal/runtime/projectread.go)). [`CheckoutFamily`](../../internal/workspace/family.go) verifies worktree roots by their common Git directory. `Runtime.Run` with an empty conversation already starts a direct session without an assistant ([test](../../internal/runtime/coding_conversation_test.go)).

## What the user sees

Choosing a project opens its overview with two lists:

- **Sessions:** every project conversation, newest first, with title, checkout, branch or detached commit, and live or waiting status. Assistants’ main chats are excluded. Opening a session shows that conversation in its saved checkout.
- **Workspaces:** each attached checkout and verified worktree of the project, with exact path, branch or detached commit, and linked session count. Opening a workspace shows its sessions without creating a conversation or starting work.

**New session** opens a draft in the chosen workspace. Only sending it starts a direct project conversation. It never selects, creates or requires an assistant. A project with no assistants looks and behaves the same.

The runtime owns these lists so every client agrees. Keep the sidebar as a shortcut. Activity and cleanup columns belong to [Workspace cleanup](0091-workspace-cleanup.md) (#15); this overview links to that view instead of duplicating eligibility, Keep or retirement. Cross-project decisions and recent outcomes belong to [Today](0092-today.md) (#25); the overview is scoped to one project.

## Identity, progress and failure

- Opening never substitutes a checkout. Before it opens or starts work, the runtime checks that the path is the same directory and belongs to the project’s Git family. If the branch changed since listing, show the current branch.
- A missing, replaced or unreadable checkout stays listed as unavailable with the reason. Its sessions stay readable. New sessions there are refused rather than redirected elsewhere.
- Show loading per list. Discard late results after switching projects. Listing has no side effects and needs no credentials.

## Non-goals

Workspace creation, removal or cleanup; cross-project views; assistant assignment; remote file browsing; changes to session transcripts.

## Acceptance checks

Use a disposable repository with two worktrees on different branches and direct runtime calls without a client or credentials. Verify the same results in the desktop app.

1. Start one session in each worktree. From the overview open each session and each workspace. Verify path, branch and conversation ID. Switch twice and verify again.
2. With more than 100 conversations, open the oldest from the overview.
3. Register a project with no assistant. Start a session from the overview. Verify it is a normal conversation in the selected checkout and no assistant exists afterwards.
4. Replace one worktree directory with another directory at the same path. Verify it is marked unavailable, its session reads, and a new session there is refused.

## Default

Page sessions newest first, without a fixed cap. The current 100-thread limit can hide the intended session, which check 2 rejects.
