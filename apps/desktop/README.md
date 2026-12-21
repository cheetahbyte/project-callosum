# Callosum desktop

A native macOS app (SwiftUI, macOS 14 or newer) for the local `callosum` command. Pick a project and one of its checkouts, review what changed there, trace a changed file to the run and conversation responsible, read the conversation, send an explicit follow-up, or start a new conversation, each running in exactly that checkout. See [the spec](../../docs/specs/0022-ade.md).

The app is a client of the command. It loads saved conversations, runs and file changes through the versioned JSON interface in `callosum read`. It also runs `callosum-review` and `git worktree list`. It never opens the database.

## Build, test, run

```sh
cd apps/desktop
swift build
swift test
swift run CallosumDesktop
```

No third-party packages, so all three work offline. `CallosumKit` is the UI-free library: process launching, binary lookup and command output decoding. `CallosumDesktopUI` holds the app model and views. `CallosumDesktop` is the executable.

## Finding the binaries

Each of `callosum` and `callosum-review` is looked up in this order:

1. the path set in Settings (Cmd-,)
2. `CALLOSUM_BIN` or `CALLOSUM_REVIEW_BIN`
3. next to the other binary
4. `PATH`

An app opened from the Finder gets a minimal `PATH`. Set the path in Settings, or start the app from a shell. Settings shows which file each lookup found.

Listing and showing conversations and runs needs no credentials. A follow-up does: the `SOMA_*` variables must be in the environment the app starts from. The app passes its own environment to `callosum` unchanged and never reads or shows it. If a variable is missing, `callosum` refuses the follow-up, nothing is recorded, and the app shows the command's message.

## Layout and keyboard

One window: a sidebar, the conversation, and an optional inspector.

- **Sidebar.** Projects, with the selected project's checkouts indented below it, then the selected checkout's conversations grouped by day (Today, Yesterday, Previous 7 Days, Previous 30 Days, Older), newest first. A conversation is listed by the first line of its first prompt once the app has read it this session, otherwise by its ID. A pencil marks an unsent draft, a spinner the running follow-up. Arrow keys move through the list.
- **Conversation.** Your messages on the right, answers below them, the composer at the bottom. Send (Cmd-Return) opens the confirmation; while this conversation's run streams, the button becomes Stop.
- **Inspector** (Option-Cmd-I, or the toolbar button). Review lists the checkout’s changed files, Activity its saved runs, and Inbox its latest responsibility checks. Choosing a file or run opens it in place of the conversation; Back (Cmd-[, or the toolbar arrow) returns to the conversation it was opened from.

Each conversation, and the new-conversation composer, keeps its own draft per checkout while you switch, in memory only. Shortcuts: Cmd-N new conversation, Option-Cmd-Up and Option-Cmd-Down previous and next conversation, Cmd-L focus the composer, Shift-Cmd-R review changes, Shift-Cmd-A activity, Cmd-R refresh, Cmd-O add project.

## Follow-ups

A follow-up runs only after you confirm a sheet that names the conversation and the checkout path. The app runs `callosum resume ID "text"` in that checkout. The agent can edit files and run native shell commands without approval prompts. There is no access choice; the checkout is not a sandbox. Stop sends SIGINT, so the command records the cancellation. When the command exits, the app reloads the conversation instead of assuming an outcome.

## New conversations

New Conversation (Cmd-N, or the button in Conversations, also when the checkout has none) opens an empty composer for the selected checkout. The first message goes through the same confirmation sheet, naming the checkout, and runs `callosum -- "text"` there: `--` keeps text such as `resume` or `-v` a prompt. The answer and progress stream as for a follow-up, and Stop works the same way. Once the command exits, the app reloads the checkout's conversations and, if the one the command reported (`conversation=ID run=ID`) is listed and you are still on that composer in that checkout, opens it; text typed meanwhile stays in the composer. If no run was accepted (missing `SOMA_*`, refused, stopped early), nothing was saved and the text goes back into the composer it was sent from, even if you have moved on. Only one follow-up or start runs at a time.

## Hosted work

When `callosum host serve` runs in the selected checkout, the toolbar shows **Hosted** and a confirmed message runs in that host instead of as a child of the app; otherwise it shows **Local** and everything above applies. The confirmation says which. Click the label to check again; selecting a checkout or Refresh also checks. The app never starts a host.

The app talks to the host only through `callosum host bridge`: one JSON request on stdin, NDJSON on stdout, one process per operation, run in the checkout. It never interprets the bridge's stderr. Quitting ends the bridge processes that follow runs; ending a bridge never cancels a run.

- **Lifetime.** A hosted run belongs to the host. Closing the window, switching checkouts or quitting the app stops only the app's following; the run continues. Runs in several checkouts proceed at once. When you select a checkout, the app lists its host's active runs and follows them again from where it left off. If the host answers but cannot list them, the toolbar shows **Hosted, runs not listed** with the reason; new work still runs there, and a click lists again.
- **Following.** The answer streams by cursor. After a broken stream or the bridge's `disconnected` the app follows again from the last cursor, up to five times in a row; then it shows **Not following** with Reconnect.
- **Stop and steer.** Stop asks the host to cancel the run; the outcome arrives as the run's end. While the conversation's run is active, the composer's send button steers it (no second confirmation: steering starts nothing).
- **Uncertain sends.** If the bridge does not confirm a start or steering message (it reports `uncertain`, times out or exits without a reply), the app shows it as unconfirmed and does not resend it. **Send Again** resends it with the same request ID, so the host never runs it twice.
- **Refusals.** A refused start returns the text to its composer. `conversation_busy` means the conversation has an active run: the app finds it, and the composer steers it. If the host has gone, the next message runs locally, after a new confirmation; nothing falls back on its own.

## Assistants

The Assistants toolbar button (enabled with a selected checkout) opens a panel for the persistent assistants of the data directory ([spec 0021](../../docs/specs/0021-assistants.md)). It lists them (`callosum read assistants`; an empty list is normal, no assistant is required), creates one by name (`callosum assistant create -- NAME`), and shows one assistant's memory by scope, its responsibilities with their directory and state, and each trigger with its run and outcome (`callosum read assistant NAME`). Assign gives the selected assistant a responsibility in the selected checkout (`callosum assistant assign -- NAME "objective"`) and starts nothing. Trigger is offered only for an active responsibility assigned in the selected checkout; it opens the same kind of confirmation sheet, naming the checkout and stating that an agent with file editing and native shell runs without approval prompts, and only Run Check runs `callosum assistant trigger RESPONSIBILITY_ID` there. Progress and Stop work as for a follow-up, and the record is reloaded when the command exits. Opening the panel only reads. The command decides what is valid; the app shows its message. Memory entries are read-only here.

**Open Conversation** on accepted work reads the exact saved conversation and checks that it contains the recorded run. It opens in the responsibility’s checkout, switching to it if listed in the current project. Otherwise select that checkout first. Unaccepted work, missing links and unavailable conversations are shown as such. Opening a result never starts a run or sends a message, and each composer keeps its draft.

## Inbox

Open **Inbox** in the inspector (Shift-Cmd-I) to see the latest recorded trigger of each responsibility across assistants in the selected checkout. The conversation and its composer stay in place. The inbox uses `callosum read inbox` ([spec 0039](../../docs/specs/0039-ade-inbox.md)); it keeps the command’s order, shows when each check triggered and its recorded outcome, and shows when no run was accepted.

**Open Conversation** verifies the exact saved conversation and run before opening them in this checkout. If the link is missing or the conversation cannot be read, the current conversation and drafts are left alone. Switching checkouts discards pending inbox reads. Refresh Inbox (or Cmd-R while the inbox is shown) reads the latest records on demand. The inbox does not poll, track unread items, or start work.

For a completed check, **Show Decision Brief** reads the decision for that exact run and conversation (`callosum read decision RUN_ID`). If the saved answer contains no brief, the row says so; you can still open the conversation. **Hide Decision Brief**, refreshing, leaving the inbox or switching checkouts dismisses the brief and cancels any pending read. Reading the brief does not change the open conversation or its draft, call a model, or act on the recommendation.

## New checkouts

New Checkout (in the sidebar, below the selected project's checkouts) runs `callosum workspace create` in the selected checkout. It adds a clean, detached Git worktree of that checkout's commit in `workspaces/` of `CALLOSUM_HOME`. Your checkout's files, index and branches do not change, and it works while an agent is busy there. The app then lists the new checkout with the others, selects it and opens a new conversation, so a second assignment can run in parallel. Review shows only that checkout's changes. Select the other checkout to go back. A refusal (for example, a directory outside a Git repository) shows the command's message. Nothing in the app removes a checkout: run `git worktree remove PATH` when you no longer need it. See [spec 0035](../../docs/specs/0035-parallel-checkouts.md). Each checkout has its own host: a new checkout runs locally until `callosum host serve` runs in it.

## Privacy

The app stores only the chosen project directories and the binary paths. It logs no prompts, answers, diffs or environment. Run IDs, drafts and conversation titles stay in memory for the session.

## End-to-end check

`python3 scripts/desktop-e2e.py CALLOSUM CALLOSUM_REVIEW` (from the repository root, with built binaries) saves a real conversation in a temporary Git worktree through a loopback provider, then runs the `EndToEndTests` suite, which drives the app model headlessly: checkouts, conversation, review, changed file to run and back to the conversation with its draft, a confirmed follow-up, a new conversation started in the empty main checkout, and a second assignment in a checkout created from the main one. It then runs `AssistantEndToEndTests`, which creates an assistant, assigns it in the worktree, triggers it there after confirmation, and opens the saved result from a fresh app model. Plain `swift test` skips both suites. No window opens.

`python3 scripts/desktop-hosted-e2e.py CALLOSUM` serves a real durable host in a temporary checkout with a loopback provider whose requests wait for the test, then runs the `HostedEndToEndTests` suite: a hosted start, stopping to follow as on quit, a resent start reported as a duplicate, a new session that finds and follows the run, a continued conversation, and an explicit stop. It checks that the provider saw exactly one request per run.

`python3 scripts/desktop-parallel-e2e.py CALLOSUM` runs the `ParallelHostedEndToEndTests` suite: the app creates two checkouts, a host serves each, a conversation starts in each host and both wait in the provider at once, and after the app stops following a new session finds and follows each run in its own checkout.

## Known limits

- Follow-up progress (run ID, state, notices) is read from the command's stderr lines while it streams. Saved work is read as typed JSON.

- Activity lists the checkout's saved runs across all its conversations, newest first, up to 200, read from the command's history. A run still working is marked live, and one with no recorded outcome is shown as unfinished, not as failed. You can still enter a run ID.
- Conversation titles come only from conversations opened this session: `read conversations` has no title.
- `callosum-review` is delivered separately (`cmd/callosum-review`). Without it, Review explains what is missing and the rest of the app still works.
- Hosted work needs a `callosum` with `host bridge`. An older command refuses it and the app works locally. A host started after a checkout was selected is noticed on Refresh or a click on the label.
- Activity lists a hosted run once it ends; while it runs it shows in its conversation.
- One window. It cannot follow a local run started elsewhere, edit files, or remove worktrees. New Checkout always uses the selected checkout's commit. A new conversation takes no work flags (model, skills, limits): it uses the command's defaults.
