# Offline smoke tests

```sh
go build -o ./callosum ./cmd/callosum   # or use an existing build
python3 scripts/daily-smoke.py ./callosum
python3 scripts/pty-dogfood-smoke.py ./callosum
```

Run on macOS or Linux with Python 3.9+ and Git on the system path. Each workflow gets a fresh temporary Git checkout and private Callosum state. The harness launches the supplied executable as a subprocess with a fresh environment and a scripted Soma v2 server on `127.0.0.1`. It uses no real credentials or provider; the only native commands are fixed fixture checks. Use a **trusted** executable: this is not an OS sandbox, and agent runs have shell access as your OS user.

The smoke runs eight cases; no agent run in them needs a flag to get tools: `workspace-search` (`find`/`grep` locate the fixture), `edit-test-retest` (a real failing check, an edit, then a passing retest), `cross-process-resume` (offline `resume` and `history`, then a continuation in a new process that is offered the full toolset and replays no earlier tool call), `removed-grant-flags` (`--read-only`, `--allow-write` and `--allow-native` each print usage, exit 2 and send nothing), `default-toolset` (an ephemeral run offers exactly list, read, find, grep, code, write, edit and shell; a saved run offers exactly those plus delegate and delegation_result), `outside-path-rejected` (relative-escaping and absolute file-tool paths are rejected as invalid arguments, the file outside the checkout is untouched and the run continues), `ask-during-run` (`ask` during a live saved run sends no tools), and `hosted-reconnect` (a foreground `host serve`, `host start --detach`, then `host attach` from a second process shows the tool call and answer; after a host restart `host attach` shows the saved result and resending the request ID is a duplicate, with no new Soma request; it uses a short private `CALLOSUM_HOME` under `/tmp` to fit the socket path limit). It prints `PASS`, `MISSING` (a required tool wasn't offered), or `FAIL` (including unsupported CLI syntax or protocol incompatibility). Missing or failed cases make the exit status nonzero; independent cases still run.

This is a small subset of the [Axon daily parity scenarios](../docs/research/axon-daily-parity.md), not a parity verdict. It does not exercise long-running jobs, context limits/handoff, settings or skills, executing Code Mode scripts, MCP, interactive terminal workflows, or hosted cancellation and multi-workspace hosts. Scripted replies test the CLI, not model quality.

`desktop-e2e.py CALLOSUM CALLOSUM_REVIEW` (macOS, needs Swift) is the desktop app's headless end-to-end check: it saves a conversation in a temporary linked worktree through the supplied `callosum` and a loopback provider, then runs the gated `EndToEndTests` suite in `apps/desktop`, which reviews that exact checkout with the supplied `callosum-review`, inspects the conversation and its run through `callosum read`, and sends a confirmed follow-up. It opens no window.

The PTY smoke additionally requires `ps` and exercises interactive repair, contextual questions and steering, interruption and continuation, terminal restoration, and startup and idle observations against a fixture provider. Timing warnings are observational, not failures.
