# Callosum desktop

The native desktop client, written in Go with [MyGo](https://github.com/egoist/mygo). It replaced the SwiftUI app; see [the spec](../../docs/specs/0011-clients.md#mygo-desktop-0087) for what it covers so far.

From the repository root:

```sh
mise run dev
go test ./apps/desktop
```

`mise run dev` builds the app and the `callosum` command next to each other. The app uses `CALLOSUM_BIN` if set, then the command beside it, then `PATH`. Connect it to Soma in **Settings → Account**.

With Rust installed, `mise run dev` also builds the pinned [bot-mascot](https://github.com/orbiq-one/bot-mascot) renderer for the animated assistants. Without it they are still drawings.

`mise run desktop:package` builds `apps/desktop/.build/Callosum.app`, with the command and renderer inside. It is signed with `CALLOSUM_DESKTOP_SIGN_IDENTITY`, else an Apple Development certificate, else ad hoc. With an ad hoc signature, macOS asks for the credentials of paired hosts again after every update. `mise run desktop:install` also installs it as `/Applications/Callosum.app`, or updates the one there. Quit and reopen the app afterwards. The installer refuses to replace any other app.

Local runtimes restart automatically when their installed command changes and work finishes. Click **Update pending** in the sidebar to see which runtimes are waiting. **Settings → Connections → Hosts** also shows paired hosts running an older release. Update and restart those on their own machines. Hosts from before this feature report no version and need a one-time restart after their work finishes. See [runtime updates](../../docs/background-services.md#runtime-updates).

The menu bar item opens the chat of the assistant chosen in **Settings → General**. While it is shown, closing the window keeps Callosum running; quit with Cmd-Q or by right-clicking the item.

## Manage assistants

In **Settings → Assistants**, choose **New assistant**, enter a name and select **This Mac** or a paired runtime. The new assistant opens in Settings. For an existing assistant, right-click its sidebar entry and choose **Configure…**. Check the runtime shown under the name.

- **Profile** edits the assistant’s instructions. **Model** there lists models and reasoning levels from the assistant’s runtime. This Mac remembers the choice for the assistant’s main chat, including the menu bar. It applies to the next message. **Default model** clears it.
- **Memory** edits the assistant’s notes. Unsaved text shows a bar with **Save changes** and **Revert**.
- **Projects & tools** switches projects and MCP servers on or off for this assistant at once, and lists its responsibilities. **Manage servers** opens **Settings → MCP servers**, where you [add, test and remove servers](../../docs/cli.md#persistent-assistant-integrations) for the whole runtime.
- Click the avatar to preview and save a preset.
- **More actions (⋯) → Remove assistant…** archives it. The dialog lists projects to unassign and responsibilities to end first; active work must also finish. Archiving preserves history and notes, reserves the name and cannot be undone.

Every assistant can use all skills installed on its runtime, so there is nothing to select.

If the assistant or another client changed the profile or memory while you were editing, copy any draft you want to keep before choosing **⋯ → Discard changes and reload**. Older paired hosts show memory read-only until updated.

## Notifications

Under **Settings → General**, choose whether to hear about completed coding chats and assistant messages independently. The previous notification preference applies to both until you change it. Keep the app running. Clicking a notification opens its conversation, and a chat you are looking at stays quiet.

## Finding work

New unnamed chats get a short sidebar title in the background. The host can make one additional billed request to DeepSeek V4.1 Flash through its Soma account, even if another provider handles the chat. It sends up to 1,000 characters of your first message without attachments or chat history. If Flash is unavailable or the request fails, the original title stays. Hover to see the original title or search for either version with ⌘K. Existing chats keep their titles.

Run `mise run preview:today` for a disposable Today and Feedback demo. Open Mira’s question, choose an audience and send your answer. Press ⇧⌘F to finish the benchmark. In Feedback, select a reported roadblock to jump to the original chat. The model runs from a local script and no email is sent.

**Automations** lets an assistant act on a failed build without a message from you. Choose **New rule**, pick the sources and an active responsibility, and optionally name one branch or job. **Recent events** says what each event started, or why it started nothing. **Open** leads to the saved investigation, and **Show in Automations** leads back. Use a rule’s **⋯** menu to remove it; accepted work continues.

The app opens no port. CI webhooks arrive only while you run `callosum assistant listen-events` in the project folder, and local builds only count when you follow them with `callosum assistant watch-build JOB_ID`. See [event triggers](../../docs/cli.md#investigate-build-failures) for signing and setup.

Try it with `mise run preview:events`, a disposable project with a scripted assistant. The **Demo** bar at the bottom sends a signed webhook to a real local listener, repeats it, or runs a local check that really fails. **Reopen app** starts the interface again from the saved data. Everything is deleted when you quit.

**Today** opens decisions, active runs and the last seven days of outcomes. Select a question to answer it in the original chat. **Feedback** lists roadblocks reported by agents. Select a report to see the originating turn, or use its filter icon to see just that workspace.

Click a project name for its sessions and workspaces, or click the folder icon to expand its chats in the sidebar. Select a workspace to see its sessions. Starting a new draft there doesn’t require an assistant.

The gear beside **Workspaces** opens automatic cleanup settings. The default setup keeps local branches and doesn’t contact GitHub. Use a workspace’s **⋯** menu to exclude it from automatic cleanup or allow it again. Expand **Archived workspaces** and choose **Restore workspace** to bring a checkout back. Restored workspaces stay excluded until you allow cleanup again.

For custom grace periods, local branch deletion and GitHub squash checks, see [automatic workspace cleanup](../../docs/cli.md#automatic-workspace-cleanup). Try the controls in a disposable project with `mise run preview:workspaces`.

Press ⌘K to search chats, assistants, actions, and local Git project filenames. Use the arrow keys and Return, or Escape to return to the draft. File results reveal the file in Finder without opening or attaching it. The list excludes ignored untracked files, and very large projects may show partial results.

In a local project chat, type `/` or use **+**. A draft such as `/skill:review check the checkout` applies the skill to that message only. Use ⇧Return for a new line. Toggle code review with ⇧⌘R and the sidebar with ⌘B. ⌘O adds a project folder. The filter button beside search switches the sidebar to activity: chats that work or wait for your answer first, then the others by date.

## Where a new chat works

The first control above a new message says which runtime the chat lives on and, after an arrow, the Computer its tools are limited to. Click it, or choose **Choose where this chat works** in ⌘K, and use the arrow keys and Return.

- **Chat lives on** is this Mac or a paired host from **Settings → Hosts**. A paired host works in its own folder, shown beside the control. Nothing is copied from this Mac.
- **Tools run on** is **Automatic** as before, only the runtime itself, or one workspace of a Computer paired with that runtime. A Computer needs no runtime of its own. A workspace is not a sandbox.

The choice applies to that chat. Set defaults for all chats and for single projects in **Settings → New chats**. A chat keeps its place once it started, even if a default changes. If a place is unavailable, the message is refused and stays in the composer. Attachments, side chats and queued messages need a chat that lives on this Mac; a chat on this Mac can also copy attachments to a pinned Computer. Skills are not available on a paired host.

Click **Recents** to collapse or expand the list. Search shows matching chats even when Recents is collapsed. To start a chat outside a project, choose **No project** above the message or find **New chat outside a project** in ⌘K. These chats work in `~/.callosum/chats` and cannot use the skills of a project.

Press ⌘J for a terminal in the folder of the chat. Each chat has its own tabs for terminals and changes. A terminal keeps running while you look at something else and ends with its tab or the app.

## While a reply is running

When a coding session reports a blocker, the assistant can request a fix and verification in that same session. Its update and the linked work appear in the main chat without another message from you. The assistant should ask when it needs a decision, access or approval. Automatic follow-ups stop after three attempts, an unchanged result or cancellation.

In an ordinary local project chat, Return steers the current reply. Queueing isn't available in assistant, project-agent or side chats. **⌥Return** queues plain text for the next turn. You can edit or discard it above the composer. If a turn fails, stops or is interrupted, the queue waits for **Send now**. Without a live reply or queued work, ⌥Return sends normally. ⇧Return inserts a new line.

Type **`/side`** to open a Side chat tab on the right, or **`/side Why did you choose SQLite?`** to ask immediately. The tab has its own composer. Follow-ups see the original snapshot and the side conversation, not later progress in the main chat. Side chats have no tools.

## Files in replies

Ask the agent to attach the result, not just print its path. Click a PNG, JPEG or GIF to enlarge it, or click a file tile to preview it with Quick Look. Copy and Save As use the saved copy from the runtime that owns the conversation. Copied documents use temporary files, so paste them before quitting. Use Save As for a permanent copy.

Try `mise run preview:files` for a disposable chat with a PNG, PDF and CSV. For a screenshot made on another Computer, see [Return a file to chat](../../docs/computers.md#return-a-file-to-chat).

## Message attachments

Drop files anywhere in the composer, click the paperclip, or paste files or a copied image. You can also drop files on the Callosum menu bar icon to open the selected assistant’s draft. Nothing is sent until you send the message. Add some text, and remove unwanted files with the × button.

A message takes up to 10 files, 20 MB each. Supported images up to 5 MB are sent as images; videos and other documents are sent as files. To send attachments while a reply is running, wait for the reply to finish or stop it first.

## Releases

A release is signed with the Developer ID and notarized, and later releases reach it through its own updater. A copy from `desktop:install` has no updater: install the disk image of a release once to switch.

To set up a Mac for releasing, double-click `scripts/setup-desktop-release.command` or run `mise run desktop:release:setup`. It opens the pages you need, keeps the keys in the Keychain, checks them, and offers to publish the version in `mygo.json`. Running it again skips what works. It needs the first two of these and sets up the others:

- The Developer ID certificate in the Keychain, and Rust and Xcode as above.
- The update key in `~/Library/Application Support/mygo/update-keys/mygo-update.key`. Thesio uses the same one. Keep a copy elsewhere: installed apps accept only updates signed with it.
- The notary login: `xcrun notarytool store-credentials notary --key AuthKey_KEYID.p8 --key-id KEYID --issuer ISSUER`.
- The address `downloads.orbiq.one`, connected to the R2 bucket `downloads`.
- The upload key: an R2 API token for **Object Read & Write** on the bucket `downloads` only. Keep it in the Keychain with `security add-generic-password -s callosum-release-r2 -a ACCESS_KEY_ID -w`, which asks for the secret access key.

For each release, raise `version` in `mygo.json`, describe it under the same version in `CHANGELOG.md`, and commit. Then:

```sh
mise run desktop:release -- -skip-notarize   # a trial build, nothing is uploaded
mise run desktop:release -- --publish        # build, notarize and publish
```

Publishing asks for the version first, because it offers the update to every installed copy at once. A published version cannot be replaced; publish a higher one instead. Releases are in the R2 bucket `downloads` under `callosum/`, served from `https://downloads.orbiq.one/callosum`. New users install the disk image from there, `callosum-X.Y.Z-arm64.dmg`. The build is in `apps/desktop/.build/darwin-arm64`.

## Settings file

Settings are in `desktop.json` in your user configuration directory (`~/Library/Application Support/Callosum` on macOS). Set `CALLOSUM_DESKTOP_CONFIG` to use another file.

| Shortcut | Action |
| --- | --- |
| Cmd-N | New chat |
| Cmd-Comma | Settings |
| Cmd-B | Show or hide the sidebar |
| Cmd-R | Refresh chats |
| Shift-Cmd-R | Show or hide Code Review |
| Return, Shift-Return | Send, add a line |
