# 0005 — One-shot terminal command

**Status:** Proposed · **Milestone:** M1

The first interface is a command that runs one prompt and exits. It is not a TUI. A user should be able to pipe the answer into a file while watching progress separately.

## Behavior and acceptance

- `callosum --help` works without credentials, network access or creating application data. A usage error prints guidance on stderr and exits 2 without echoing the supplied input.
- `callosum --ephemeral "Explain this failure"` explicitly starts a non-retained run. [First inference](0001-model-inference.md) needed no workspace. A prompt, ephemeral or not, is an agent run with all local tools in the current directory, its workspace, and takes its [workspace lock](0004-local-tools.md#dispatch); no flag enables them ([trusted agents](../adr/0011-trusted-agents.md)). The removed `--read-only`, `--allow-write` and `--allow-native` flags are unknown flags: a usage error that sends nothing. With a controlled stream that pauses after the first visible text, stdout must contain that text before the second chunk arrives. Do not duplicate it on completion.
- Write [progress and failures](0003-observability.md) to stderr, not stdout. Correlate progress and the final outcome by run ID even when no history is retained. A provider failure after the first chunk leaves the partial answer visible but exits nonzero and does not report success. No credentials or raw request dumps in diagnostics.
- Model, tool and saved text is data. Written to a terminal, its control characters other than newline and tab are shown in caret notation (`ESC` as `^[`), so it cannot set the title, write the clipboard, move the cursor or recolor the screen. A pipe or a file gets the text unchanged (`TestModelTextCannotControlTheTerminal`, `TestPipedPromptKeepsModelTextAsSent`).
- Interrupt a blocked request with Ctrl-C. Cancel through the runtime, stop admitting actions and exit 130 after shutdown. Do not claim an outstanding external effect was undone. Successful completion exits 0.
- For the complete M1 demo, run against a disposable checkout without any flag, exercise a tool and verify the resulting file and final answer, not the wording of progress messages.

## Scope

Use controlled responses for ordinary tests. Real Soma checks are opt-in. No interactive history, alternate screen, daemon or resume in the first inference slice. Callosum has no tool approval. Arguments may be visible to the OS; never use command arguments for secrets.
