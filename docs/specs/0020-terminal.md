# 0020 — Interactive terminal

**Status:** Proposed · **Milestone:** M6

`callosum-tui` is a conversational terminal for routine work: type a prompt, watch the answer stream, interrupt it, send a follow-up, leave and come back. It is a client of the `callosum` command, not a second runtime. The [one-shot command](0005-terminal.md) is unchanged and remains the interface for pipes and scripts.

## Boundary

The terminal reaches Callosum only through a transport with two operations: send one turn and observe it, and run one inspection command. The first adapter starts the `callosum` binary per turn (`callosum [TOOL FLAG] "prompt"`, then `callosum [TOOL FLAG] resume ID "follow-up"`) and reads its answer from stdout and its `key=value` progress from stderr. Inspection runs `callosum resume [ID]` and `callosum history ...` verbatim.

Consequences:

- Conversations, runs, recovery, deduplication, context limits and authority stay owned by the command. The terminal opens no database and holds no credentials beyond passing its environment through.
- A conversation started in the terminal is an ordinary saved conversation: `callosum resume ID` shows it, and one started by the command can be resumed in the terminal.
- Later commands (`ask`, `steer`, a hosted client) are new transport operations or adapters, not changes to the session.
- The adapter depends on the command's stderr vocabulary (`conversation=`, `run=`, `outcome=`, `request=`, `tool=`, `state=`, `callosum:` lines). Unrecognized lines are shown as notices, never dropped. A structured event output from the command would replace this parsing; see gaps.

## Behavior and acceptance

- **Start.** `callosum-tui` prints a one-line banner with the workspace and access, then a prompt. `callosum-tui --help` needs no credentials, network or application data. `--resume ID` continues a saved conversation: its transcript is shown first, and an unknown ID exits nonzero without a prompt. `--read-only`, `--allow-write` and `--allow-native` grant that access to every run of the session and are always visible in the prompt; `--allow-native` prints the command's warning at start. The binary is `--callosum PATH`, else `CALLOSUM_BIN`, else `callosum` beside the executable, else on `PATH`; a missing one is a clear error.
- **Multi-turn.** The first prompt starts a conversation; each later prompt is a follow-up to it. A second prompt whose answer depends on the first receives the earlier turn as context (observable in the provider's request).
- **Streaming.** With a provider that pauses after the first text, that text is on screen before the second chunk arrives. Text is not duplicated at completion.
- **Progress.** While waiting, a status shows the run is working, its elapsed time and the current request or tool. Each finished tool operation leaves one line with its name and outcome. A run ends with one summary line: outcome, elapsed time, reported tokens and the run ID. On a terminal, status and summaries are dimmed and the status is transient; otherwise output is plain lines with no control sequences. `NO_COLOR` disables color.
- **Interrupt.** Ctrl-C during a run cancels it through the command (SIGINT, the same path as the one-shot command), keeps partial text visible, reports the run as cancelled and returns to the prompt with the conversation intact. The next prompt continues the conversation. A command that does not stop within the grace period is killed, and the terminal says the run will be reported by recovery. Ctrl-C at an idle prompt does not exit; Ctrl-D or `/quit` does. Nothing is claimed about undoing external effects.
- **Failure.** A provider failure leaves partial text visible, shows the command's diagnostic and returns to the prompt. The session exits 0 on a normal quit regardless of earlier run outcomes.
- **Resume.** `/resume` lists saved conversations of the workspace; `/resume ID` shows the transcript and makes it the current conversation; `/new` starts a fresh one. `/history RUN_ID` and `/history --path PATH` show the command's work history. None of these contacts the model. Recovery notices that the command prints before a run are shown.
- **Input.** A line is a prompt; a trailing `\` continues it on the next line. Lines starting with `/` are commands; `/help` lists them; an unknown one is an error that sends nothing. Blank lines send nothing. Input typed while a run is working is discarded and not echoed (on a terminal), so it cannot be sent by accident; terminal settings are restored on every exit path.
- **Non-interactive.** With stdin not a terminal, lines are read as prompts until EOF, which makes the session scriptable and testable; the one-shot command remains the better tool for pipes.

Acceptance uses the real `callosum` binary, a loopback provider with controlled responses, a temporary `CALLOSUM_HOME` and workspace, and a real pseudo-terminal for Ctrl-C, echo and control-sequence behavior. No live model and no user data.

## Non-goals and gaps

No alternate screen, in-line editing beyond the terminal's own line discipline, input history recall, Markdown rendering, tool approval prompts, ephemeral sessions or Windows support. No side questions, follow-ups during a live run or steering: those arrive with [M3](../roadmap.md) as transport operations. Progress parsing is coupled to the command's stderr text until the command offers structured events.

## Decisions

- **Subprocess, not shared packages.** The command's run path lives in `package main` and is being reshaped by M3. Driving the binary reuses its real behavior, including recovery and exit codes, and survives that work. Cost: one process start per turn (about 3 ms, [engineering guide](../engineering.md)) and text parsing.
- **Line discipline, not a raw-mode editor.** The kernel's line editing is enough for a first daily-use slice and keeps Ctrl-C a real signal. A raw-mode editor is a later, separable change.
- **Session-wide grant.** The command grants tools per run; the terminal repeats the grant the user chose at start for each run and shows it. It is never taken from a resumed conversation.

## Proof

Tests use the real `callosum` and `callosum-tui` binaries built per package, a loopback Soma provider, a temporary `CALLOSUM_HOME` and workspace, and for terminal behavior a real pseudo-terminal (`cmd/callosum-tui/pty_*_test.go`).

- **Start:** `cmd/callosum-tui/main_test.go` (`TestHelpNeedsNothing`, `TestUsageErrors`, `TestMissingCallosum`, `TestAllowNativeWarnsAtStart`); `--resume ID` and an unknown ID in `cmd/callosum-tui/terminal_test.go` (`TestResumeInTerminal`).
- **Multi-turn:** `internal/terminal/cli_test.go` (`TestTurnsShareConversation`); `TestPipedSession`.
- **Streaming:** `TestTextArrivesBeforeNextChunk`; a character split across reads stays whole in `TestUnknownOutputIsShownAndCharactersStayWhole`.
- **Progress:** tool line in `internal/terminal/session_test.go` (`TestToolOperationLeavesOneLine`); summaries in `TestScriptedSessionInput` and `TestPipedSession`; status erased before text, dimming and `NO_COLOR` in `TestCtrlCInterruptsRunAndConversationContinues` and `TestCtrlCAtIdlePromptDoesNotExit`; no control sequences when piped in `TestPipedSession`.
- **Interrupt:** Ctrl-C byte on the pseudo-terminal in `TestCtrlCInterruptsRunAndConversationContinues`; `TestCancelKeepsConversation`; kill after the grace period in `TestStubbornCommandIsKilled`, without leaving its native shell running in `TestKilledCommandLeavesNoShellRunning`; idle Ctrl-C in `TestCtrlCAtIdlePromptDoesNotExit`.
- **Failure:** `TestProviderFailureKeepsPartialText`; `TestFailedRunKeepsPartialTextAndQuitExitsZero`.
- **Resume:** `/resume`, `/resume ID`, `/history RUN_ID` in `TestResumeInTerminal`; `/new` in `TestScriptedSessionInput`.
- **Input:** continuation, blank lines and unknown commands in `TestScriptedSessionInput`; prompts named `resume` or starting with `-` in `TestPromptsThatLookLikeArguments`; discarded input in `TestInputTypedDuringRunIsDiscarded`; restored settings after Ctrl-D and SIGTERM in `TestCtrlCInterruptsRunAndConversationContinues` and `TestTerminationDuringRunRestoresTerminal`.
- **Non-interactive:** `TestPipedSession`.

Divergences and limits found while implementing:

- The command parses a first prompt of exactly `resume` or `history` as a subcommand when a tool flag precedes `--` (`parse` checks only whether `--` is the first argument). The terminal refuses that prompt with an error and sends nothing; without a tool flag, or as a follow-up, it is sent normally. Fixing `parse` in `cmd/callosum` removes the restriction.
- A killed command cannot stop its native shell itself, because the shell runs in its own process group. That group's leader is a guard that kills the group once the command's end of a pipe closes. Descendants that leave the group may survive.
- SIGTERM and SIGHUP stop the current run and exit with status 128 plus the signal number.
- Without a terminal on stdin no prompt is printed; the banner, notices and summaries still go to stderr.
- The transient status is shown only at the start of a line, so it is hidden while an answer line is still open; a tool line or summary starts a new line first.
- Stdout and stderr arrive through separate pipes, so a progress line can be shown slightly before answer text the command wrote just ahead of it.
- Each run keeps the command's default `--timeout` of 5 minutes.
- Pseudo-terminal tests were run on macOS; on Linux they build and vet but have not been run.
