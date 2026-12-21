# Local browser client (#20)

Run the durable owner first in the checkout (`callosum host serve`). Note the
socket path it reports. In a separate terminal, generate a fresh browser token
in a directory only you can access, then start the adapter explicitly:

```sh
(umask 077; openssl rand -hex 32 > "$HOME/.callosum-web-token")
go run ./cmd/callosum-web --socket /absolute/path/to/host.sock \
  --token-file "$HOME/.callosum-web-token"
```

Open the printed loopback address manually, paste the token from the private
file, and enter a full conversation ID (for example one from `callosum read conversations`). Review the latest run and its revision. Active runs refresh on
this page; once a run ends, its displayed ID pins the next message. If another
client advances it or dispatch is uncertain, reopen the conversation and review
it; the browser never resends a message. **Lock** clears this page's credential
and view. Closing the page or adapter does not cancel the hosted run. To revoke
this adapter's credential, stop it and use a newly generated token on restart.
Delete the token file when no longer needed.

The listener accepts only literal loopback addresses (`--listen [::1]:8787` is
also valid). Use the exact printed origin. This single-user adapter is not for
reverse proxies, public serving, port forwarding or sharing a token. The browser
credential stays in page memory and travels only in an Authorization header; the
host still uses its private socket. No provider credential or endpoint is needed
by the adapter. The ordinary agent runs with the host's OS access (ADR 0011).

## Cross-client integration seam

Tests can call `web.Listen(ctx, "127.0.0.1:0", token, hostedClient)` from
`internal/web`, use `Server.URL()` for the selected origin, and close with
`Server.Close()` followed by `Server.Wait()` (or cancel `ctx`). Use a 64-digit
hex token and send `Authorization: Bearer <token>` on every API request. For POST,
also set `Origin` to `Server.URL()` and `Content-Type: application/json`.

| Request | Successful JSON response |
| --- | --- |
| `GET /api/conversations/{conversation_id}` | `wire.Snapshot`; its `run_id` is the revision |
| `POST /api/continue` with `conversation_id`, `expected_run_id`, `request_id`, `prompt` | `wire.StartResponse`, 201 for new work or 200 for a receipt |

A stale pin returns 409 and `wire.ErrorResponse` with code `stale_revision`.
`uncertain` means that no receipt was confirmed, not that no work started. The
shared Go API is `client.Client.Conversation(ctx, id)` and
`client.Client.Start(ctx, wire.StartRequest{ConversationID: id, ExpectedRunID: revision, ...})`.
`TestBrowserContinuesHostedConversationAndReconnects` proves browser/Unix client
interoperability against one durable host and a synthetic loopback provider.
