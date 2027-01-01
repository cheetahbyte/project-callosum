# 0005 — Terminal client

> See [Axon cutover](#axon-cutover--accepted) for the current terminal contract. Earlier interactive sessions and workspace switching below are historical.

One-shot CLI command, interactive terminal session, and workspace switching (`/cd`, `/pwd`).

## Contents

- [One-shot terminal command (0005)](#one-shot-terminal-command-0005)
- [Interactive terminal (0020)](#interactive-terminal-0020)
- [Workspace switch (0033)](#workspace-switch-0033)

---

## One-shot terminal command (0005)

**Status:** Proposed · **Milestone:** M1

The first interface is a command that runs one prompt and exits. It is not a TUI. A user should be able to pipe the answer into a file while watching progress separately.

### Behavior and acceptance

- `callosum --help` works without credentials, network access or creating application data. A usage error prints guidance on stderr and exits 2 without echoing the supplied input.
- `callosum --ephemeral "Explain this failure"` explicitly starts a non-retained run. [First inference](0001-execution-and-recovery.md#model-inference-0001) needed no workspace. A prompt, ephemeral or not, is an agent run with all local tools in the current directory, its workspace, and takes its [workspace lock](0003-tools-and-integrations.md#local-tools-0004); no flag enables them ([trusted agents](../adr/0011-trusted-agents.md)). The removed `--read-only`, `--allow-write` and `--allow-native` flags are unknown flags: a usage error that sends nothing. With a controlled stream that pauses after the first visible text, stdout must contain that text before the second chunk arrives. Do not duplicate it on completion.
- Write [progress and failures](0001-execution-and-recovery.md#observability-0003) to stderr, not stdout. Correlate progress and the final outcome by run ID even when no history is retained. A provider failure after the first chunk leaves the partial answer visible but exits nonzero and does not report success. No credentials or raw request dumps in diagnostics.
- Model, tool and saved text is data. Written to a terminal, its control characters other than newline and tab are shown in caret notation (`ESC` as `^[`), so it cannot set the title, write the clipboard, move the cursor or recolor the screen. A pipe or a file gets the text unchanged (`TestModelTextCannotControlTheTerminal`, `TestPipedPromptKeepsModelTextAsSent`).
- Interrupt a blocked request with Ctrl-C. Cancel through the runtime, stop admitting actions and exit 130 after shutdown. Do not claim an outstanding external effect was undone. Successful completion exits 0.
- For the complete M1 demo, run against a disposable checkout without any flag, exercise a tool and verify the resulting file and final answer, not the wording of progress messages.

### Scope

Use controlled responses for ordinary tests. Real Soma checks are opt-in. No interactive history, alternate screen, daemon or resume in the first inference slice. Callosum has no tool approval. Arguments may be visible to the OS; never use command arguments for secrets.

---

## Interactive terminal (0020)

**Status:** Proposed · **Milestone:** M6

With no prompt on a terminal, `callosum` starts a conversational session for routine work: type a prompt, watch the answer stream, interrupt it, send a follow-up, leave and come back. It is a client of the [headless runtime](../engineering.md#runtime-ownership) in the same process, not a second runtime. The [one-shot command](#one-shot-terminal-command-0005) is unchanged and remains the interface for pipes and scripts.

### Boundary

The terminal reaches Callosum only through a transport with three operations: send one turn and observe it, show saved work, and steer a working run. Its adapter (`cmd/callosum/transport.go`) calls `internal/runtime` in the session's own process: `Runtime.Run` for ordinary turns, questions and `/handoff` (a request with `HandoffOf`), `Conversations`, `Turns`, `RunRecord` and `Changes` for `/resume` and `/history`, `Context` for `/context`, and `Steer` for `/steer`. It renders the runtime's typed events and results; it starts no process, parses no text and passes no flags.

Consequences:

- Conversations, runs, recovery, deduplication, context limits, cancellation and tool selection stay owned by the runtime. The session opens no database itself and holds only the model and effort choices made for the session; the runtime resolves defaults.
- A conversation started in the terminal is an ordinary saved conversation: `callosum resume ID` shows it, and one started by the command can be resumed in the terminal. Inspection output is the one-shot command's, produced by the same code.
- A question asked during work is pinned to the run the session shows (`Request.FollowUpDuring`): the runtime answers it as a contextual follow-up while that run is the conversation's live one and refuses it otherwise, never as the conversation's next turn.
- The runtime selects coding tools. The terminal does not set an access mode.
- Runs work in the session's process. Ctrl-C requests cancellation through the turn’s context. An explicit forced exit ends the client process, not an individual run.

### Behavior and acceptance

- **Settings and skills.** `--model` and `--effort` choose session settings; `/model [NAME]` and `/effort [LEVEL]` inspect or change them ([0027](0002-configuration-and-models.md#configuration-and-model-selection-0027)). `/skills` lists skills offline and `/skill NAME PROMPT` activates one for a turn ([0028](0002-configuration-and-models.md#skills-0028)).

- **Start.** `callosum` with no arguments on a terminal, or with `--interactive`, prints a one-line banner with the workspace and any limits, then a prompt. `callosum --help` needs no credentials, network or application data. `--resume ID` continues a saved conversation: its transcript is shown first, and an unknown ID exits nonzero without a prompt. The session takes no tool flag and sets no permissions of its own: `--read-only`, `--allow-write` and `--allow-native` are a usage error (exit 2, no session), and the banner, idle prompt and `/pwd` show no access mode or permission warning. `--max-requests N`, `--max-calls N` and `--timeout D` bound each ordinary turn as they bound a [one-shot run](0001-execution-and-recovery.md#run-budgets-and-long-checks-0026), are checked against the same bounds before the session starts (an invalid value is a usage error) and are shown in the banner. Contextual questions and `/steer` never take them. Every turn is an ordinary saved run, performed in the session's process.
- **Multi-turn.** The first prompt starts a conversation; each later prompt is a follow-up to it. A second prompt whose answer depends on the first receives the earlier turn as context (observable in the provider's request).
- **Streaming.** With a provider that pauses after the first text, that text is on screen before the second chunk arrives. Text is not duplicated at completion.
- **Progress.** While waiting, a status shows the run is working, its elapsed time and the current request or tool. Each finished tool operation leaves one line with its name and outcome; a shell command's line says how the command ended instead (`exit 1`, `exit 0`, `timeout`, `cancelled` or `launch failed`), so a failing check and its passing retest look different. A run ends with one summary line: outcome, elapsed time, reported tokens and the run ID. On a terminal, status and summaries are dimmed and the status is transient; a failed tool line and a summary of a run that did not complete are not dimmed, tool lines start with `· ` to stand apart from answer text without color, and the status fits the width, leaving out key hints that do not fit whole; otherwise output is plain lines with no control sequences. `NO_COLOR` disables color. On a terminal, control characters in answers, notices, tool names and saved records are shown in caret notation and never obeyed; a pipe gets answer text unchanged.
- **Interrupt.** Ctrl-C during a run cancels it through the runtime (the turn's context, the same path as an interrupted one-shot command), keeps partial text visible, reports the run as cancelled and returns to the prompt with the conversation intact. The accepted cancellation is in the run's record. The next prompt continues the conversation. In editor mode cancellation also reaches pending side questions. The draft stays editable, but submissions during cancellation are returned unsent. If cancellation has not settled after two seconds, the live status offers Ctrl-C again to exit with status 130 after restoring the terminal. Until then, another Ctrl-C reports that cancellation is still pending. Forced exit does not claim that cancellation was recorded. Line-oriented mode continues to wait. Ctrl-C at an idle prompt does not exit; Ctrl-D or `/quit` does. Nothing is claimed about undoing external effects.
- **Failure.** A provider failure leaves partial text visible, shows the failure and returns to the prompt. A turn the runtime refuses, or one that needs a `SOMA_*` setting that is not set, sends nothing and says why. The session exits 0 on a normal quit regardless of earlier run outcomes.
- **Resume.** `/resume` lists saved conversations of the workspace; `/resume ID` shows the transcript and makes it the current conversation; `/new` starts a fresh one. `/history RUN_ID` and `/history --path PATH` show the work history as the one-shot command does. None of these contacts the model. `/cd PATH` and `/pwd` switch and show the workspace ([0033](#workspace-switch-0033)). `/job run COMMAND`, `/jobs`, `/job output ID`, `/job stop ID` and `/job remove ID` host the runtime's [background jobs](0006-automation-and-jobs.md#background-jobs-0031) in the session's process. Recovery notices of earlier runs, which the runtime reports before a turn, are shown.
- **Input.** A line is a prompt; a trailing `\` continues it on the next line. Lines starting with `/` are commands; `/help` lists them; an unknown one is an error that sends nothing. Blank lines send nothing. On a terminal, input stays editable while work is in flight and Up recalls previous messages. A partial slash-command name offers matching commands; Up and Down choose a match and Tab fills it without executing it. Enter still submits the draft as typed. Enter while working sends a [contextual follow-up](0001-execution-and-recovery.md#follow-ups-and-steering-0013), not an ordinary turn or a correction. The follow-up has no tools, can be refused if its intended run is no longer live, and leaves the primary conversation unchanged. Refused follow-ups are kept as drafts or in history. `/steer MESSAGE` explicitly changes the working run at its next safe boundary. Terminal settings are restored on exit.
- **Editor panels.** `/pick model` discovers selectable Soma targets, and `/pick resume` selects a saved conversation in the workspace. The existing text commands are unchanged. Ctrl-R or Ctrl-/ searches the displayed transcript without changing the draft. Up and Down select a result, Enter accepts it, and Ctrl-G closes the panel. Search shows a matching line; it does not seek the terminal’s scrollback.
- **Non-interactive.** With stdin not a terminal, lines are read as prompts until EOF, which makes the session scriptable and testable; the one-shot command remains the better tool for pipes.

Acceptance uses the session's transport in the test process and the real `callosum` binary, a loopback provider with controlled responses, a temporary `CALLOSUM_HOME` and workspace, and a real pseudo-terminal for Ctrl-C, echo and control-sequence behavior. No live model and no user data.

### Coding tools by default

[ADR 0011](../adr/0011-trusted-agents.md) applies to ordinary turns. `TestInteractiveRepairWithoutFlags` launches a real pseudo-terminal, reads and edits a fixture, and verifies the shell check succeeds. Questions during a live run remain independent text exchanges.

### Non-goals and gaps

No alternate screen, Markdown rendering, tool approval prompts, terminal permission modes, ephemeral sessions or Windows support.

Compatibility gaps against the earlier subprocess transport, which ran `callosum` once per turn:

- **No per-run forced stop.** The fallback exits the whole process. Unfinished runs may be recovered on the next durable prompt; the client cannot guarantee a terminal run record or undo external effects. Session-owned jobs rely on their existing owner-death handling on this path.
- **One process, one environment.** The `SOMA_*` settings and `CALLOSUM_HOME` are read once at start, not per turn. A crash in a run ends the session.
- **Progress vocabulary.** The session shows what it tracks (answer text, the current request or tool, one line per finished tool, the summary) from typed events. Other events (recovery, project guidance, delegation, steering delivery, unknown effects) are shown as the one-shot command words them. The `side_of=` line and the "this follow-up is answered separately" notice of a question are no longer repeated in its answer block, which already says so.
- **Failures are worded once.** A failed inspection or steering shows the reason itself, not the reason followed by "callosum resume exited with status 1". A refused turn shows the refusal alone, not followed by "no run reported, exit status 1".
- **A side run never becomes the conversation.** A prompt sent to a conversation that another process is working is answered as a follow-up, as before, but the session now stays in its conversation instead of adopting the follow-up's.
- **No hidden flag.** `--live-follow-up`, which existed only for the subprocess transport, is removed from the command.

### Decisions

- **The runtime in process, not a subprocess.** The first transport ran the `callosum` binary per turn and parsed its diagnostics, because the run path lived in `package main`. That path is now `internal/runtime`, so the session calls it directly and renders typed events. The transport seam stays for a hosted adapter. Cost: a run cannot be force-stopped apart from the session.
- **Editor on a terminal.** The session owns editing while preserving Ctrl-C as a real signal. Piped input stays line-oriented.
- **No terminal permissions.** The terminal neither grants nor lowers tool access, per workspace or otherwise, and passes no tool flag. Trust belongs to the runtime; a client-side mode would duplicate it and disappear when the runtime trusts agents by default. Protection against an unexpectedly replaced workspace stays: the session refuses a stale workspace directory rather than changing what a run may do ([0033](#workspace-switch-0033)).
- **Session-wide limits.** Limit flags and `--timeout` given at start are repeated for every ordinary turn; an unset one keeps the runtime's default, and the timeout defaults to 30 minutes as for a prompt. A follow-up takes no limits, and steering runs nothing.

### Proof

Tests use a loopback Soma provider and a temporary data directory and workspace. The transport is tested directly in the test process (`cmd/callosum/transport_test.go`, `session_inprocess_test.go`); the session's rendering with a scripted transport (`internal/terminal`); and terminal behavior with the real `callosum` binary on a real pseudo-terminal (`cmd/callosum/pty_*_test.go`, `terminal_test.go`). The runtime's part is proven without any client in `internal/runtime` (`TestLifePinnedFollowUpNeverContinuesTheConversation`, `TestLifePinnedFollowUpNeedsItsConversation` and the lifecycle tests).

- **Start:** `TestNoArgumentsOnTerminalStartsSession` (no access label, coding tools offered) and `TestHelpOnTerminalPrintsUsage`; tool flags refused on a pseudo-terminal in `TestToolFlagOnTerminalIsUsageError` and when piped in `TestSessionUsageErrors`; `--resume ID` and an unknown ID in `TestResumeInTerminal`; invalid limits in `TestSessionUsageErrors`.
- **Limits:** `--timeout` ending the first and the continuing turn on a pseudo-terminal, with the request and call limits accepted and shown, in `TestTerminalLimitsBoundEveryOrdinaryTurn`; `--timeout` ending a turn without Ctrl-C in `TestTerminalTimeoutBoundsOrdinaryTurn` and `TestTransportTimeoutEndsTurn`; the bounds accepted and shown when piped in `TestInteractivePipedLimits`; a limit outside the runtime's bounds refused in `TestTransportRefusesLimitsOutsideTheRuntimeBounds`; a question and `/steer` during a limited turn in `TestTerminalLimitsLeaveFollowUpAndSteeringAlone`. That request and call limits stop a tool-enabled turn is not provable through the terminal until turns have tools; the runtime's and the one-shot command's tests cover it ([0026](0001-execution-and-recovery.md#run-budgets-and-long-checks-0026)).
- **Multi-turn:** `TestTransportTurnsShareConversation`; `TestInteractivePipedConversation`.
- **Streaming:** `TestTransportTextArrivesBeforeNextChunk`.
- **Progress:** tool line in `internal/terminal/session_test.go` (`TestToolOperationLeavesOneLine`, with tool events from a scripted transport); every shell ending in `TestShellLineSaysHowTheCommandEnded` and, with real commands on a pseudo-terminal, `TestTerminalShowsHowShellCommandsEnded` and `scripts/pty-dogfood-smoke.py`; summaries and no line of the command's progress vocabulary in `TestScriptedSessionInput`; status erased before text, dimming and `NO_COLOR` in `TestCtrlCInterruptsRunAndConversationContinues` and `TestCtrlCAtIdlePromptDoesNotExit`; no control sequences when piped in `TestInteractivePipedConversation`; model text that cannot control the terminal in `TestTerminalShowsControlSequencesInWorkAsText` and, on a pseudo-terminal, `TestModelTextCannotControlTheTerminal`; piped answer text kept as sent in `TestPipedSessionKeepsAnswerTextAsSent`.
- **Interrupt:** Ctrl-C byte on the pseudo-terminal in `TestCtrlCInterruptsRunAndConversationContinues`; the recorded cancellation and the continued conversation in `TestTransportCancelKeepsConversation`; an early repeat in `TestCtrlCWhileBusyKeepsDraft`, an unresponsive transport in `TestUnresponsiveRunCanBeAbandonedAfterInterrupt`, and a pending question, retained draft and restored echo on a PTY in `TestCtrlCKeepsDraftWhileCancellingPendingQuestion`; idle Ctrl-C in `TestCtrlCAtIdlePromptDoesNotExit`. That a killed owner leaves no native shell running is proven on the process that owns the shell in `TestKilledCommandLeavesNoShellRunning` (`cmd/callosum/shell_owner_unix_test.go`): the one-shot command with an explicit `--allow-native` is killed during a shell call. The session owns the shells of its turns the same way, through the same runtime, once its turns have tools.
- **Failure:** `TestTransportProviderFailureKeepsPartialText`; `TestFailedRunKeepsPartialTextAndQuitExitsZero`; a missing setting in `TestTransportNeedsSomaSettingsOnlyForTurns`; a failed inspection reported once in `TestFailedInspectionIsReportedOnce`.
- **Resume:** `/resume`, `/resume ID`, `/history RUN_ID` in `TestResumeInTerminal`; every inspection, per workspace and without the model, in `TestTransportInspectsSavedWork`; `/new` in `TestScriptedSessionInput`.
- **Input:** slash completion without model dispatch in `TestTerminalSlashCompletionFillsWithoutDispatch`; continuation, blank lines and unknown commands in `TestScriptedSessionInput`; prompts named like a subcommand or starting with `-`, with limits, in `TestTransportSendsAnyPromptAsIs`; draft retention in `TestDraftTypedDuringRunSurvivesCompletion`; contextual questions and explicit steering, neither offered tools, in `TestTerminalFollowUpAndSteering` and, in process and concurrently with the working turn, `TestTransportQuestionAndSteeringDuringWork`; a finished target refused without dispatch in `TestTransportLateFollowUpIsUnsendable` and given back in `TestLateQuestionReturnsToDraft`; a `/resume ID` refused in a replaced workspace given back in `TestReplacedWorkspaceIsRefused`; restored settings after Ctrl-D and SIGTERM in `TestCtrlCInterruptsRunAndConversationContinues` and `TestTerminationDuringRunRestoresTerminal`.
- **Non-interactive:** `TestInteractivePipedConversation`.

Controlled mutations each failed the named test: sending a question without its pin (`TestTransportLateFollowUpIsUnsendable`), and a shell guard that does not kill its group (`TestKilledCommandLeavesNoShellRunning`).

Divergences and limits found while implementing:

- A prompt is data, not a command line: one named `resume`, `history`, `ask`, `steer` or `handoff` is sent as written, also with limits. The subprocess transport had to refuse it.
- A killed owner cannot stop its native shell itself, because the shell runs in its own process group. That group's leader is a guard that kills the group once the owner's end of a pipe closes. Descendants that leave the group may survive.
- SIGTERM and SIGHUP stop the current run and exit with status 128 plus the signal number, once the run has its terminal record.
- Without a terminal on stdin no prompt is printed; the banner, notices and summaries still go to stderr.
- In the terminal editor, the open answer, progress and input occupy separate redrawable rows.
- Without `--timeout`, each turn is bounded by 30 minutes. A turn that reaches its bound fails with the runtime's deadline failure.
- A run without tools reports no request number, so its status shows only the elapsed time.
- Pseudo-terminal tests were run on macOS; on Linux the relevant packages cross-compile but PTY tests have not been run.

---

## Workspace switch (0033)

**Status:** Proposed · **Milestone:** M6

In the [interactive terminal](#interactive-terminal-0020), `/cd PATH` (or `/workspace PATH`) moves the session to another workspace, such as a sibling checkout, without leaving the session. `/pwd` shows where the session works. Later turns and inspections run in the new workspace. The conversation does not move with the session. The terminal has no permission model ([0020](#interactive-terminal-0020)), so a switch changes where runs work, never what they may do.

### Behavior and acceptance

- **Explicit path, taken literally.** PATH is the rest of the line after the command, with surrounding whitespace removed. `~`, `$VAR`, wildcards and quotes are not expanded or interpreted. A relative path is resolved against the current workspace, not the directory the process started in. The target must be an existing directory the user can read. `/cd` without a path is an error.
- **Later turns run there.** After a switch, every ordinary turn, contextual question, steering command, `/resume` and `/history` is performed by the runtime for the new workspace, which every turn names explicitly. Tools read and write there, and saved conversations and work history are those of that workspace. The terminal's own process does not change directory.
- **Conversation does not carry over.** A switch starts a new conversation: the next prompt starts it. `/resume ID` then continues only a conversation saved in the new workspace. Switching to the current workspace changes nothing and is reported.
- **A replaced workspace is refused, not used.** The session records which directory it chose, at start and at each switch. If the workspace path comes to name another directory (a retargeted symlink, a directory renamed away and replaced) or nothing, the next ordinary turn, `/resume` and `/history` are refused before anything runs: the message names the path, says it is no longer the directory the session chose and that `/cd PATH` chooses what it names now. The text is given back. `/pwd` says the same. `/cd` to that path chooses the new directory and starts a new conversation. Steering and questions about a run already working are not refused; they address that run, which started in the chosen directory.
- **Never while busy.** While a run or a side question is in flight, `/cd` and `/workspace` are refused and nothing changes. The text goes back to the input: into the editor when it is empty, otherwise into the history, where Up recalls it. The working run, its steering and the draft are not affected. `/pwd` works at any time.
- **Invalid paths keep the workspace.** A missing path, a file, an unreadable directory or an empty path is reported with the resolved path, the reason and "still in" with the current workspace. Nothing is sent and the conversation is unchanged. The text is given back for correction. For a path starting with `~` or containing `$` or wildcards, the message says the path was taken literally.
- **Starting workspace.** The session starts in the current directory. If that is not a usable directory, the session does not start.

Acceptance uses the real `callosum` binary, a loopback provider, a temporary `CALLOSUM_HOME` and two synthetic checkouts side by side, each with a file that names it. No live model and no user data.

### Boundary

The policy lives in a runtime package (`internal/workspace`), not in the terminal's command parsing. That package resolves and validates a requested workspace (`Scope.Switch`), detects a workspace path that no longer names the chosen directory (`Scope.Check`) and reports whether a move must drop what is bound to the previous workspace. It holds no grant. The terminal owns the commands, the busy check, the displayed state and the conversation it drops. The transport receives the workspace with each turn and inspection, and runs the command there.

### Non-goals and gaps

- No permissions: no grant, per-workspace lowering or restoring, or access display. Ordinary turns use the same [runtime defaults](../adr/0011-trusted-agents.md) in each workspace.
- No shell-style conveniences: no `cd` without a path for home, no `cd -`, no expansion and no completion.
- Workspaces are compared by their cleaned absolute path and the file identity of the directory it named when chosen. A symlinked alias of a directory counts as another workspace. Pointing a replaced path back at the original directory makes it usable again without a switch.
- The identity check does not close a race: the path can change between the check and the runtime opening it for the turn, and the policy makes no promise about that window. A directory removed and recreated may reuse the old identity on file systems that reuse inode numbers. The runtime binds conversations to the real path (symlinks resolved), so two aliases of one directory share saved conversations.
- A hosted transport must also honor the turn's workspace. Only the in-process adapter exists.

### Decisions

- **Refuse a stale directory rather than change grants.** An earlier version lowered a write or native grant to read-only outside the starting directory and when that directory was replaced. It was removed with the terminal's permission model ([0020](#interactive-terminal-0020)). The protection against acting on a directory nobody chose stays and now covers every workspace, not only the starting one: the session refuses it and asks for an explicit `/cd`.
- **Subprocess directory, not process `chdir`.** Setting the command's directory per turn keeps the policy explicit, avoids process-global state, and lets tests run sessions side by side.
- **Refuse while busy rather than queue.** A queued switch would change where a later turn runs while the user watches another one. Refusal keeps the text for resending.

### Proof

- Policy, directly: `internal/workspace/scope_test.go`. It covers literal resolution and refusal of `~`, `$VAR`, wildcards, quotes, files, missing and unreadable directories. It also covers a switch away and back, a switch to the same workspace, a failed switch that keeps the scope, a starting or switched-to path retargeted, replaced or removed (`TestReplacedWorkspaceIsStale`), and a switch to such a path choosing what it names now.
- Two checkouts with the session and its transport in the test process: `TestSwitchedWorkspaceRunsLaterTurnsThere` (`cmd/callosum/session_inprocess_test.go`). Each turn is saved in the checkout it ran in and offers coding tools. A switch starts a new conversation while a failed switch continues the current one. `/resume` lists only the new workspace's conversations, no access or warning is shown, and the terminal process's directory is unchanged.
- Replaced workspace through the terminal: `TestReplacedWorkspaceIsRefused` (editor) and `TestReplacedWorkspaceIsRefusedWhenPiped`. The turn, `/resume`, `/resume ID` and `/history` are refused with nothing sent or run and the line given back, `/pwd` explains, and `/cd` to the path starts a new conversation there.
- Busy and steering: `TestSwitchWaitsWhileBusyAndKeepsSteering`. Invalid path given back: `TestFailedSwitchGivesThePathBack`. Unusable start: `TestSessionRefusesUnusableStartingWorkspace`.
- Through `callosum --interactive`: `TestInteractiveWorkspaceSwitch` (`cmd/callosum/session_test.go`). The turn is saved in the new checkout and not the original.
- Controlled mutations each failed the suite: removing the conversation reset, the stale-directory refusal of turns (editor and piped) or of inspections, the identity check in `Scope.Check` or `Scope.Switch`, or adding a tool flag to turns.

## Axon cutover — Accepted

`axon` opens the Callosum terminal in the current workspace. `--callosum` remains an alias. Resume uses Callosum history only. If the host cannot start, explain the failure rather than falling back to another engine. Keep normal editing, progress, cancellation and detach behavior. Native session files, RPC hosting and standalone execution stay with the separate legacy binary. Test ordinary and explicit invocation, resume and a missing runtime. Homebrew users can install the runtime alone or install Axon with its runtime from the same tap.

## Axon TUI slash commands — Proposed

Restore the eight remaining interactive commands through Callosum. Keep the existing command names, keyboard controls and results. `/context` and `/tasks` inspect real data; `/scoped` filters the picker. `/cd` switches workspace without moving history. `/ro` uses runtime restrictions. `/btw` asks separately without redirecting work. `/compact` reduces active context while preserving recoverable history; `/handoff` continues in a fresh conversation from a summary. Failed or cancelled operations must preserve the current session and drafts. Verify each against its SDK or runtime boundary, without the former engine.
