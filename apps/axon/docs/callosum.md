# Try the Callosum backend

Standard Axon builds include the Callosum client on macOS and Linux. Native Axon remains the default. Only `--callosum` needs a compatible `callosum` executable on PATH. No build tag or local Callosum checkout is required.

Use a workspace you trust. Configure Soma **in Callosum** first (see `callosum soma connect --help`). From your project, start the experimental terminal:

```sh
axon --callosum
axon --callosum -c
axon --callosum --resume CONVERSATION_ID
```

`-c` selects the most recent Callosum conversation in this workspace. Don't pass an Axon log path. No conversations are migrated. Callosum, not Axon, controls tools and permissions. The host can run commands and modify files as your OS user. Axon's `--ro`, `--direct`, `--separate-host` and headless flags are not available in this mode.

Axon connects to the workspace host or starts `callosum` from PATH. Closing the terminal detaches; it does not shut down the shared host. Cancel unwanted work before quitting. A failed connection never starts a native Axon session instead.

Type `/skill:NAME` at the start of a prompt or inline. Completion uses `~/.agents/skills` and the workspace’s `.agents/skills`. Callosum validates and loads up to four distinct skills for that turn. References in code spans and fenced blocks stay literal.

## MCP servers

Each prompt lets the local Callosum host read `~/.agents/mcp.json` and the `mcp.json` in your Axon home, with Axon's precedence. Sign-ins made with `axon mcp login NAME` are used and refreshed in place. Axon sends the host only the path of its home, never a credential. The host needs a `callosum` with this support; an older one works without MCP servers and Axon says so.

An entry that cannot keep its meaning is reported as unavailable: `${NAME}` values, `toolExposure`, hidden servers and the SSE transport. Names must be 1 to 32 characters of `a-z`, `0-9`, `_` or `-`. If a configuration file is invalid, writable by others or inside the workspace, no server is used. Correct `mcp.json` and send another prompt.

Servers start when the model first uses them and stop after the turn. A program gets your login `PATH`, `HOME`, `USER`, `LOGNAME`, `LANG`, `TMPDIR` and its own `env`, and starts in an empty temporary directory. A call may take two minutes. Images in results are left out. Subagents get no MCP servers.

`/mcp` lists the enabled servers from that configuration without starting or contacting any. Press `p` to probe the selected one: the host starts or contacts it, counts its tools and closes that connection. A result is from the time shown, not a live connection. A probe can refresh a sign-in. Closing the panel stops a running probe and forgets the results. An older host may not support this; Axon then says so.

## Images

Attach up to eight PNG, JPEG, GIF or WebP images by paste, drag or path, each up to 5 MB. Axon writes them to a private temporary folder, and deletes them once the host has accepted the prompt and kept its own copy. If a start fails, the text and images return to the input. A model that the catalog lists without image input is refused before sending. If you have not chosen a model and no run has reported one, Axon cannot check this first.

## Saved tool results

A conversation started here keeps reply text, tool arguments and results in Callosum's local history, unencrypted, so later turns and a resumed session can use them. They can hold secrets. History shows each call; click one to read its whole saved result.

Resuming follows the conversation's latest turn. If that turn did not keep tool results, for example because `callosum` started it without `--retain-context`, new turns don't either and Axon says so. Older turns are never changed. Reasoning is not saved.

## Input during a run

- **Images** can go with a follow-up (Alt+Enter), not with a correction. A correction with images returns to the input.

- **Enter** sends a text correction to the active Callosum run. The host can apply it at the next model request, not in the middle of a tool call. Corrections are limited to 16 KiB, and `/skill:NAME` is plain text in a correction. A correction already sent to the host cannot be recalled.
- **Alt+Enter** (Option+Enter on Mac) holds a follow-up in this terminal. After a successful turn Axon starts the next turn in the same conversation. **Alt+Up** takes back unsent follow-ups for editing. Quitting with drafts asks for confirmation. Keep the terminal open: local drafts aren't stored by Callosum and don't survive detach or restart.

This first version does not provide the full set of local slash commands. Tool progress is limited to what the host exposes.

`est` adds up the positive cost estimates reported by Soma. This can exclude unpriced requests and subagents. It is not a bill. `cost n/a` means no price was reported, including on older hosts. `session cache` counts reported cache reads as a share of all reported input tokens (uncached, cache reads and cache writes) for completed turns observed in this attachment. It is not the last request or the saved conversation total.

The footer shows the directory with `~` and the Git branch, changes and pull request, as in native Axon. Context is the input of the last model request (uncached, cache reads and cache writes) against the window of the selected model. It is read once when a conversation opens and after each turn, and hidden when the host reports no request. `mcp 3` counts the servers offered to the last turn. It does not mean that they are connected, and it is hidden until a turn has been watched from its start.

## Delegated runs

Open `/agents` to see live children and their most recent tools. Callosum supplies lifecycle events rather than native Axon agent definitions, so names like `Child 1` are local labels. The panel is read-only: Esc closes it and Ctrl+X cannot stop a child. After reconnect, older activity may be missing. A failed tool is a clue, not necessarily why a child stopped.
