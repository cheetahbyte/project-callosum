# Go client

`github.com/cheetahbyte/project-callosum/client` lets a Go program outside this repository, such as a terminal UI, direct a running local host. It links only the standard library and the host contract: no runtime, database or model access. macOS and Linux only.

[`examples/external-client`](../examples/external-client/main.go) is a complete caller in a module of its own. With `callosum host serve` running in a checkout:

```sh
cd examples/external-client
go run . -workspace /path/to/checkout 'Summarize the repo layout'
go run . -workspace /path/to/checkout -list
```

## Calls

| Task | Call |
| --- | --- |
| Connect to a workspace's host | `Open(ctx, Options{Workspace: dir})`, or `Options{Socket: path}` for `host serve --socket` |
| Find running hosts | `Discover(ctx, "")` |
| Start, or continue a conversation | `Start` with a `RequestID`, `Prompt` and optional `ConversationID` |
| Stream text and tool progress | `Follow(ctx, runID, Latest(), fn)` |
| Detach | end the context of `Follow`, or return an error from `fn` |
| Resume | `Follow(ctx, runID, After(view.Cursor), fn)` |
| Steer, stop | `Steer`, `Cancel` |
| Running work | `ActiveRuns`, `Run`, `LatestRun` |
| Saved work | `Conversations`, `Conversation` |
| Continue a conversation from another checkout | `OpenConversation(ctx, "", id)`, then `Start` on that client |

## Rules a caller relies on

- **Detaching never stops work.** Only `Cancel` does. `Close` releases connections.
- **Resending is safe with the same request ID.** `Start` and `Steer` never retry. After `ErrUnavailable` or an `*Error`, that call started nothing. After any other error the outcome is unknown: resend the identical request, and the host reports the existing run as `Duplicate`. Keep the ID until the call succeeds.
- **A snapshot replaces what you show.** `Follow` reconnects by itself and continues after the last cursor. When the host no longer has those events it sends a snapshot. Keep one `View` per run and call `view.Apply(frame)` for every frame. Tool events that fell out of the window are not in the snapshot.
- **After a host restart** a run is read from the work history as one snapshot with `Saved` set. A run the host was working on when it stopped is reported ended and is not resumed.
- **One turn at a time.** `Start` on a conversation that is still working is `CodeConversationBusy`: steer the live run or wait.
- **Tool events are metadata.** They carry the tool's name, phase and outcome, never arguments or results. Redacted previews of the running operation arrive as `EventDiagnostic` with `Activity`.

## Limits

The client does not start a host. It has no calls for assistants, waiting questions, attachments' contents, model discovery or paired network hosts. `Conversations` returns the 100 most recent across all workspaces. There is no released version or compatibility promise yet; pin a commit.
