# Loopback JSON API

`callosum web` covers every project in the data directory (`CALLOSUM_HOME`, by default `~/.callosum`). It needs no token.

```sh
callosum web open
```

Homebrew installs the page with the program, in `share/callosum/web`. For a program built from a checkout, run `./scripts/install-web.sh` once. It builds the page into `web` in the data directory and needs Bun. A page installed with the program comes first. `web open` starts the server in the background if none answers on `127.0.0.1:8787`, replaces one older than the installed program, and opens the browser. `callosum web serve` runs it in the foreground, with `--listen` for another address and `--page` for another page directory.

The server listens only on loopback and answers only requests for its exact address. Changes also need its own origin, so other websites cannot send prompts. Stopping it leaves hosted work running.

Listing and reading conversations needs no running host and starts none. Sending starts the project's host if none is running. If that fails, the answer is `host_not_started`, or `checkout_missing` when the folder is gone, and nothing was sent. To follow, steer or stop a reply, the adapter finds its host among those on their default sockets. A host started with its own `--socket` is not found. Work that no host owns, such as a standalone command, is refused with `not_owner`.

Sending waits up to 55 seconds, because a host may have to start first.

Each listed conversation has a `project_id`. Checkouts of one repository share it, and projects with the same name keep separate IDs. It is absent when the project is unknown. `project_path` is the folder where a new conversation starts.

## Cross-client integration seam

Tests can call `web.Listen(ctx, web.Options{Address: "127.0.0.1:0", Source: source})` from
`internal/web`, where `source` is `web.Local(dataDir, launch)` or one hosted client. Use `Server.URL()` for the selected origin, and close with
`Server.Close()` followed by `Server.Wait()` (or cancel `ctx`). For POST,
set `Origin` to `Server.URL()` and `Content-Type: application/json`.

| Request | Successful JSON response |
| --- | --- |
| `GET /api/assistants` | `runtime.AssistantsView`, including optional `chat` summary and linked `work` |
| `GET /api/assistants/{assistant_id}/chat` | `runtime.ConversationView` for its persistent main chat; empty `id` and `turns: []` before its first message |
| `POST /api/assistants/{assistant_id}/chat` with `request_id`, `prompt` | `wire.StartResponse`; text-only, questions enabled, 201 for new work or 200 for a receipt |
| `GET /api/info` | The server's `pid`, `data_dir` and `started` time |
| `GET /api/conversations/{conversation_id}` | `wire.Snapshot`; its `run_id` is the revision |
| `POST /api/continue` with `conversation_id`, `expected_run_id`, `request_id`, `prompt` | `wire.StartResponse`, 201 for new work or 200 for a receipt |
| `POST /api/start` with `project_id`, `request_id`, `prompt` and optionally `worktree` | `wire.StartResponse` for a new conversation in a listed project. `worktree: true` starts it in a new worktree, which needs a registered project |
| `POST /api/runs/{run_id}/steer` with `request_id`, `message` | `wire.SteerResponse` |
| `POST /api/runs/{run_id}/cancel` with `{}` | `wire.Snapshot` |
| `GET /api/questions` | `runtime.UserQuestionsView`, the questions waiting for an answer |
| `POST /api/questions/{question_id}/answer` with `option_id` or `custom` | `{}` |

A stale pin returns 409 and `wire.ErrorResponse` with code `stale_revision`.
`uncertain` means that no receipt was confirmed, not that no work started. The
shared Go API is `client.Client.Conversation(ctx, id)` and
`client.Client.Start(ctx, wire.StartRequest{ConversationID: id, ExpectedRunID: revision, ...})`.
`TestBrowserContinuesHostedConversationAndReconnects` proves HTTP and Unix client
interoperability against one durable host and a synthetic loopback provider.

## Existing assistants

Assistant reads use the durable runtime directly and never launch a host. Main chats stay out of project conversation lists. The assistant list includes its main-chat summary and saved project-work links, so the existing sidebar and activity panel can observe work started by another local client. Questions from that work name both the main and coding conversations; answering either view settles the same durable question.

Sending uses the existing local hosted chat path, not an ordinary project continuation. The adapter finds a discoverable host still retaining the assistant's latest turn; otherwise it starts a host in the data directory. Assistant identity and private workspace selection stay in the runtime. No browser-supplied workspace, attachments, model selection, or management action is accepted. Main-chat attachment paths are stripped just as for project threads. Existing stream, steer, cancel, and question endpoints also apply to owned assistant runs. Project work and proactive reporting not registered as hosted runs remain readable by polling and may report `not_owner` for live controls. Use the main assistant to direct that work.
