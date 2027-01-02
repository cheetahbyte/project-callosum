# Loopback JSON API

One adapter covers every project in the data directory (`CALLOSUM_HOME`, by default `~/.callosum`). Generate a separate token in a private directory.

```sh
(umask 077; openssl rand -hex 32 > "$HOME/.callosum-web-token")
go run ./cmd/callosum web \
  --token-file "$HOME/.callosum-web-token"
```

Use the printed origin with the API paths below. The root and static asset paths return 404. Keep the listener on loopback. Grant the token only to clients you trust with the host's OS access. Restart with a fresh token to revoke access. Stopping the adapter leaves hosted work running.

Listing and reading conversations needs no running host and starts none. To follow a live reply or continue a conversation, the adapter finds its host among those on their default sockets. A host started with its own `--socket` is not found. Work that no host can stream, such as a standalone command, is refused with `not_owner`. Continuing without a running host returns 503 and starts nothing.

Each listed conversation has a `project_id`. Checkouts of one repository share it, and projects with the same name keep separate IDs. It is absent when the project is unknown.

## Cross-client integration seam

Tests can call `web.Listen(ctx, "127.0.0.1:0", token, source)` from
`internal/web`, where `source` is `web.Local(dataDir)` or one hosted client. Use `Server.URL()` for the selected origin, and close with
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
`TestBrowserContinuesHostedConversationAndReconnects` proves HTTP and Unix client
interoperability against one durable host and a synthetic loopback provider.
