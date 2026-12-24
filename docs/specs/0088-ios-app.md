# 0088 — iPhone app

In progress, directed by Leonhard on 2026-12-24: use the assistants of a computer from an iPhone. The design follows the prototype he approved that day.

The app is a client of one paired runtime ([personal runtimes](../adr/0012-personal-runtimes.md)). It runs no inference and keeps no history. [Pairing](0073-client-onboarding.md), pinned TLS and revocation are those of every [remote client](0017-remote-clients.md).

## First slice

- Pair by pasting the text of `callosum device invite NAME`. A used, expired or foreign invitation is explained. The credential stays in the Keychain, and removing the computer deletes it from the phone.
- Assistants are at the top with their own animated mascots. One that waits for an answer says its question. Project chats are listed below by project; those without an assistant have no mascot.
- **All**, **Waiting**, **Working**, **Failed** and **Done** filter the chats. An assistant is never done, so it shows only under the first four. A stopped run counts as done.
- An assistant’s chat streams its reply. A message sent during a turn steers it; the button stops the turn while the field is empty.
- Questions of an assistant or of project work can be answered with an option or own words, or skipped. A recommendation is never preselected.
- Project chats can be read and their questions answered. Continuing them is left to the computer: each checkout has its own host, and routing a paired client to it is undecided.
- iOS suspends an app that is not in front. The run goes on at its owner; returning reads the chat again and follows a turn that is still live.
- A refused message returns to the field. After a lost connection the same text keeps its request ID, so sending it again never starts a second turn.

The host serves two additions to paired clients and its socket: recent chats of all projects, and waiting questions with their answers. See `internal/hosted/wire/threads.go`. An older host is recognised, and the app says that it needs an update.

## Not yet

Notifications while the app is closed, attachments, choosing models, creating assistants, continuing or starting project chats, several computers, reading chats offline, scanning an invitation, iPad layouts and the App Store. TestFlight builds are uploaded with `scripts/release-ios.command`.

## Proof

`go test ./apps/ios/phone` drives the app without its interface against a real durable host over TLS, with a loopback model provider: pairing, streaming across a suspension and relaunch, a question, stopping, a project chat of another checkout, a message sent while the host is away, a used invitation and revocation. `go test ./internal/hosted -run TestPairedClient` covers the host.
