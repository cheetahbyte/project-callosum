# 0020 — Interactive terminal

**Status:** Proposed · **Milestone:** M6

With no prompt on a terminal, `callosum` starts a conversational session for routine work: type a prompt, watch the answer stream, interrupt it, send a follow-up, leave and come back. It is a client of the `callosum` command, not a second runtime. The [one-shot command](0005-terminal.md) is unchanged and remains the interface for pipes and scripts.

## Boundary

The terminal reaches Callosum only through a transport with two operations: send one turn and observe it, and run one inspection command. The first adapter starts the `callosum` binary per turn (`callosum [LIMIT FLAGS] -- "prompt"`, then `callosum [LIMIT FLAGS] resume ID "follow-up"`, never with a tool flag) and reads its answer from stdout and its `key=value` progress from stderr. Inspection runs `callosum resume [ID]`, `callosum history ...` and `callosum steer ...` verbatim.

Consequences:

- Conversations, runs, recovery, deduplication, context limits and authority stay owned by the command. The terminal opens no database and holds no credentials beyond passing its environment through.
- A conversation started in the terminal is an ordinary saved conversation: `callosum resume ID` shows it, and one started by the command can be resumed in the terminal.
- Terminal follow-ups use a live-run guard on `resume` so the command can refuse a question rather than continue the conversation if the target has stopped. A hosted client can supply another adapter.
- The adapter depends on the command's stderr vocabulary (`conversation=`, `run=`, `outcome=`, `request=`, `tool=`, `state=`, `callosum:` lines). Unrecognized lines are shown as notices, never dropped. A structured event output from the command would replace this parsing; see gaps.

## Behavior and acceptance

- **Start.** `callosum` with no arguments on a terminal, or with `--interactive`, prints a one-line banner with the workspace and any limits, then a prompt. `callosum --help` needs no credentials, network or application data. `--resume ID` continues a saved conversation: its transcript is shown first, and an unknown ID exits nonzero without a prompt. The session takes no tool flag and sets no permissions of its own: `--read-only`, `--allow-write` and `--allow-native` are a usage error (exit 2, no session), and the banner, idle prompt and `/pwd` show no access mode or permission warning. See the transitional limitation below. `--max-requests N`, `--max-calls N` and `--timeout D` bound each ordinary turn as they bound a [one-shot run](0026-run-budgets-and-long-checks.md), are checked against the same bounds before the session starts (an invalid value is a usage error) and are shown in the banner. Contextual questions and `/steer` never take them. The session runs the same executable for each turn.
- **Multi-turn.** The first prompt starts a conversation; each later prompt is a follow-up to it. A second prompt whose answer depends on the first receives the earlier turn as context (observable in the provider's request).
- **Streaming.** With a provider that pauses after the first text, that text is on screen before the second chunk arrives. Text is not duplicated at completion.
- **Progress.** While waiting, a status shows the run is working, its elapsed time and the current request or tool. Each finished tool operation leaves one line with its name and outcome. A run ends with one summary line: outcome, elapsed time, reported tokens and the run ID. On a terminal, status and summaries are dimmed and the status is transient; otherwise output is plain lines with no control sequences. `NO_COLOR` disables color.
- **Interrupt.** Ctrl-C during a run cancels it through the command (SIGINT, the same path as the one-shot command), keeps partial text visible, reports the run as cancelled and returns to the prompt with the conversation intact. The next prompt continues the conversation. A command that does not stop within the grace period is killed, and the terminal says the run will be reported by recovery. Ctrl-C at an idle prompt does not exit; Ctrl-D or `/quit` does. Nothing is claimed about undoing external effects.
- **Failure.** A provider failure leaves partial text visible, shows the command's diagnostic and returns to the prompt. The session exits 0 on a normal quit regardless of earlier run outcomes.
- **Resume.** `/resume` lists saved conversations of the workspace; `/resume ID` shows the transcript and makes it the current conversation; `/new` starts a fresh one. `/history RUN_ID` and `/history --path PATH` show the command's work history. None of these contacts the model. `/cd PATH` and `/pwd` switch and show the workspace ([0033](0033-workspace-switch.md)). Recovery notices that the command prints before a run are shown.
- **Input.** A line is a prompt; a trailing `\` continues it on the next line. Lines starting with `/` are commands; `/help` lists them; an unknown one is an error that sends nothing. Blank lines send nothing. On a terminal, input stays editable while work is in flight and Up recalls previous messages. Enter while working sends a [contextual follow-up](0013-follow-ups-and-steering.md), not an ordinary turn or a correction. The follow-up has no tools, can be refused if its intended run is no longer live, and leaves the primary conversation unchanged. Refused follow-ups are kept as drafts or in history. `/steer MESSAGE` explicitly changes the working run at its next safe boundary. Terminal settings are restored on exit.
- **Non-interactive.** With stdin not a terminal, lines are read as prompts until EOF, which makes the session scriptable and testable; the one-shot command remains the better tool for pipes.

Acceptance uses the real `callosum` binary, a loopback provider with controlled responses, a temporary `CALLOSUM_HOME` and workspace, and a real pseudo-terminal for Ctrl-C, echo and control-sequence behavior. No live model and no user data.

## Transitional limitation: turns run without tools

Callosum is moving to trusting agents by default (the "Trust agents by default" decision, which supersedes [0010](../adr/0010-authority.md)): no Callosum grants, approval prompts or permission modes, with the operating system and connected services enforcing access. The terminal already follows it and has no permission model of its own. The one-shot command it drives does not yet: it still offers tools only with an explicit tool flag, and that behavior is unchanged here while the main runtime is refactored. The terminal does not paper over the gap with a native flag or a permission layer of its own.

Until the runtime offers tools by default, every terminal turn runs as a prompt without a tool flag does: no tools, no project guidance, and `--max-requests` and `--max-calls` (which bound only tool-enabled runs) have no observable effect beyond being checked and shown. To give a single run tools, use the one-shot command with a tool flag. When the runtime trusts agents by default, terminal turns get the same tools with no change to the terminal.

## Non-goals and gaps

No alternate screen, Markdown rendering, tool approval prompts, terminal permission modes, ephemeral sessions or Windows support. Progress parsing is coupled to the command's stderr text until the command offers structured events.

## Decisions

- **Subprocess, not shared packages.** The command's run path lives in `package main` and is being reshaped by M3. Driving the binary reuses its real behavior, including recovery and exit codes, and survives that work. Cost: one process start per turn (about 3 ms, [engineering guide](../engineering.md)) and text parsing.
- **Editor on a terminal.** The session owns editing while preserving Ctrl-C as a real signal. Piped input stays line-oriented.
- **No terminal permissions.** The terminal neither grants nor lowers tool access, per workspace or otherwise, and passes no tool flag. Trust belongs to the runtime; a client-side mode would duplicate it and disappear when the runtime trusts agents by default. Protection against an unexpectedly replaced workspace stays: the session refuses a stale workspace directory rather than changing what a run may do ([0033](0033-workspace-switch.md)).
- **Session-wide limits.** Limit flags and `--timeout` given at start are repeated for every ordinary turn; an unset one keeps the command's default. A follow-up refuses limits, and steering runs nothing.

## Proof

Tests use the real `callosum` binary built per package, a loopback Soma provider, a temporary `CALLOSUM_HOME` and workspace, and for terminal behavior a real pseudo-terminal (`cmd/callosum/pty_*_test.go`).

- **Start:** `TestNoArgumentsOnTerminalStartsSession` (no access label, no tools offered) and `TestHelpOnTerminalPrintsUsage`; tool flags refused on a pseudo-terminal in `TestToolFlagOnTerminalIsUsageError` and when piped in `TestSessionUsageErrors`; `--resume ID` and an unknown ID in `cmd/callosum/terminal_test.go` (`TestResumeInTerminal`); invalid limits in `TestSessionUsageErrors`.
- **Limits:** `--timeout` ending the first and the continuing turn on a pseudo-terminal, with the request and call limits accepted and shown, in `TestTerminalLimitsBoundEveryOrdinaryTurn`; `--timeout` ending a turn without Ctrl-C in `TestTerminalTimeoutBoundsOrdinaryTurn`; the bounds accepted and shown when piped in `TestInteractivePipedLimits`; a question and `/steer` during a limited turn in `TestTerminalLimitsLeaveFollowUpAndSteeringAlone`. That request and call limits stop a tool-enabled turn is not provable through the terminal until turns have tools; the one-shot command's tests cover it ([0026](0026-run-budgets-and-long-checks.md)).
- **Multi-turn:** `internal/terminal/cli_test.go` (`TestTurnsShareConversation`); `TestPipedSession`.
- **Streaming:** `TestTextArrivesBeforeNextChunk`; a character split across reads stays whole in `TestUnknownOutputIsShownAndCharactersStayWhole`.
- **Progress:** tool line in `internal/terminal/session_test.go` (`TestToolOperationLeavesOneLine`, with tool events from a scripted transport, since turns have no tools yet); summaries in `TestScriptedSessionInput` and `TestPipedSession`; status erased before text, dimming and `NO_COLOR` in `TestCtrlCInterruptsRunAndConversationContinues` and `TestCtrlCAtIdlePromptDoesNotExit`; no control sequences when piped in `TestPipedSession`.
- **Interrupt:** Ctrl-C byte on the pseudo-terminal in `TestCtrlCInterruptsRunAndConversationContinues`; `TestCancelKeepsConversation`; kill after the grace period in `TestStubbornCommandIsKilled`, without leaving its native shell running in `TestKilledCommandLeavesNoShellRunning` (which starts the command as the transport does, with an explicit `--allow-native` the transport never adds); idle Ctrl-C in `TestCtrlCAtIdlePromptDoesNotExit`.
- **Failure:** `TestProviderFailureKeepsPartialText`; `TestFailedRunKeepsPartialTextAndQuitExitsZero`.
- **Resume:** `/resume`, `/resume ID`, `/history RUN_ID` in `TestResumeInTerminal`; `/new` in `TestScriptedSessionInput`.
- **Input:** continuation, blank lines and unknown commands in `TestScriptedSessionInput`; prompts named like a subcommand or starting with `-` in `TestPromptsThatLookLikeArguments`; draft retention in `TestDraftTypedDuringRunSurvivesCompletion`; contextual questions and explicit steering, neither offered tools, in `TestTerminalFollowUpAndSteering`; a finished target refused without dispatch in `TestLateFollowUpIsUnsendable`; restored settings after Ctrl-D and SIGTERM in `TestCtrlCInterruptsRunAndConversationContinues` and `TestTerminationDuringRunRestoresTerminal`.
- **Non-interactive:** `TestPipedSession`.

Divergences and limits found while implementing:

- The command parses a first prompt of exactly `resume`, `history`, `ask`, `steer` or `handoff` as a subcommand when a limit flag precedes `--` (`parse` checks only whether `--` is the first argument). The terminal refuses that prompt with an error and sends nothing; without a limit flag, or as a follow-up, it is sent normally. Fixing `parse` in `cmd/callosum` removes the restriction.
- A killed command cannot stop its native shell itself, because the shell runs in its own process group. That group's leader is a guard that kills the group once the command's end of a pipe closes. Descendants that leave the group may survive.
- SIGTERM and SIGHUP stop the current run and exit with status 128 plus the signal number.
- Without a terminal on stdin no prompt is printed; the banner, notices and summaries still go to stderr.
- In the terminal editor, the open answer, progress and input occupy separate redrawable rows.
- Stdout and stderr arrive through separate pipes, so a progress line can be shown slightly before answer text the command wrote just ahead of it.
- Without `--timeout`, each turn keeps the command's default of 30 minutes. A turn that reaches it fails with the command's deadline diagnostic.
- Pseudo-terminal tests were run on macOS; on Linux they build and vet but have not been run.