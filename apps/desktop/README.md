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

## Follow-ups

A follow-up runs only after you confirm a sheet that names the conversation and the checkout path. The app runs `callosum resume ID "text"` in that checkout. The agent can edit files and run native shell commands without approval prompts. There is no access choice; the checkout is not a sandbox. Stop sends SIGINT, so the command records the cancellation. When the command exits, the app reloads the conversation instead of assuming an outcome.

## New conversations

New Conversation (Cmd-N, or the button in Conversations, also when the checkout has none) opens an empty composer for the selected checkout. The first message goes through the same confirmation sheet, naming the checkout, and runs `callosum -- "text"` there: `--` keeps text such as `resume` or `-v` a prompt. The answer and progress stream as for a follow-up, and Stop works the same way. Once the command exits, the app reloads the checkout's conversations and, if the one the command reported (`conversation=ID run=ID`) is listed and you are still on that composer in that checkout, opens it; text typed meanwhile stays in the composer. If no run was accepted (missing `SOMA_*`, refused, stopped early), nothing was saved and the text goes back into the composer. Only one follow-up or start runs at a time.

## Assistants

The Assistants toolbar button (enabled with a selected checkout) opens a panel for the persistent assistants of the data directory ([spec 0021](../../docs/specs/0021-assistants.md)). It lists them (`callosum read assistants`; an empty list is normal, no assistant is required), creates one by name (`callosum assistant create -- NAME`), and shows one assistant's memory by scope, its responsibilities with their directory and state, and each trigger with its run and outcome (`callosum read assistant NAME`). Assign gives the selected assistant a responsibility in the selected checkout (`callosum assistant assign -- NAME "objective"`) and starts nothing. Trigger is offered only for an active responsibility assigned in the selected checkout; it opens the same kind of confirmation sheet, naming the checkout and stating that an agent with file editing and native shell runs without approval prompts, and only Run Check runs `callosum assistant trigger RESPONSIBILITY_ID` there. Progress and Stop work as for a follow-up, and the record is reloaded when the command exits. Opening the panel only reads. The command decides what is valid; the app shows its message. Memory entries are read-only here.

## Privacy

The app stores only the chosen project directories and the binary paths. It logs no prompts, answers, diffs or environment. Run IDs it learns stay in memory for the session.

## End-to-end check

`python3 scripts/desktop-e2e.py CALLOSUM CALLOSUM_REVIEW` (from the repository root, with built binaries) saves a real conversation in a temporary Git worktree through a loopback provider, then runs the `EndToEndTests` suite, which drives the app model headlessly: checkouts, conversation, review, changed file to run, a confirmed follow-up, and a new conversation started in the empty main checkout. Plain `swift test` skips that suite. No window opens.

## Known limits

- Follow-up progress (run ID, state, notices) is read from the command's stderr lines while it streams. Saved work is read as typed JSON.

- Activity is not a complete list of runs. It shows runs from follow-ups, changed-file lookups, runs opened from conversation turns, and IDs you enter.
- `callosum-review` is delivered separately (`cmd/callosum-review`). Without it, Review explains what is missing and the rest of the app still works.
- One window. It cannot follow a run started elsewhere, edit files, or manage worktrees. A new conversation takes no work flags (model, skills, limits): it uses the command's defaults.
