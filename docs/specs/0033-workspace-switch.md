# 0033 — Workspace switch in the interactive terminal

**Status:** Proposed · **Milestone:** M6

In the [interactive terminal](0020-terminal.md), `/cd PATH` (or `/workspace PATH`) moves the session to another workspace, such as a sibling checkout, without leaving the session. `/pwd` shows where the session works and with which access. Later turns and inspections run in the new workspace. Neither the conversation nor a grant to change files or execute commands moves with the session.

## Behavior and acceptance

- **Explicit path, taken literally.** PATH is the rest of the line after the command, with surrounding whitespace removed. `~`, `$VAR`, wildcards and quotes are not expanded or interpreted. A relative path is resolved against the current workspace, not the directory the process started in. The target must be an existing directory the user can read. `/cd` without a path is an error.
- **Later turns run there.** After a switch, every ordinary turn, contextual question, steering command, `/resume` and `/history` runs the command in the new workspace (working directory and `PWD`). Tools read and write there, and saved conversations and work history are those of that workspace. The terminal's own process does not change directory.
- **Conversation does not carry over.** A switch starts a new conversation: the next prompt starts it. `/resume ID` then continues only a conversation saved in the new workspace. Switching to the current workspace changes nothing and is reported.
- **Grants are scoped to the starting workspace.** `--allow-write` and `--allow-native` apply only in the workspace where the session started. Elsewhere, turns are read-only. The switch line says so, and so do `/pwd` and the idle prompt. Switching back restores the grant, prints a line about it and, for `--allow-native`, prints the warning again. No tools and `--read-only` stay unchanged. Side questions stay without tools.
- **Never while busy.** While a run or a side question is in flight, `/cd` and `/workspace` are refused and nothing changes. The text goes back to the input: into the editor when it is empty, otherwise into the history, where Up recalls it. The working run, its steering and the draft are not affected. `/pwd` works at any time.
- **Invalid paths keep the workspace.** A missing path, a file, an unreadable directory or an empty path is reported with the resolved path, the reason and "still in" with the current workspace. Nothing is sent and the conversation and grant are unchanged. The text is given back for correction. For a path starting with `~` or containing `$` or wildcards, the message says the path was taken literally.
- **Starting workspace.** The session starts in the current directory. If that is not a usable directory, the session does not start.

Acceptance uses the real `callosum` binary, a loopback provider, a temporary `CALLOSUM_HOME` and two synthetic checkouts side by side, each with a file that names it. No live model and no user data.

## Boundary

The policy lives in a runtime package (`internal/workspace`), not in the terminal's command parsing. That package resolves and validates a requested workspace and scopes a grant to its origin (`Scope.Switch` and `Scope.Grant`). It also reports whether the move must drop what is bound to the previous workspace. The terminal owns the commands, the busy check, the displayed state and the conversation it drops. The transport receives the workspace with each turn and inspection, and runs the command there.

## Non-goals and gaps

- No in-session grant changes: to use `--allow-write` or `--allow-native` in another workspace, start a session there.
- No shell-style conveniences: no `cd` without a path for home, no `cd -`, no expansion and no completion.
- Workspaces are compared by their cleaned absolute path. A symlinked alias of the starting directory, or one of its subdirectories, counts as another workspace and is read-only. The starting workspace must also still be the same directory: the scope records its file identity at start and checks it on every switch and each time a turn asks for its grant. If the path now names another directory (a retargeted symlink, a directory renamed away and replaced) or nothing, turns there are read-only, and the switch line and `/pwd` say why. Pointing the path back at the original directory restores the grant.
- The identity check does not close a race: the path can change between the check and the command opening it for the turn, and the policy makes no promise about that window. A directory removed and recreated may reuse the old identity on file systems that reuse inode numbers. The command binds conversations to the real path (symlinks resolved), so two aliases of one directory share saved conversations.
- A hosted transport must also honor the turn's workspace. Only the subprocess adapter exists.

## Decisions

- **Lower to read-only, do not drop to no tools.** Typing a path is an explicit act. Read-only matches what the user granted, minus changes and execution, so a sibling checkout stays inspectable. Write and native grants were given for one directory and do not follow silently. Example: `callosum --allow-write` in `a`, then `/cd ../b`: turns in `b` offer `list` and `read` only. `/cd ../a` offers `write` and `edit` again.
- **Subprocess directory, not process `chdir`.** Setting the command's directory per turn keeps the policy explicit, avoids process-global state, and lets tests run sessions side by side.
- **Refuse while busy rather than queue.** A queued switch would change where a later turn runs while the user watches another one. Refusal keeps the text for resending.

## Proof

- Policy, directly: `internal/workspace/scope_test.go`. It covers literal resolution and refusal of `~`, `$VAR`, wildcards, quotes, files, missing and unreadable directories. It also covers grant lowering and restoration for each grant, subdirectories, a switch to the same workspace, a failed switch that keeps the scope, and a starting path retargeted, replaced or removed, both on return and while still in it.
- Two checkouts with the real binary: `TestSwitchedWorkspaceRunsLaterTurnsThere` (`internal/terminal/workspace_test.go`). Turns read the file of the active checkout. Tools offered change with the grant. A switch starts a new conversation while a failed switch continues the current one. `/resume` lists only the new workspace's conversations, and the terminal process's directory is unchanged.
- Replaced starting workspace through the terminal: `TestReturnToReplacedStartingWorkspaceStaysReadOnly`. The turn is sent read-only and nothing claims the grant was restored.
- Busy and steering: `TestSwitchWaitsWhileBusyAndKeepsSteering`. Invalid path given back: `TestFailedSwitchGivesThePathBack`. Unusable start: `TestSessionRefusesUnusableStartingWorkspace`.
- Through `callosum --interactive`: `TestInteractiveWorkspaceSwitch` (`cmd/callosum/session_test.go`). The turn is saved in the new checkout and not the original.
- Controlled mutations each failed the suite: removing the subprocess directory, the conversation reset, the busy refusal, grant lowering or the readability check, or sending the start grant after a switch. So did dropping the identity check from `Scope.Grant`.
