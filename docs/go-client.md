# Go client

The Go SDK and its internal transport and wire packages are [Apache-2.0 licensed](../client/LICENSE). The [runtime is licensed separately](../README.md#license).

`github.com/cheetahbyte/project-callosum/client` lets a Go program outside this repository, such as a terminal UI, direct a local host. It links only the standard library and the host contract: no runtime, database or model access. macOS and Linux only. The host must be built from a revision that has the calls you use; an older one refuses them.

[`examples/external-client`](../examples/external-client/main.go) is a complete caller in a module of its own:

```sh
cd examples/external-client
go run . -workspace /path/to/checkout -start /absolute/path/to/callosum 'Summarize the repo layout'
go run . -workspace /path/to/checkout -ask 'Plan the release'
go run . -workspace /path/to/checkout -list
go run . -workspace /path/to/checkout -models
```

## Calls

| Task | Call |
| --- | --- |
| Connect to a workspace's host | `Open(ctx, Options{Workspace: dir})`, or `Options{Socket: path}` for `host serve --socket` |
| Connect, starting a missing host | `OpenOrStart(ctx, LaunchOptions{Options: ..., Executable: path})` |
| Find running hosts | `Discover(ctx, "")` |
| Choose a model | `Models`, then `Upstream`, `Model` and `Effort` of a `StartRequest` |
| Start, or continue a conversation | `Start` with a `RequestID`, `Prompt` and optional `ConversationID` |
| Stream a run with complete tools | `Track(ctx, runID, &state, fn)` |
| Detach | end the context of `Track`, or return an error from `fn` |
| Resume | `Track` again with the same `state` |
| Read tool operations in pages | `Tools(ctx, runID, after, limit)` |
| Stream frames only | `Follow` with `Latest()` or `After(cursor)` |
| Answer questions | `StartRequest.Questions`, then `AwaitQuestion` or `Questions`, and `Answer` |
| Steer, stop | `Steer`, `Cancel` |
| Queue messages for the next turns | `Enqueue`, `Queue`, `EditQueued`, `DiscardQueued`, `ReleaseQueued` |
| Subagents | `Subagents`, `StopSubagent` |
| Background jobs | `StartJob`, `Jobs`, `JobOutput`, `StopJob` |
| Registered MCP servers | `MCPServers`, `CheckMCPServer`, then `StartRequest.MCPServers` |
| The user's Axon MCP servers, local hosts only | `StartRequest.AxonMCP` with the absolute Axon home, when `HostInfo.AxonMCP` is set |
| See configured MCP servers, or probe one | `ConfiguredMCP`, `ProbeMCP`, when `HostInfo.MCPHealth` is set |
| Turns with tool calls and results | `Turns`, `Operation` |
| Context size, handoff record | `ContextUsage`, `HandoffRecord` |
| Running work | `ActiveRuns`, `Run`, `LatestRun` |
| All conversations of a workspace | `ListConversations`, page by page |
| Recent conversations everywhere | `Conversations`, at most 100 |
| Read a transcript | `Conversation` |
| Continue a conversation from another checkout | `OpenConversation(ctx, "", id)`, then `Start` on that client |

## Rules a caller relies on

- **Detaching never stops work.** Only `Cancel` does. `Close` releases connections.
- **Resending is safe with the same request ID.** `Start` and `Steer` never retry. After `ErrUnavailable` or an `*Error`, that call started nothing. After any other error the outcome is unknown: resend the identical request, and the host reports the existing run as `Duplicate`. Keep the ID until the call succeeds.
- **After a host restart** a run is read from the work history as one snapshot with `Saved` set. A run the host was working on when it stopped is reported ended and is not resumed.
- **One turn at a time.** `Start` on a conversation that is still working is `CodeConversationBusy`: steer the live run or wait.
- **Context sizes have two units.** In `ContextUsage`, `Bytes` and the size breakdown count toward `Limit`, the byte limit for the next turn with the same model settings. `WindowTokens` is the model's advertised token window, recorded when the latest turn was accepted; 0 means unknown, as in a turn without a reasoning effort. Compare it only with `LastRequest`, whose input is `Input + CacheRead + CacheWrite` tokens. `LastRequest` is nil when the latest answered request reported no usage. It can predate a model change and does not count the reply or later messages.
- **Tool events are metadata.** They carry the tool's name, phase and outcome, never arguments or results. For those, see [Tool content](#tool-content). Redacted previews of the running operation arrive as `EventDiagnostic` with `Activity`.

## Tool content

- **Live.** `StartRequest.Detail` adds `EventReasoning` and, on `OperationActivity`, `Arguments` with the start and `Result` with the finish. They are not redacted and may hold secrets. Snapshots omit them: after recovery, read the saved content.
- **Saved.** `StartRequest.Retain` keeps reply text, arguments and results. `Turns` returns the newest turns first by page, each page in conversation order, with result previews of 8 KiB. Pass `Next` as `Before` for older turns; 0 means there are none. `Retained` is false when the run saved no content. `Operation` returns the whole saved result. Calls made inside a `code` script have no saved content.
- **Read-only.** `StartRequest.ReadOnly` leaves the run `list`, `read`, `find` and `grep`. It excludes MCP servers and delegation.

## MCP server health

`ConfiguredMCP` and `ProbeMCP` read the registered servers, or those of an Axon home when you pass its absolute path. Only local clients can call them.

- **Configured is not connected.** `ConfiguredMCP` reads configuration only. It starts and contacts nothing. `unusable` means the definition is refused, with a `Reason`. `Problems` names configuration that was left out. Disabled Axon servers are not listed.
- **A probe is one moment.** `ProbeMCP` starts or contacts the one server you name, lists its tools and closes that connection. It can refresh an Axon sign-in. `CheckedAt` says when it ended. It calls no tool.
- **Neither shows a live connection.** A run opens its own connections when the model first uses a server and closes them after the turn. The SDK does not report their state, so never show a probe as "connected".

`Status` is `ok`, `unusable`, `login_required`, `header_rejected`, `timed_out` or `failed`. `Tools` is nil unless it is `ok`; an empty list means the server offers none. `Incomplete` means the list was cut. Tool names come from the server: treat them as untrusted text. Ending the context stops the probe and its server.

## Queued messages

`Enqueue` names the run to wait for in `AfterRunID`. When that run completes, the host starts the message as the next turn, also when no client is connected. After a failure or stop the message is held until `ReleaseQueued`. `Settings` belong to the message; what it leaves out follows the conversation. While messages wait, `Start` on the conversation is `CodeConversationBusy`.

## Background commands

`StartRequest.Background` lets the agent start commands that keep running while it works and after its turn. `Jobs` lists them with the `RunID` that started them; `JobOutput` and `StopJob` work as for other jobs. When one ends by itself, the host tells the agent: it notifies the live run, or **starts a new turn without a user message**. Watch `Queue` or `ActiveRuns` to follow that turn. A notice to a live run appears among its `Steering` entries and events with `Notification` set; do not show it as the user's message. For idle notices, `QueuedMessage`, `Turn` and `DetailedTurn` carry `Notification`. Editing a queued notice clears the flag. Never infer authorship from the message text. Set `QueueSettings.Background` too for queued messages.

A job started with `StartJob` needs the workspace to itself: it is refused as `CodeBusy` while a run works, and a run is refused while it works.

## Usage and cost

`Result.Usage` and `RunActivity.Usage` sum what was reported for the run's own model requests. Subagent runs are not included.

- **No usage.** A nil `Usage` means none was reported, not zero. This is always so for a `Saved` result read from the work history.
- **Partial usage.** With `UsagePartial` set, at least one request reported no usage, so the token counts and the cost are incomplete.
- **Cost.** `Usage.Cost` (`*float64`, JSON `cost`) is the sum of the positive costs Soma reported. It is nil, and absent from the JSON, when there were none. Soma also reports zero when it has no prices, so a zero counts as unavailable and never appears as a known cost. An older host never sends the field.
- **Possibly incomplete.** A request with tokens but no positive cost adds nothing to `Cost` and does not set `UsagePartial`. Treat `Cost` as the known part of the total, not as complete.
- **Not a bill.** Soma estimates cost from its configured prices. For a subscription it is an estimate of equivalent API usage, not a charge. The contract carries no currency; do not assume one.

## Starting a host

`Open` only connects. `OpenOrStart` first tries the same, and only when no host answers runs `EXECUTABLE host serve` in the workspace.

- **One host.** Programs that launch at the same time end on the same host. The second result tells whether this call's process is the one serving.
- **It is not yours to stop.** The host outlives your program and may serve others. No call stops it. To stop it yourself, send SIGTERM to `Host().PID`; that cancels its active runs.
- **Its environment is explicit.** It gets `CALLOSUM_HOME`, `HOME`, `USER`, `PATH`, `TMPDIR` and `LANG`. Pass anything else in `Env`, such as `SOMA_URL` and `SOMA_TOKEN`; a connection saved with `callosum soma connect` needs nothing. A host that already answers keeps its own environment.
- **Failure.** The error holds the end of what the host printed. Nothing was sent. After 45 seconds, or when your context ends, a process that does not answer yet is named and left running; calling again finds it once it is ready.

## Questions

A run can ask only when its start set `Questions`. It then waits until someone answers or the run ends, which only `TimeoutMS` or a stop forces. The stream shows an operation named `AskUserTool`; call `AwaitQuestion` for its content. After attaching to a run, look for one in `state.Tools`.

An answer is an option's ID or your own text. Of competing answers one counts, and the others are `CodeQuestionUnavailable`. Questions do not survive the host.

## What recovery restores

The host keeps a bounded window of events. When a client comes back within it, it gets exactly the missed events. Otherwise it gets a snapshot, which replaces the text, and `Track` reads the run's tool operations from the work history, page by page. Each operation is in `state.Tools` once, and one that finished stays finished. This also works after a host restart. `RunState` can be saved as JSON to resume in a later process.

Recovery restores the latest state of each operation, not every event. These are lost:

- repeated `running` events, activity previews, steering and request events, and older diagnostics
- `Truncated`, `MCPStatus` and `MCPTool`, and the changed path of a remote edit, unless you had seen the finish or it is among the run's last 64
- the result of an operation the host could not save before it died: it is `ToolUnsettled` with effect `unknown`, and may have taken effect

`fn` does not see an event for an operation that recovery added. Render from `state.Tools`, not from frames alone. `state` grows with the run; a program that must bound memory can use `Follow` and read `Tools` pages on demand.

## Conversation pages

`ListConversations` covers one workspace, matched exactly. A worktree is a workspace of its own: list it by its path. Follow `Next` until it is empty, even after a short page. No conversation appears twice. One that is used while you page moves to the front, so list again from the start to see it. Assistants' own chats are left out.

## Limits

The client has no calls for assistants, attachments' contents or paired network hosts. There is no released version or compatibility promise yet; pin a commit.

## Side questions and summaries

`Client.Aside` answers from a bounded snapshot of a working or idle conversation. It runs without tools in a separate linked conversation. Cancelling the question leaves the original run alone.

`Client.Compact` replaces earlier turns in future model context with a checkpoint, not in saved history. `Client.SummarizeHandoff` returns summary text without starting the next conversation. Both take a `TransferRequest` with optional instructions and require settled work. Summary generation uses the saved model and is not included in reported usage.
