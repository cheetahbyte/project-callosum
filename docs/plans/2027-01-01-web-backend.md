# Connect the web interface to the runtime

**Approved** · 1 January 2027 · M9 · #20 · checked against `504725d`

**Goal.** Open the web interface, see real conversations, open one and read it, including a reply that is still being written. Nothing can be sent or changed yet.

## What exists

- `callosum web` and `internal/web` already serve a JSON API on loopback. They check the origin and a token, and talk to a running host over its private socket. Today they can read one conversation's latest run and continue it.
- The host can already list conversations (`GET /v1/threads`), return a whole conversation (`GET /v1/threads/{id}`) and stream a run from a cursor (`GET /v1/runs/{id}/events`).
- Paired clients can use a WebSocket, but it needs the credential in the `Authorization` header. Browsers cannot set that header on a WebSocket.

## Approach

Extend `callosum web`. The browser talks only to it, on one origin, and it talks to the host. The page never holds a host credential, the host needs no CORS, and live replies arrive as a streamed `fetch` response, so the browser needs no WebSocket.

TanStack Query owns fetched data. The live stream is kept beside the saved conversation and shown in its last turn. When a run ends, the saved conversation is fetched again and replaces the streamed text. Steering, queues and recovery stay in the runtime.

## Where the design and the data differ

| The design shows | The host returns today | First version |
| --- | --- | --- |
| Your messages on the right edge | Every turn of a conversation, in one response | Works without a backend change |
| Earlier messages load as you scroll | No paging within a conversation | Load it whole. The largest of 25 real conversations is 23 KB and takes 25 ms |
| All conversations | The newest 100 across all projects | Show those, grouped by project |
| A diff | Only the paths that changed | "Changed 3 files" with the paths |
| A command and its result | Counts per tool, without the command | A summary such as "Ran 4 commands, 1 failed" |
| A steered message in its place | Its text and state, but not its position | Show it below the message that started the run |
| Queued messages | No HTTP route | Hide until sending is added |

Diffs and commands matter most to the design. They need a deliberate backend change, because both can contain private file contents. That is a separate proposal.

## Slices

### 1. Read real conversations on this Mac

- **Go:** add read-only routes to `internal/web` for the conversation list, one conversation and a run's event stream. Exempt only the stream from the 20-second write timeout.
- **Web:** add TanStack Query and a small data layer with the same shape the components use now. Keep the mock available for design work. The Vite dev server forwards `/api` and adds the token, so it never reaches the page.
- **Message ids:** derive them from the run ID and the part's position, so the long-chat list stays stable when a reply turns from streamed into saved.
- **Checks:** Go tests for each route, a wrong token, a wrong origin, a cancelled stream and a run owned by another process. In the browser, open a real long conversation, reload during a reply and stop the host. The last known state must stay readable and nothing may start twice.

### 2. Open it without the dev server

- `callosum web` serves the built page from a directory given at start, so ordinary Go builds still need no JavaScript tools.
- Replace the token in the page's requests with a sign-in that sets an `HttpOnly`, `SameSite=Strict` cookie. Keep the origin check.
- Widen the content security policy only as far as the avatars, code highlighting and diffs need. Test it in the built page.

### 3. Use it from MiniPC

- Run `callosum web` next to the host. Keep it on loopback and publish it on the private network with `tailscale serve`, as [spec 0007](../specs/0007-hosting-and-connectivity.md) already proposes. This needs an explicitly configured public origin.
- Replace the shared token with one revocable credential per device. Removing a device closes its open streams and leaves accepted work running.

### 4. Act

Send, steer, stop and answer questions, then assistants and the model picker. Each request has an ID, so a resend starts nothing twice. An unclear result is shown as unclear and is never retried automatically.

## Decisions

1. **Where the interface lives.** `docs/architecture.md` said that user interfaces live outside this repository. It now names the web interface as the exception, because `apps/web/` and `callosum web` have to change together.
2. **Types.** The engineering guide asks for types generated from OpenAPI. For now the browser checks the few responses with ArkType, tested against sample responses written by the Go tests. Generate them once slice 4 adds commands.

The accepted behavior is in [spec 0007](../specs/0007-hosting-and-connectivity.md#web-interface).

## Not included

Access from the public internet, accounts or roles, several hosts at once, file uploads, notifications and messaging clients.
