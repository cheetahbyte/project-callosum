# 0033 — Workspace switch in the interactive terminal

**Status:** Proposed · **Milestone:** M6

In the [interactive terminal](0020-terminal.md), `/cd PATH` (or `/workspace PATH`) moves the session to another workspace, such as a sibling checkout, without leaving the session. `/pwd` shows where the session works. Later turns and inspections run in the new workspace. The conversation does not move with the session. The terminal has no permission model ([0020](0020-terminal.md)), so a switch changes where runs work, never what they may do.

## Behavior and acceptance

- **Explicit path, taken literally.** PATH is the rest of the line after the command, with surrounding whitespace removed. `~`, `$VAR`, wildcards and quotes are not expanded or interpreted. A relative path is resolved against the current workspace, not the directory the process started in. The target must be an existing directory the user can read. `/cd` without a path is an error.
- **Later turns run there.** After a switch, every ordinary turn, contextual question, steering command, `/resume` and `/history` is performed by the runtime for the new workspace, which every turn names explicitly. Tools read and write there, and saved conversations and work history are those of that workspace. The terminal's own process does not change directory.
- **Conversation does not carry over.** A switch starts a new conversation: the next prompt starts it. `/resume ID` then continues only a conversation saved in the new workspace. Switching to the current workspace changes nothing and is reported.
- **A replaced workspace is refused, not used.** The session records which directory it chose, at start and at each switch. If the workspace path comes to name another directory (a retargeted symlink, a directory renamed away and replaced) or nothing, the next ordinary turn, `/resume` and `/history` are refused before anything runs: the message names the path, says it is no longer the directory the session chose and that `/cd PATH` chooses what it names now. The text is given back. `/pwd` says the same. `/cd` to that path chooses the new directory and starts a new conversation. Steering and questions about a run already working are not refused; they address that run, which started in the chosen directory.
- **Never while busy.** While a run or a side question is in flight, `/cd` and `/workspace` are refused and nothing changes. The text goes back to the input: into the editor when it is empty, otherwise into the history, where Up recalls it. The working run, its steering and the draft are not affected. `/pwd` works at any time.
- **Invalid paths keep the workspace.** A missing path, a file, an unreadable directory or an empty path is reported with the resolved path, the reason and "still in" with the current workspace. Nothing is sent and the conversation is unchanged. The text is given back for correction. For a path starting with `~` or containing `$` or wildcards, the message says the path was taken literally.
- **Starting workspace.** The session starts in the current directory. If that is not a usable directory, the session does not start.

Acceptance uses the real `callosum` binary, a loopback provider, a temporary `CALLOSUM_HOME` and two synthetic checkouts side by side, each with a file that names it. No live model and no user data.

## Boundary

The policy lives in a runtime package (`internal/workspace`), not in the terminal's command parsing. That package resolves and validates a requested workspace (`Scope.Switch`), detects a workspace path that no longer names the chosen directory (`Scope.Check`) and reports whether a move must drop what is bound to the previous workspace. It holds no grant. The terminal owns the commands, the busy check, the displayed state and the conversation it drops. The transport receives the workspace with each turn and inspection, and runs the command there.

## Non-goals and gaps

- No permissions: no grant, per-workspace lowering or restoring, or access display. Until the runtime trusts agents by default, terminal turns run without tools in every workspace ([0020](0020-terminal.md#transitional-limitation-turns-run-without-tools)).
- No shell-style conveniences: no `cd` without a path for home, no `cd -`, no expansion and no completion.
- Workspaces are compared by their cleaned absolute path and the file identity of the directory it named when chosen. A symlinked alias of a directory counts as another workspace. Pointing a replaced path back at the original directory makes it usable again without a switch.
- The identity check does not close a race: the path can change between the check and the runtime opening it for the turn, and the policy makes no promise about that window. A directory removed and recreated may reuse the old identity on file systems that reuse inode numbers. The runtime binds conversations to the real path (symlinks resolved), so two aliases of one directory share saved conversations.
- A hosted transport must also honor the turn's workspace. Only the in-process adapter exists.

## Decisions

- **Refuse a stale directory rather than change grants.** An earlier version lowered a write or native grant to read-only outside the starting directory and when that directory was replaced. It was removed with the terminal's permission model ([0020](0020-terminal.md)). The protection against acting on a directory nobody chose stays and now covers every workspace, not only the starting one: the session refuses it and asks for an explicit `/cd`.
- **Subprocess directory, not process `chdir`.** Setting the command's directory per turn keeps the policy explicit, avoids process-global state, and lets tests run sessions side by side.
- **Refuse while busy rather than queue.** A queued switch would change where a later turn runs while the user watches another one. Refusal keeps the text for resending.

## Proof

- Policy, directly: `internal/workspace/scope_test.go`. It covers literal resolution and refusal of `~`, `$VAR`, wildcards, quotes, files, missing and unreadable directories. It also covers a switch away and back, a switch to the same workspace, a failed switch that keeps the scope, a starting or switched-to path retargeted, replaced or removed (`TestReplacedWorkspaceIsStale`), and a switch to such a path choosing what it names now.
- Two checkouts with the session and its transport in the test process: `TestSwitchedWorkspaceRunsLaterTurnsThere` (`cmd/callosum/session_inprocess_test.go`). Each turn is saved in the checkout it ran in and offers no tools. A switch starts a new conversation while a failed switch continues the current one. `/resume` lists only the new workspace's conversations, no access or warning is shown, and the terminal process's directory is unchanged.
- Replaced workspace through the terminal: `TestReplacedWorkspaceIsRefused` (editor) and `TestReplacedWorkspaceIsRefusedWhenPiped`. The turn, `/resume`, `/resume ID` and `/history` are refused with nothing sent or run and the line given back, `/pwd` explains, and `/cd` to the path starts a new conversation there.
- Busy and steering: `TestSwitchWaitsWhileBusyAndKeepsSteering`. Invalid path given back: `TestFailedSwitchGivesThePathBack`. Unusable start: `TestSessionRefusesUnusableStartingWorkspace`.
- Through `callosum --interactive`: `TestInteractiveWorkspaceSwitch` (`cmd/callosum/session_test.go`). The turn is saved in the new checkout and not the original.
- Controlled mutations each failed the suite: removing the conversation reset, the stale-directory refusal of turns (editor and piped) or of inspections, the identity check in `Scope.Check` or `Scope.Switch`, or adding a tool flag to turns.