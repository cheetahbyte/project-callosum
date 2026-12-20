# 0005 — One-shot terminal command

**Status:** Proposed · **Milestone:** M1

The first interface is a command that runs one prompt and exits. It is not a TUI. A user should be able to pipe the answer into a file while watching progress separately.

## Behavior and acceptance

- `callosum --help` works without credentials, network access or creating application data. A usage error prints guidance on stderr and exits 2 without echoing the supplied input.
- `callosum --ephemeral "Explain this failure"` explicitly starts a non-retained run. [First inference](0001-model-inference.md) needs no workspace. For local tools, use the current directory as the workspace. With a controlled stream that pauses after the first visible text, stdout must contain that text before the second chunk arrives. Do not duplicate it on completion.
- Write [progress and failures](0003-observability.md) to stderr, not stdout. Correlate progress and the final outcome by run ID even when no history is retained. A provider failure after the first chunk leaves the partial answer visible but exits nonzero and does not report success. No credentials or raw request dumps in diagnostics.
- Interrupt a blocked request with Ctrl-C. Cancel through the runtime, stop admitting actions and exit 130 after shutdown. Do not claim an outstanding external effect was undone. Successful completion exits 0.
- For the complete M1 demo, run against a disposable checkout with explicit authority, exercise a tool and verify the resulting file and final answer, not the wording of progress messages.

## Scope

Use controlled responses for ordinary tests. Real Soma checks are opt-in. No interactive history, alternate screen, daemon, resume or tool approval UI in the first inference slice. Arguments may be visible to the OS; never use command arguments for secrets.
