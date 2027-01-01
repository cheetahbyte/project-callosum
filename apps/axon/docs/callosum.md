# Sessions on Callosum

Every Axon session is a conversation on a Callosum host. The host runs the agent and saves the conversation. Axon is a client of it through Callosum's public Go SDK.

## Hosts and workspaces

Axon uses the current directory as the workspace. It joins that workspace's host, or starts `callosum host serve` from `PATH`. The host is separate from the terminal and keeps running after you leave.

Use a workspace you trust. The host runs commands and modifies files as your OS user. Callosum, not Axon, controls tools and permissions. One agent run works in a workspace at a time, so a prompt from a second terminal in the same directory is refused while a run is active.

If the connection fails, Axon reports it and exits. If it loses sight of a run, the run may still be working: resume the conversation to rejoin it.

`-c`, `--resume` and `/resume` find only Callosum conversations of this directory. Native Axon session logs are not read or migrated.

## Input during a run

- **Enter** sends a text correction to the active run. The host can apply it at the next model request, not in the middle of a tool call. Corrections are limited to 16 KiB, and `/skill:NAME` is plain text in one. A correction already sent can't be recalled. If the run ends before taking it, the text returns to the input.
- **Alt+Enter** (Option+Enter on a Mac) holds a follow-up in this terminal. After a successful run, Axon sends the next one in the same conversation. If the run fails or is cancelled, follow-ups return to the input.
- **Alt+Up** takes back unsent follow-ups for editing.
- **Images** can go with a follow-up, not with a correction.

Callosum doesn't store follow-ups. Leaving with some waiting asks for confirmation and then prints their text.

If Axon can't tell whether the host accepted a prompt, it returns the text and says so. Send the same text again to rejoin that run without running it twice.

## Images

Attach up to eight PNG, JPEG, GIF or WebP images, each up to 5 MB. Axon writes them to a private temporary folder and deletes them once the host has accepted the prompt and kept its own copy. A model that the catalog lists without image input is refused before sending. Until the model is known, Axon can't check this.

## Saved tool results

A conversation started here keeps reply text, tool arguments and results in Callosum's local history, unencrypted, so later turns can use them. They can hold secrets. Click a call to read its saved result.

Resuming follows the conversation's latest turn. If that turn did not keep tool results, for example because `callosum` started it without `--retain-context`, new turns don't either and Axon says so. Reasoning is not saved.

## Side questions

After the first prompt, `/btw QUESTION` asks the conversation’s last saved model about a snapshot of prompts, completed answers and tool status. The snapshot excludes tool output and unfinished reply text. Callosum saves the exchange separately. It does not enter the main conversation, `/resume` picker or `-c` selection.

## Read-only mode

Start with `axon --read-only` or toggle `/ro` while idle. Turns you start can only list, read, find and grep. This setting does not stop existing background commands or restrict follow-up turns they trigger. Check for outstanding jobs before relying on it.

## Delegated runs

Open `/agents` to see delegated runs that are working and their latest tool. Callosum reports no names, tasks, models or usage for them, so `Child 1` is a label local to this terminal. The panel is read-only. After a reconnect, earlier activity may be missing.

When one fails, Axon names the `callosum history` command that shows its work. A failed tool is a clue, not necessarily the reason.

## Known gaps

Compared with native Axon:

- The agent can't ask you questions through a panel.
- Reasoning isn't shown.
- An edit shows its file, not a diff or line counts.
- Delegated runs can't be stopped one by one, and their tokens aren't shown.
- Axon's hooks, prompt templates, agent definitions, project checks and `@agent` mentions are gone.
- Glia sandboxes ("Run on") are gone.
- A model or thinking level chosen with `/model` or `/effort` isn't remembered after you leave. `/restart` and `/new` keep it.
- `/resume` lists the 100 most recent conversations at most. Use `--resume ID` for an older one.
