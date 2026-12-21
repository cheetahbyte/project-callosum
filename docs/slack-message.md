# Personal Slack messaging (#20)

`callosum-message` runs a foreground Slack `/callosum` adapter. It is a client of an already running [durable hosted runtime](specs/0016-hosted-connectivity.md), not another runtime or owner. The adapter serves HTTP on IPv4 loopback only. No ingress, tunnel or external account is created, and no outbound Slack API or bot token is used.

## Configure one binding

Provide a dedicated paired hosted enrollment as a JSON object with `name`, `token` and `fingerprint` (see [remote clients](specs/0017-remote-clients.md)). Store it and the Slack app signing secret separately in operator-controlled, regular private files (mode `0600` recommended). Use the host’s canonical workspace path and the full ID of an existing conversation. Create an empty, persistent `0700` receipt directory outside any agent checkout. Do not put credentials in the checkout, command arguments, or logs.

```sh
callosum-message --host https://127.0.0.1:PORT \
  --enrollment-file "$PRIVATE/enrollment.json" --signing-secret-file "$PRIVATE/slack-signing-secret" \
  --app A_ID --team T_ID --user U_ID --channel D_ID \
  --workspace /canonical/checkout --conversation CONVERSATION_ID --receipts "$PRIVATE/receipts"
```

This listener exposes only `POST /slack/commands` (default loopback port `8765`). Slack cannot reach loopback directly; production delivery would require an explicitly configured ingress, which is not provided or exercised here. Use a private Slack channel whose membership and settings you control. The app ID, workspace/team ID, user ID and channel ID must all match the signed form. Anything that can originate signed requests for that identity can start a trusted agent run in the bound workspace. Stop the adapter to disable inbound service, or revoke its dedicated enrollment on the host without affecting other clients.

## Observe and continue

- `/callosum status` reads the latest hosted run of the bound conversation. `/callosum status RUN_ID` reads a snapshot of that exact hosted run. The adapter refuses runs outside its bound conversation. The response is ephemeral plain text with the run ID, status and a bounded prefix of the answer, if present. No unrequested notifications are sent.
- `/callosum continue RUN_ID PROMPT` starts the next turn only if the given run ID is still the exact latest run of the bound conversation and the host can admit it. No steering, implicit follow-up, or new conversation can result. A successful response names the new hosted run ID; another client can observe it using the ordinary typed hosted client.

Slack signs the original form with `X-Slack-Request-Timestamp` and `X-Slack-Signature`. The adapter verifies the signature and rejects timestamps more than five minutes away. It derives the hosted request ID from the app, team and Slack's per-invocation `trigger_id`. Before sending a continuation it claims the delivery in the private directory; simultaneous requests, retries, or a fresh adapter using the same directory cannot send it again. Keep the receipt directory stable and on a local filesystem. Each attempted continuation leaves one empty file named by an opaque digest; it contains no prompt, credential, or Slack response URL. The directory grows with distinct attempted continuations.

The adapter never retries an uncertain dispatch. A crash after claiming but before dispatch can lose a delivery. If confirmation is missing, use `/callosum status` to inspect the hosted conversation before explicitly deciding whether to submit another command. Do not delete receipts to force delivery. Reconnecting and observing an existing run is read-only.

## Offline proof seam

Use `message.NewSlack(*client.Client, message.SlackOptions)` with a paired client and a temporary private receipt directory. It returns an `http.Handler` that only needs the signed form at `message.SlackPath`. On success a single `blocks[0].text.text` in Slack's ephemeral JSON reply contains the run status or the new run ID (`Started run RUN_ID`). A separate typed client can read `Conversation(ctx, conversationID)`, `Snapshot(ctx, runID)` or `Follow(ctx, runID, client.Latest(), callback)` to confirm that the new run belongs to the exact same conversation. The adapter sends `wire.StartRequest.ExpectedRunID` (`expected_run_id`) and handles `wire.CodeStaleRevision` (`stale_revision`) as a refusal.
