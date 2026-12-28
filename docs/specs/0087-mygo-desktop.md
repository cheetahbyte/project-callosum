# 0087 — MyGo desktop

In progress, directed by Leonhard on 2026-12-23: replace the SwiftUI app with a Go app built with [MyGo](https://github.com/egoist/mygo), and follow the layout of the Codex app closely. The SwiftUI app was removed on 2026-12-24. MyGo is a beta; its version is pinned in `go.mod`.

The app is a client. It reads saved work through the runtime API and starts, follows, steers and stops runs through the [hosted client](../../internal/hosted/client/local.go), which also decides which host owns a conversation. It never opens the database or runs inference itself.

## First slice

- The sidebar lists projects, pinned chats and recent chats of all projects, with search. The first launch takes over the project list of the SwiftUI app without changing it.
- Projects expand in place to their five latest chats, with **Show more** for the rest. The app remembers which are open.
- Each assistant has a row below **New chat** with its own outline, a spinner while it works and a count of replies not seen yet, including those that another client or finished project work caused. The row opens its main chat ([0058](0058-standalone-assistant-chats.md)), which runs in the home directory's host and keeps a model of its own. Work it started in projects is linked below the reply.
- An assistant's chat looks like a messenger: its animated mascot and name float over the top, your messages take its color (darkened until white text is readable), and each update and answer is a bubble of its own. Tools show only while it works. The first message and those after a pause of an hour are dated, and a line marks replies that were unread when the chat was opened. The name opens the choice of model.
- Assistants of paired hosts ([0074](0074-multi-runtime-desktop.md)) are listed after this Mac's, with the host's name. Their chats, files, models and stops go to their own host over its pinned connection, and never fall back to this Mac. Project work they did there can be read, not continued. Hosted runs cannot ask questions ([0082](0082-ask-user.md)). The pairings and Keychain items are those of the SwiftUI app; macOS asks once before this app may read them. An unreachable host keeps its assistants in the list, marked offline.
- Settings fill the window: the Soma account of this Mac, provider usage, notifications, keeping awake, opening at login, color mode, glass, shortcuts and paired hosts. Every setting shown has an effect. The switches are the system's own. The sidebar shows the window's material under a tint unless that is turned off.
- Notifications tell about runs that ended in coding chats and about new assistant messages, each with its own switch. They cover chats of this Mac's listed projects and of paired hosts, also when a chat was never opened here. A chat in front of the user stays quiet, each run is announced at most once, and what was there at launch is not news. A click opens the chat. If macOS refuses, Settings says so and links to System Settings. The app must be running: chats of this Mac are read every 10 seconds, those of hosts every 30.
- The menu bar item ([0068](0068-menu-bar-assistant.md)) opens the chat of one assistant in a small panel. While it is shown, closing the window only hides it.
- Releases update themselves with MyGo's updater. They check daily, or from the app menu, the menu bar item and **Settings → General**, and show what changed before they install. An update must be signed with the update key; if a new version does not start, the previous one comes back. Copies built on the Mac they run on never update themselves. The builds and their notes are at `downloads.orbiq.one/callosum`, a Cloudflare R2 bucket: the updater signs in nowhere, so anyone with the address can download them.
- A question an assistant or its project work asks ([0082](0082-ask-user.md)) shows as a card above the message field of the originating chat, and a mark in the sidebar while that chat is closed. Choose an option by click or number, or write an answer, and send it. A recommendation is never preselected. **Skip** answers that the user skipped the question and the assistant should use its own judgment. Closing the card answers nothing: the question keeps waiting, and opening the chat or its status shows it again. A waiting question survives a relaunch, and an answer that came too late says that it was not used.
- A new chat needs a project. The app starts a missing private host ([0086](0086-desktop-runtime.md)) before it sends. A refused message returns to the composer. After an unconfirmed start, sending the same message again repeats its request ID.
- A reply streams as Markdown under a collapsed status with elapsed time, tools and earlier updates. The composer steers a live run; its button stops it when empty. Closing the app leaves the run going, and opening the chat follows it again.
- Code Review shows the uncommitted changes of the chat's checkout.
- The composer picks a model and effort and attaches files. **Full access** is a statement, not a choice: agents are [trusted by default](../adr/0011-trusted-agents.md).

Controls of the Codex app that Callosum has no behavior for are left out instead of shown without effect.

## Not yet

Creating and editing assistants, avatar proposals, skills, subagents, the Soma connection of a host, Computers, background services. The SwiftUI app had these; use the CLI until they are here.

## Proof

`go test ./apps/desktop` drives the app without a window against a real durable host, history and Git checkout, with a loopback model provider: reply and relaunch, follow-up, stop, closing during a run, steering, refusal, pinning, review, search, model choice, assistants’ chats and unread replies, questions, settings, Soma sign-in, notifications, the menu bar, a second paired host over TLS, and expanding projects. Set `CALLOSUM_DESKTOP_SNAPSHOTS` to a directory to also save what they show as images. `go run -tags preview ./apps/desktop` shows the question card alone with made-up questions.
