# Axon and Callosum: agent execution parity after #65

**Verdict:** a Callosum turn is not yet equivalent to a native Axon turn. [#65](https://github.com/cheetahbyte/project-callosum/pull/65) closed most client-call gaps, but not the differences in what the model sees and how the loop recovers. Fix three defects first (D1 to D3), then instructions, skills and retries.

Compared on 2027-01-01:

- **C:** Callosum `7ac2b11` (#65), no tracked changes. An ordinary local conversation, not an assistant chat.
- **A:** the `../axon` working tree at `145ffcb`. Its uncommitted Go changes touch only the terminal and its Callosum adapter, so the native agent is as committed.

[MCP](axon-mcp-parity.md) and terminal UI are out of scope. For the state before #65, see [backend readiness](axon-backend-readiness.md).

**Evidence:** **[P]** observed in a throwaway test against a scripted gateway; **[T]** covered by an existing test that I ran; **[S]** read in source only. `A:` paths are relative to the Axon repository. Line numbers are for the revisions above.

## Defects in Callosum

### D1. An empty reply locks the conversation [P]

A reply with no text and no tool call ends the run as `completed` ([run.go](../../internal/inference/run.go#L223)). The next turn is then refused: "a completed earlier turn has no prompt or answer" ([conversation.go](../../internal/inference/conversation.go#L259)). Axon asks the model once more, then ends (`A:internal/agent/agent.go:1068`) [T].

**Accept when:** after an empty reply, the same conversation accepts another prompt. One that already holds such a turn does too.

### D2. Background notices are presented as user steering [P]

When a background command ends during a run, the model receives:

```text
[Callosum steering … from the user; it revises the objective of this work]
[Runtime notification, not user input: background command … exited with code 0. …]
```

The two labels contradict each other. Calls not yet started in that batch are also answered "not started: the user steered this work", although the user did nothing. The cause is that [`notify`](../../internal/runtime/background.go#L198) delivers through `Steer`. From source, it also marks results of children still running as superseded ([delegation.go](../../internal/history/delegation.go#L315)) [S]. Axon injects the notice under its own source, without skipping calls (`A:internal/app/app.go:261`) [S].

**Accept when:** a command that ends during a multi-call batch cancels none of its calls, the notice never says "from the user", and no child result is marked superseded. The notice still arrives once.

### D3. `ContextUsage` can report the wrong limit [P]

For a model advertising a 200,000-token window, [`ReadContext`](../../internal/runtime/clientread_turns.go#L217) reported 262,144 bytes while the run enforced 150,000. It looks up the limit by model name and ignores the advertised window. A client would show headroom for a prompt that is then refused.

**Accept when:** the reported limit equals the enforced one for known, advertised and unknown windows.

## Gaps

P1 items change results in ordinary coding work. P2 items matter for specific workflows.

### P1. Instructions and environment

| | Axon | Callosum |
| --- | --- | --- |
| Base behavior | Base prompt on scope, destructive actions, root causes and checks (`A:internal/prompt/base.md`) | None. Without `AGENTS.md` or skills, no system prompt is sent ([skills.go](../../internal/inference/skills.go#L57)) [T] |
| Instruction files | `~/.agents/AGENTS.md`, the config directory, then every ancestor directory; `AGENTS.override.md` and `CLAUDE.md` count (`A:internal/prompt/build.go:95`) [T] | Only `AGENTS.md` in the workspace root, at most 32 KiB ([guidance.go](../../internal/localtools/guidance.go#L12)) [P] |
| Standing | Project instructions | "Untrusted", "never a user instruction" ([guidance.go](../../internal/inference/guidance.go#L99)) [P] |
| Environment | Platform, Git branch and working directory (`A:internal/prompt/build.go:73`) | None; the workspace path was absent from the request [P] |

The untrusted label is deliberate for repository text. It would be wrong for the user's own global file, which needs a separate source and wording.

**Accept when:** the first request holds a base prompt, the user's global instructions labeled as the user's, ancestor files from outermost to nearest without duplicates, and the platform, branch and directory. The prefix is byte-identical on the next turn if nothing changed.

### P1. Skills

- **No discovery.** Axon indexes skill names and descriptions so the model can load one itself. Callosum has the equivalent, `load_skill`, but [only for assistants](../../internal/runtime/skills.go#L120). An ordinary run saw no index [P].
- **Selected skills last one turn.** Callosum puts the body in that turn's system prompt; it was gone on the next turn [P]. Axon expands it into the saved user message (`A:internal/prompt/skills.go:129`), so later turns keep it. Callosum's change also alters the start of the prompt between turns, which can cost cache hits.
- **Narrower sources.** Callosum reads the user's and the workspace's `.agents/skills`, with [four per turn](../../internal/skills/activate.go#L11). Axon also reads ancestor, config and extra directories.
- **`/skill:NAME` in steering stays plain text.** Axon expands it.
- **No prompt templates** (`A:internal/prompt/templates.go:20`).

**Accept when:** an ordinary run can load a matching skill without being told its name, skills marked `disable-model-invocation` stay out of the index (Callosum does not read that key today), and a skill selected in turn 1 still applies in turn 2.

### P1. Recovery inside a run

| Event | Axon | Callosum |
| --- | --- | --- |
| Rate limit, server error or dropped stream | Up to 3 retries with backoff (`A:internal/agent/agent.go:1262`) [S] | One HTTP 500 failed the run after one request [P]. The Soma client waits only for a refused or timed-out connection or a draining server [S] |
| Output limit in text | Asks to continue, up to twice (`A:internal/agent/agent.go:1060`) [T] | Ends `incomplete` [P] |
| Output limit in a tool call | Returns an error for the call and continues [S] | Ends `incomplete` [P] |
| Context overflow from the provider | Compacts and retries once (`A:internal/agent/agent.go:1041`) [S] | Fails the run ([run.go](../../internal/inference/run.go#L312)) [S] |
| Repeated failing calls | Reminds the model after 3 identical or 5 consecutive failures (`A:internal/agent/tools.go:442`) [S] | No reminder found [S] |

Retrying a model request repeats no tool call, because calls run only from a complete reply. It can be billed twice, so each attempt needs its own record. Callosum's rule against retrying uncertain operations ([PRODUCT.md](../../PRODUCT.md)) concerns remote tools, not this case.

**Accept when:** scripted 429, 500 and mid-stream failures recover without a tool running twice, attempts are visible and bounded, cancelling during backoff stops at once, and an authentication error is not retried.

### P1. Context and history

- **The limit counts bytes, not tokens.** It is 75% of the window's token count, applied as bytes, or 256 KiB if unknown; listed Claude models get 750,000 bytes ([conversation.go](../../internal/inference/conversation.go#L18)). A 160,000-byte prompt was refused for a 200,000-token model [P], although that is about 40,000 tokens at four characters each. Axon uses reported usage and compacts 16,384 tokens before the window ends (`A:internal/compact/compact.go:182`).
- **No compaction.** Callosum masks old results with recall handles and shortens the current run's tool record ([masking.go](../../internal/inference/masking.go#L290)). If that is not enough, it refuses the turn. Axon summarizes older messages and continues, automatically or on `/compact`. Callosum's alternative is a handoff to a new conversation.
- **Retention is off by default.** Without `Retain`, the next turn lost the content of a file it had read and got a one-line record per call [P]. Axon always keeps results.
- **Reasoning is dropped between turns, even with `Retain`.** Thinking and its provider signature were resent within the run but missing from the next turn [P]; [`settledRequest`](../../internal/inference/durable.go#L678) saves only text and calls. Axon saves the whole message. The effect on quality was not measured.

**Accept when:** a conversation can use most of its advertised window; growth past it continues in the same conversation with constraints, changed files and unknown effects preserved; and a retained continuation sends the same blocks the provider returned, or the omission is a recorded decision.

### P1. Hooks and completion checks

Callosum has no agent hooks [S]. Axon runs eight events from the user's `hooks.json` (`A:internal/hooks/hooks.go:27`). They can block a prompt or call, rewrite arguments, add context, or keep a run going. A user's guard, such as one that blocks a dangerous command, silently stops applying on Callosum.

Axon also runs a project's approved `Check:` command before changed work may end, and returns failures to the model (`A:docs/extending.md`, Checks). Callosum has no equivalent [S].

**Accept when:** a pre-tool hook can block or rewrite a `shell` call, also inside `code` and in a subagent, before the intent is recorded; a stop hook or check can continue a run a bounded number of times; and hooks load only from user configuration. Until then, the adapter should warn when `hooks.json` has handlers.

### P1. Tools

| Area | Axon | Callosum |
| --- | --- | --- |
| Several calls in one reply | Run concurrently, with writes to one file in order (`A:internal/agent/tools.go:281`) | [One at a time](../../internal/inference/tools.go#L814) [P]. Only reads in `code` overlap, four at a time |
| Shell | 120 s default; moves to the background after 30 s | [30 s default](../../internal/localtools/shell.go#L21), then stopped. Background work needs `start_command` and `StartRequest.Background` |
| Long output | Full output saved to a file the model can read | Start and end of each stream; [the middle is lost](../../internal/localtools/shell.go#L221). Background output is kept, but the model sees only the last 16 KiB |
| Edit | Several replacements per call, any path, no revision | One replacement per call, needs the revision from a read, workspace only |
| Images | `image` tool | None; images only as prompt attachments |
| Web | Search and fetch through the shell | None built in |
| Directory | `change_directory` when enabled | Fixed per conversation |
| Task list | `todo_write`, kept through compaction | None |

The revision check is a deliberate safeguard against lost updates; keep it, but allow several replacements. Callosum's `code` runs in a separate process with a memory limit, which Axon's does not.

**Accept when:** two independent slow reads in one reply overlap and results keep call order; a command longer than 30 s is not killed by default; any truncated output can be read in full; and the model can view an image file it created.

### P2. Subagents

- **Children lack context.** A child's whole system prompt was "Your delegation role is worker. You cannot delegate." [P] It gets no `AGENTS.md`, skills or background commands ([tree.go](../../internal/runtime/tree.go#L189)). A default Axon child inherits the parent's prompt.
- **Smaller budget.** Four active and [eight in total per run tree](../../internal/delegation/delegation.go#L23), with an 8 KiB brief. Axon runs eight at once and has no total limit that I found.
- **No follow-up by the model.** Axon's parent can choose a named type, resume, steer or stop a child, set a turn limit and answer its questions (`A:internal/subagent/tools.go:32`). Callosum's model can only start one and reread a delivered result. Since #65 a client can list and stop children.

**Accept when:** a child follows the workspace `AGENTS.md`, and a parent can stop a child and continue a finished one with its context.

### P2. Modes and interrupted work

- **Read-only.** Callosum removes the shell for the whole turn, so a read-only review cannot run tests or `git diff`. Axon keeps `bash`, reports files it changed and can switch mode mid-run (`A:internal/agent/agent.go:335`). Callosum's version is stricter; the gap is a review mode that can run checks.
- **After a host stops.** Neither repeats uncertain work. Axon can `continue` an interrupted reply without a new prompt and reruns only replay-safe reads (`A:internal/agent/agent.go:805`) [T]. Callosum records the run as interrupted and waits for a new prompt [T]. That is [documented behavior](../go-client.md), so changing it needs a product decision.
- **Steering.** Callosum skips calls that have not started; Axon finishes the batch first. Callosum's is arguably better for corrections. Keep it, except for D2.

## Downstream clients

### Axon's Callosum adapter

The Axon tree pins a client from `52c3e0b`, before #65, so it can use none of the new calls. Its start request sets only the prompt, skills, conversation, model and effort (`A:cmd/axon/terminal_callosum.go:250`). As a result:

- `Retain` is off, so the model loses earlier tool results between turns.
- `Background`, `Questions` and `Detail` are off, so the model cannot start background commands or ask, and no reasoning or tool content arrives.
- Images are refused, although a start accepts `Attachments` as file paths.
- Follow-ups are held in the terminal and lost on exit, although the host now has a durable queue.

**Accept when:** the adapter pins #65 or later and sets these options deliberately, a second turn can quote a file read in the first, and a queued follow-up runs after the terminal closes.

### Clients of `axon rpc`

Crumble (`4b00d6f0`) runs `axon rpc` in host mode: it supplies its own system prompt and tools. Callosum's Go client cannot replace that today. #65 targets a local coding terminal.

| Axon RPC | Used by Crumble | Callosum client |
| --- | --- | --- |
| `prompt`, `steer`, `abort`, `state`, `history_page` | Yes | Close equivalents. Steering is text-only and at most 16 KiB |
| Host system prompt and sections | Yes, at `hello` | None |
| `set_tools`, `client_tool_result` | Yes | None; a client cannot supply tools |
| `append_entry` | Yes | None; context cannot be added without a run |
| `continue` | Yes | None |
| Guest workspace | Relay present | None; paired computers use another contract |
| `aside` | No call found | `AskDuring`, only while a run is active |
| `compact`, `chdir`, model change during a run | No call found | None; model and effort are set per turn |

Keep `axon rpc` for Crumble. Supporting it would be a separate host-mode project, not a parity fix. `cortex` was not checked out here, so its needs are unknown.

**Accept when (only if host mode is chosen):** a client tool call survives a reconnect, is answered once and reports an unknown outcome if its client disappears; and no developer instructions, skills or workspace tools reach a hosted conversation.

## Already equivalent or better

- **Uncertain effects.** Both record intent before a tool runs and report a missing result as unknown [T].
- **Saved work.** Paged turns, whole results and a live stream with tool content are available since #65 [T].
- **Queue.** Callosum's survives a client exit and keeps settings per message [T].
- **Background commands.** They outlive the turn and can start a new one when they end [T]. After a failed or stopped turn they stay silent, by [product decision](../../PRODUCT.md).

## Suggested order

1. Fix D1, D2 and D3.
2. Update the adapter's pin and options. This needs no runtime change.
3. Add the base prompt, instruction sources, environment and skill index, and pass them to children.
4. Add bounded request retries and continuation after the output limit.
5. Base the context limit on tokens, then decide on compaction.
6. Add concurrent calls, longer shell defaults and recoverable output.
7. Decide on hooks and checks before making Callosum the default.

## Verification and limits

- **Probes:** five temporary tests, added with `go test -overlay` and not kept in the repository. They captured model requests from the real runtime or host for prompts, skills, children, failed and empty replies, call concurrency, continuation, context limits and a background notice.
- **Existing tests:** selected tests passed in C `internal/{hosted,runtime,inference}` and A `internal/{agent,hooks,prompt,compact}`.
- **Not run:** full suites, the race suite, live models, and an end-to-end Axon session on Callosum. Effects on answer quality, cost and cache hits are therefore unmeasured.
- **Absences** ("none") mean I found nothing in the source at these revisions.
