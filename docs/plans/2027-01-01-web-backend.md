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

## One interface for every project

One `callosum web` serves one OS user and data directory. Projects are groups and filters in it, not separate servers or addresses. Today it is tied to the socket of one checkout host. The list already covers every project, because the hosts share a data directory, but a reply running in another host is refused with `not_owner`.

`callosum web` resolves the target itself:

| Action | Target |
| --- | --- |
| List and read saved conversations | The shared data directory; no checkout host has to run |
| Follow a live reply | The host that owns the run, tried first in the conversation's checkout |
| Send, steer or stop | The host that serves the conversation |
| Start a conversation | The host of the chosen project's checkout, optionally with a new worktree |
| Assistant chat | Its own area outside the projects |

- **Routing stays in Go.** The browser sends conversation, run and project IDs, never a path or socket. The checkout comes from the saved conversation. A worktree's work usually belongs to the host of the checkout that created it.
- **The interface starts on demand.** `callosum web open` starts it in the background and opens it.
- **Checkout hosts start on demand**, when something is sent. Reading and following never start one. Reuse the existing launch path in `client/launch.go`.
- **Projects appear by themselves** once they are registered or have a conversation. If the checkout is missing, its conversations stay readable and sending is refused.
- **Work in a standalone CLI process** has no host to follow. Show its last saved state and say that it runs elsewhere.

A single host for all projects would remove the routing, but changes workspace binding, sockets and restarts. It is not needed for this.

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

### 2. Reach every project

- Replace the required `--socket` with the data directory. Read saved conversations from it and find the host for live replies through the conversation's checkout.
- Add project identity to the list, so that two projects with the same name stay separate.
- **Checks:** Go tests with two checkout hosts on one data directory: follow a live reply in each, stop one and keep reading both, read with no host running, and confirm that reading starts none. Cover a missing checkout and a run in a standalone process.

### 3. Open it without the dev server

- `callosum web` serves the built page from the data directory, so ordinary Go builds still need no JavaScript tools.
- Remove the token. Agents run as the user and can read everything anyway, so a local secret protects nothing. Keep the host and origin checks.
- `callosum web open` starts the server in the background when needed and opens the browser.
- Widen the content security policy only as far as the avatars, code highlighting and diffs need. Test it in the built page.

### 4. Use it from MiniPC

- Run `callosum web` next to the hosts. Keep it on loopback and publish it on the private network with `tailscale serve`. This needs an explicitly configured public origin.
- Add one revocable credential per device. Removing a device closes its open streams and leaves accepted work running.

### 5. Act

Start the checkout's host if none is running, then send. A failed start sends nothing and says so.

Send, steer, stop, answer questions and start a chat in a listed project, optionally in a new worktree. Assistants, the model picker and queued messages come later. Each request has an ID, so a resend starts nothing twice. An unclear result is shown as unclear and is never retried automatically.

## Decisions

1. **Where the interface lives.** `docs/architecture.md` said that user interfaces live outside this repository. It now names the web interface as the exception, because `apps/web/` and `callosum web` have to change together.
2. **Types.** The engineering guide asks for types generated from OpenAPI. For now the browser checks the few responses with ArkType, tested against sample responses written by the Go tests. Generate them once slice 5 adds commands.

The accepted behavior is in the [client specification](../specs/clients.md#web-interface).

## Not included

Access from the public internet, accounts or roles, runtimes on several machines at once, file uploads, notifications and messaging clients.
