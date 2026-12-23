# Callosum desktop

A native macOS app (SwiftUI, macOS 27, built with the macOS 27 SDK) for the local `callosum` command. Pick a project and one of its checkouts, review what changed there, trace a changed file to the run and conversation responsible, read the conversation, send an explicit follow-up, or start a new conversation, each running in exactly that checkout. See [the spec](../../docs/specs/0022-ade.md).

The app is a client of the command. It loads saved conversations, runs and file changes through the versioned JSON interface in `callosum read`. It also runs `callosum-review` and `git worktree list`. It never opens the database.

## Start a work day

Building the app needs Rust (rustup): assistant avatars use the [bot-mascot](https://github.com/orbiq-one/bot-mascot) renderer, which `scripts/build-bot-mascot.sh` (`mise run desktop:mascot`) fetches at a pinned revision into `apps/desktop/.vendor` and builds once. The dev tasks and the packaging script run it for you.

For development, run `mise run dev` from the repository root, or `mise run dev:axon` to use the endpoint and token from `~/.axon/connection.json` (requires Fish and jq). It builds both Go helpers in `apps/desktop/.build/dev`, sets `CALLOSUM_BIN` and `CALLOSUM_REVIEW_BIN` for this launch and uses the incremental Swift debug build. Leave the paths in Settings blank to use these helpers. For Xcode, run `mise run desktop:helpers` after Go changes and set the two absolute helper paths in the Run scheme’s environment variables.

To install a release build, quit Callosum, then run `mise run desktop:install` or `./scripts/install-desktop.sh` from the repository root. Open `/Applications/Callosum.app` afterward. For a user-only installation, create `~/Applications` first and run `mise run desktop:install "$HOME/Applications"`. Neither command requires Fish. The installer verifies the staged copy and swaps it with an existing verified local build. It refuses to overwrite a symlink or an unrecognized app. Repeat after pulling updates.

To launch a packaged release without installing, use Fish:

```fish
fish scripts/desktop.fish
```

The launcher rebuilds the app before every launch and stops if the selected Xcode has no macOS 27 SDK or the build fails. To build without launching, run `scripts/build-desktop.sh`. The bundle is `apps/desktop/.build/Callosum.app`; it contains both command helpers. The launcher inherits your environment. To explicitly use an existing local Axon connection instead, run `fish scripts/desktop.fish --axon`. Do not paste credentials into commands or issue reports. The launcher does not start a host.

Open Settings (Cmd-,) to check provider readiness for the open project agent chat or selected checkout. The agent chat uses its own checkout even if no project is selected. Readiness is an offline configuration check, not a connection test. You can inspect saved work and edit drafts offline.

Fresh Soma usage appears above Settings in the main sidebar, even before you choose a project. It uses your local configuration unless the selected checkout has a detected host, in which case it uses that host’s configuration. If Soma has no fresh limits, there’s no usage row. A connection made in the app or with `callosum soma connect` is limited to inference and cannot read usage, so it shows none.

**Avatars:** Ask in the assistant’s main chat: “Draw yourself a cloud-shaped avatar with widely spaced eyes and a fluffy violet finish.” The assistant can draw its own outline or use a built-in shape. You can also paste a [Bot Mascot v2 definition](../../testdata/avatar/bear.json) into the main chat and ask for it unchanged in an `avatar` block. The preview uses its palette, features and mouth. The app supplies materials and movement. Switch between **Preview** and **Code**. **Apply** saves that look for the assistant across clients. **Request Changes** focuses the composer without sending a message. Ignore a proposal to keep the current look. See [avatar proposals](../../docs/specs/0061-avatar-proposals.md) and [custom mascots](../../docs/specs/0062-custom-mascots.md).

**Assistants:** In **Settings**, select a name under **Assistants** or choose **New Assistant**. The gear in an assistant chat opens that assistant directly. Choose **Remove Assistant…** and confirm to remove a name from the list without deleting saved history. The name stays reserved. End outstanding responsibilities and remove project memberships before archiving. The page lets you create assistants, set a desktop default for their chat model, assign projects the assistant can start work in from its chat, add memory, and manage checkout-scoped responsibilities. Assistant chats always use the saved preference; their composers have no model picker. Opening the page starts no work.

**Skills:** Type `/skill` at the start of the composer. After a space, type part of a name to filter. Use ↑/↓ and Return, or click a skill, to fill in its name without sending. Escape closes the list and keeps the draft. Add your message, then press Return or click Send. You can also type `/skill NAME MESSAGE` directly. This loads one skill for that send only; the conversation stores only your message. Main assistant chats list user skills only; project assistant and coding chats also list the skills in their own checkout. Your copy wins a name collision. An unavailable skill refuses the send and leaves the draft. Skills do not apply to steering. Use a matching Callosum helper and, for hosted coding, a matching host. See [desktop skill invocation](../../docs/specs/0066-desktop-skill-invocation.md).

**Local vs hosted:** Local runs are children of the app; closing it stops following them and they do not have the host's independent lifetime. To use hosted work, install the checkout’s host in [Background Services](#background-services), or start `callosum host serve` separately in the checkout, then refresh or check **Host Status** in the checkout menu. The app never installs or starts a host on its own. Hosted runs belong to that host and can continue when the app quits; reconnect by selecting the checkout again. See [Hosted work](#hosted-work).

### Troubleshooting

- If the launcher cannot find the app, build it first from the repository root. If `--axon` fails, check that your local connection is available without printing its contents; plain launch does not read it.
- If Settings reports missing configuration, supply it in the launch environment or supported configuration before starting the app again. A configured status alone cannot diagnose network or provider failures.
- If a helper is missing or an unexpected helper is selected, check its resolved path in Settings and any explicit override. Explicit settings take priority over bundled helpers. Review needs `callosum-review`; other views can still work without it.
- If a host is not detected, confirm it was started in the selected checkout and refresh. A host in another checkout does not serve this one.

### Manual acceptance checklist

Perform these in a suitable real macOS environment on an integrated build; these are checks to perform, not results from automated tests. Use a disposable checkout for agent work, check the checkout and model before sending, and keep credentials and sensitive prompts out of notes.

- [ ] Build and launch from Fish; select the intended project and checkout. Check Settings, offline readiness and helper paths, including a missing helper, without exposing credentials.
- [ ] Review staged and unstaged changes in that checkout, trace a file to its run and conversation, and continue there. Inspect multiline transcripts, dark mode and keyboard navigation on screen (#19).
- [ ] Use Cmd-N and Cmd-L, switch conversations and check that drafts remain in the right composers. Check that Return sends once, Shift-Return adds a line, and Stop cancels.
- [ ] With an explicitly started host, check the Hosted label, start work, quit and reopen the app, then reconnect and inspect the run. Also check the Local path separately.
- [ ] Over a real work day on the same revision, record edit-test-retest, long checks, steering, resumption and cancellation; note startup, idle usage, context costs and any fallback to Axon (#9). Report observations and failures without secrets.

## Build, test, run

```sh
cd apps/desktop
swift build
swift test
swift run CallosumDesktop
```

No third-party packages, so all three work offline. `CallosumKit` is the UI-free library: process launching, binary lookup and command output decoding. `CallosumDesktopUI` holds the app model and views. `CallosumDesktop` is the executable.

## Finding the binaries

Each of `callosum` and `callosum-review` can be set explicitly in Settings (Cmd-,) or via `CALLOSUM_BIN` or `CALLOSUM_REVIEW_BIN`. Settings takes priority over the environment. The packaged app can find its bundled helpers without relying on `PATH`; an app opened from Finder gets a minimal `PATH`. Settings shows which file each lookup found.

Listing and showing conversations and runs needs no credentials. A follow-up does. Under **Settings → General → Soma on This Mac**, enter your Soma server, click **Connect Soma**, open the approval page and approve. New work then uses your Soma account’s default model unless you choose another. A Mac used only with personal hosts needs no connection. The app uses `callosum soma --json`, which keeps the token; quitting the app cancels an open sign-in. Alternatively, set the `SOMA_*` variables in the environment the app starts from. The app passes its own environment to `callosum` unchanged and never reads or shows it. If a variable is missing, `callosum` refuses the follow-up, nothing is recorded, and the app shows the command's message.

## Layout and keyboard

Settings opens in the main window. Use Back (Cmd-[) to return to your workspace. Choose System, Light or Dark for the workspace in Settings (Cmd-,). Open Assistants with Option-Cmd-A and return with Cmd-[.

- **Start page.** Callosum opens without selecting a project. Chat with your assistant, continue one of the five most recent conversations across your projects, start a new one or add a project.
- **Attachments.** Send files and images with a message: use the paperclip, drop them on the chat, or paste them. The model sees PNG, JPEG, GIF and WebP images up to 5 MB, if it supports images; the agent opens other files (up to 20 MB) with its tools. Callosum keeps its own copies in the data directory, so you can move or delete the originals. Click a sent file to preview it.
- **Menu bar.** Click your assistant’s icon in the menu bar to message it and read the reply without opening the window. It is the same chat as in the window; **Open Chat** continues there. A badge counts replies you haven’t seen. Choose which assistant it uses in Settings. While the icon is shown, closing the window keeps Callosum and its local runs going; quit with Cmd-Q. Right-click the icon to open the window, open Settings or quit. In Settings, **Start Without Opening the Window** launches into the menu bar only, and **Show in Menu Bar** removes the icon.
- **Notifications.** When work finishes or fails in a chat you aren’t looking at, macOS notifies you; click the notification to open the chat. Work you stop yourself sends none. macOS asks for permission the first time. Turn this off with **Notify When Work Finishes** in Settings. Not available under `swift run`, which starts no app bundle.
- **Sidebar.** Select a project folder to see its chats, newest first. Use the + beside a folder to start a chat in that project. Click the folder again to collapse or expand it without closing the current chat. Opening a chat selects the checkout it belongs to. Delegated work stays in Activity rather than appearing as a separate chat. A spinner marks each chat and assistant that is working; a collapsed project shows it on its folder. Use the checkout menu in the toolbar to switch or create a checkout, refresh the project or see the host status.
- **Assistant chat.** Pick an active assistant in the main sidebar to open its standalone chat without choosing a project. Reopening the assistant resumes its saved chat, separate from its project chats. Refresh the list to discover changes made by another client. Archived assistants cannot receive messages. The chat shows progress until the reply arrives. Use Stop to interrupt; the chat reloads its saved messages after cancellation or failure. Right-click a reply to copy it. A collapsed status row shows progress while a reply runs; expand it for [live activity](#live-activity). Nothing of it is added to the saved chat.
- **Coding conversation.** Your messages on the right, answers below them, the composer at the bottom. A short status with the elapsed time follows the current reply; expand it for [live activity](#live-activity). Expand **Worked for…** to review earlier updates and activity. **Copy answer** copies just the final Markdown. Older messages without reliable reply boundaries stay intact. The four most recently opened conversations are cached in memory and refreshed on opening. Return sends immediately and Shift-Return inserts a new line; while this conversation's run streams, the button becomes Stop.
- **Inspector** (Option-Cmd-I, or the toolbar button). Review lists the checkout’s changed files, Activity its saved runs, and Inbox its latest responsibility checks. Choosing a file or run opens it in place of the conversation; Back (Cmd-[, or the toolbar arrow) returns to the conversation it was opened from.

Each conversation, and the new-conversation composer, keeps its own draft per checkout while you switch, in memory only. Shortcuts: Cmd-N new conversation, Option-Cmd-Up and Option-Cmd-Down previous and next conversation, Cmd-L focus the composer, Shift-Cmd-R review changes, Shift-Cmd-A activity, Cmd-R refresh, Cmd-O add project.

## Live activity

While a reply runs, click its status row to see the current command, the end of its output, recent file operations, how long each has taken, and the model requests and tokens reported so far. Closing the row or opening another chat does not affect the run. **Stop** stays in the composer, or next to the row for a separate work session.

Commands and output are shown only for work this app started on this Mac. They stay in memory, are never saved with the conversation, and are cut to the latest 8 KiB per stream. Obvious secrets such as passwords, tokens and keys are replaced with `[redacted]`. This is best effort, so check the screen before sharing it. Hosted runs and older `callosum` helpers show operations without commands or output.

After reopening a chat, expand **Worked for…** to see how many times each kind of tool ran, including failed or unconfirmed operations. New desktop actions distinguish app launches, window inspections, clicks, typing and screenshots. Older runs show a combined desktop count because the individual actions were not recorded. No keystrokes or window titles are saved in that summary.

When a reply used the desktop of a paired Computer, expand **Screenshots** below it to see what it captured, also after you reopen the chat. Images are read only then, from this Mac or the host that ran the reply, and this app keeps them in memory only. Ephemeral runs save none.

If a reply fails, its cause appears in the chat. **Outcome unknown** means that contact ended before the operation reported a result; it may have taken effect.

## Choosing a model

Open the model control next to the checkout name under the message field. Opening it queries Soma through the selected checkout’s runtime (the host when connected). Only an endpoint and token are needed. Search locally by model or upstream, then click a model or use the arrow keys and Return. **Refresh Models** repeats discovery. If one upstream fails, you can still choose from the others.

For an assistant chat, open the gear, then **Default Model → Choose Model…** and click **Save Default**. Assistant chats send the saved upstream, model and reasoning effort, even when the launching shell provides only the Soma endpoint and token. Return to the chat to resend a refused draft. **Reset** followed by **Save Default** restores runtime defaults.

Choose a supported reasoning effort, **Inherit** to keep the saved or configured effort, or **Upstream default** to send no override to Soma. If an explicit effort is incompatible, choose again. The runtime verifies explicit efforts before starting. **Done** applies your changes; Escape discards unapplied edits.

**Remember Default** saves the current choice for future new-conversation composers. Drafts in open composers keep their own choices. **Reset** clears this composer's overrides; with no upstream or model specified, a follow-up uses the conversation's saved target and a new conversation uses the runtime's configured target.

The composer shows the selected target before you send. Starting the next turn on another upstream can send earlier conversation context to that upstream, but does not switch the endpoint or credentials. An active run keeps its model. Local starts pass the selected `--upstream`, `--model` and `--effort` flags before the prompt or `resume`. Hosted starts send the same fields through the bridge. **Send Again** for an unconfirmed hosted start resends the original choice with the same request ID.

## Follow-ups

Click Send or press Return in the composer to send directly to the displayed conversation and checkout. The app runs `callosum resume ID "text"` in that checkout. The agent can edit files and run native shell commands without approval prompts. There is no access choice; the checkout is not a sandbox. Stop sends SIGINT, so the command records the cancellation. When the command exits, the app reloads the conversation instead of assuming an outcome.

## New conversations

New Conversation (Cmd-N, or New Chat under your project, also when the checkout has none) opens an empty composer for the selected checkout. The first message runs `callosum -- "text"` there: `--` keeps text such as `resume` or `-v` a prompt. The answer and progress stream as for a follow-up, and Stop works the same way. Once the command exits, the app reloads the checkout's conversations and, if the one the command reported (`conversation=ID run=ID`) is listed and you are still on that composer in that checkout, opens it; text typed meanwhile stays in the composer. If no run was accepted (missing `SOMA_*`, refused, stopped early), nothing was saved and the text goes back into the composer it was sent from, even if you have moved on. Only one follow-up or start runs at a time.

## Hosted work

When `callosum host serve` runs in the selected checkout, messages run there instead of as a child of the app. Check **Host Status** in the toolbar’s checkout menu for the current mode. Refresh also checks. The app starts a host only when you ask for it in [Background Services](#background-services).

The app talks to the host only through `callosum host bridge`: one JSON request on stdin, NDJSON on stdout, one process per operation, run in the checkout. It never interprets the bridge's stderr. Quitting ends the bridge processes that follow runs; ending a bridge never cancels a run.

- **Lifetime.** A hosted run belongs to the host. Closing the window, switching checkouts or quitting the app stops only the app's following; the run continues. Runs in several checkouts proceed at once. When you select a checkout, the app lists its host's active runs and follows them again from where it left off. If the host answers but cannot list them, the toolbar shows **Hosted, runs not listed** with the reason; new work still runs there, and a click lists again.
- **Following.** The answer streams by cursor. After a broken stream or the bridge's `disconnected` the app follows again from the last cursor, up to five times in a row; then it shows **Not following** with Reconnect.
- **Stop and steer.** Stop asks the host to cancel the run; the outcome arrives as the run's end. While the conversation's run is active, the composer's send button steers it without starting another run.
- **Uncertain sends.** If the bridge does not confirm a start or steering message (it reports `uncertain`, times out or exits without a reply), the app shows it as unconfirmed and does not resend it. **Send Again** resends it with the same request ID, so the host never runs it twice.
- **Refusals.** A refused start returns the text to its composer. `conversation_busy` means the conversation has an active run: the app finds it, and the composer steers it. If the host has gone, the next message runs locally, on the next explicit send; nothing falls back on its own.

## Connections

**Settings → Connections** maps this Mac, itself both a runtime and a computer, with the other runtimes it uses on the left (personal hosts, and the selected checkout's host once it is installed or running) and the other Computers its agents can use on the right. Select one to change its settings below the map. **Pair a Host…** and **Add a Computer…** are on the map too. Opening the page only reads.

A dashed line leads to something that isn't connected. A moving dot is work the app is following; open an assistant's chat once after launch to follow it. Computers paired with a personal host are not shown. See [the spec](../../docs/specs/0079-topology.md).

## Background services

Select **This Mac** in **Settings → Connections** to keep work running without the app. Everything here is opt-in: opening the page only reads. Changing a service or revoking a computer asks first and says what it affects. Installed services run as your user and start when you log in.

- **Checkout Host** runs `callosum host serve` for the selected checkout only. It uses a private socket and opens no network port. The path on the page is the checkout that will be changed. Once the host answers, new messages in that checkout run in it. It doesn’t see `SOMA_*` variables the app was started with; connect Soma in **Settings → General** first.
- **Computer Hub** lets agents on this Mac use other computers. Enter one of this Mac’s IP addresses and a port, for example `192.168.1.10:7777`. Installing or starting it opens that port. `0.0.0.0` and `[::]` are refused because computers can’t be invited to them. There is one hub per user, with its pairings in `computers` of `CALLOSUM_HOME`. To change the address, uninstall it and install it again; pairings are kept.
- **Computers** the hub reports as paired appear on the map. Click **Add a Computer…** and **Create Invitation**, which makes a single-use invitation, valid for ten minutes. Copy it and paste it into **Connect This Mac** on the other Mac, or into `callosum computer setup` in a terminal there. Select a computer and **Revoke…** to end its access. See [the Computer guide](../../docs/computers.md).
- **Connect This Mac** shares this Mac with a hub on another computer. See [below](#connect-this-mac). Once a connector is installed, you can also start, stop, restart or uninstall it here.

**Process** is what the operating system reports. **Connection** is whether the host or hub answers. A running process may not answer yet, and a host or hub started in a terminal answers without being installed. Stop that one before installing. For a connector, the app can show only the process.

**Stop**, **Restart** and **Uninstall** interrupt work in that host, or on the computers connected through that hub or connector. After **Stop**, a service stays installed and can start again when you log in. **Uninstall** keeps pairings, history and files. A change you confirmed continues if you leave the page. If its command fails or times out, the page reads the status again and shows both.

The app keeps an invitation in memory only and never displays it. It is forgotten when you choose **Done**, leave the page, change the hub or after ten minutes. Forgetting it does not cancel it on the hub. The copy is limited to this Mac’s clipboard and marked for clipboard managers to skip, but stays there until you copy something else.

The app uses `callosum runtime ACTION` in the checkout to manage its host, `callosum computer ACTION` for the connector, and `callosum computer hub ACTION` for the hub. The app bundle keeps the old `callosum-computer` path as a link for already installed services.

### Connect This Mac

1. Get an invitation from the hub’s owner. It works once, for ten minutes.
2. On the Mac you want to share, open **Settings → Connections → Connect This Mac** and paste it.
3. Click **Connect This Mac…**, read what access it gives, and confirm once.

Agents of the hub’s runtime can then run commands, transfer files and use the desktop as your user, also outside the workspace folder. Connect only runtimes you trust with everything your account can access. A new connector uses `~/Work`. To add another hub, paste its invitation and click **Connect to Another Hub…**; existing pairings and workspaces are kept.

The app passes the invitation to `callosum computer setup --stdin` on stdin, never as an argument. The field hides it, the app keeps it in memory only, and messages from the command are shown without it. After a failure it stays in the field so you can try again. If the message says a hub may already have accepted it, check that hub’s list of computers first.

macOS decides separately about Local Network, Accessibility and Screen Recording. If the connector runs but the hub doesn’t list this Mac as connected, open **System Settings → Privacy & Security → Local Network** on the shared Mac and allow **Callosum** or **callosum-computer**, whichever is listed. A connection test in Terminal doesn’t show whether the connector has access, because [macOS always allows commands run from Terminal](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy).

This is not the same as pairing with a [Personal Host](#personal-hosts), which lets you chat with assistants on another computer and gives them no access to this Mac.

## Personal hosts

Pair this Mac with an assistant host that runs on another computer: open **Settings → Connections**, click **Pair a Host…**, paste the single-use invitation and click **Pair This Mac**. The app runs `callosum device redeem` with the invitation on stdin and keeps the returned credential in your Keychain. Give the host a name while pairing, or later by selecting it under **Settings → Connections**. The app then shows the name instead of the address; hosts that share a name show both. Names stay on this Mac, and the address still identifies the host. Removing a host forgets its name.

Its assistants appear in the main sidebar below this Mac’s, with the host beside the name. Each chat stays with the host that owns it, even if names or IDs match. The app uses `callosum host assistant --credential-file -` with the credential on stdin, never as an argument.

- **Lifetime.** A reply belongs to the host. Quitting or losing the connection does not stop it. The app reads the chat until the host reports the result; after a restart, open the chat to see it.
- **Stop** asks that host to stop that assistant’s reply. If the request fails, the reply is shown as still running.
- **Unconfirmed messages** return to the composer unless the host’s chat already contains them. Sending the same text again repeats its request ID, so the host runs it at most once. This does not survive quitting the app.
- **Unreachable hosts** keep the assistants already listed in this session. Nothing runs on this Mac instead.
- **Remove…** deletes the credential from this Mac only. Run `callosum host revoke NAME` on the host to end its access. If pairing fails partway, check `callosum host list` there; if this Mac is listed, revoke it and invite it under another name.

**Unsigned Mac:** after pairing, go to **Settings → Connections**, select the host and expand **Approve in a signed-in Soma browser**. Enter the trusted HTTPS base and expected account, then **Request Sign-In Code**. Check the code, account and target in the browser. This uses ordinary inference-only device login; the browser may reuse its session but must approve each runtime. The host still receives a bearer token. No approval key is stored on the Mac.

**Use my Soma account (signed Macs only, pending hardware verification).** For Railway, configure Soma with `SOMA_PUBLIC_ORIGIN=https://soma.example` (no path) and one replica. Select **Use a TLS-terminating proxy**, enter that origin and add `--soma-request-signing` on the host. This requires a Soma build with request-signature support. Otherwise use direct TLS as below. In Settings → General → Soma approvals, enter the trusted direct HTTPS address and browser address separately. Choose **Enable approvals**, authenticate locally and confirm the account, device and key in Soma. This gives the Mac approval rights, not inference access. Ordinary sign-in does not grant these rights.

On the target Mac, launch the signed bundled `callosum host serve` with `--listen HOST:PORT --soma-issuer https://soma.example:8443 --soma-account USER`. Use the same trusted direct address and exact Soma account. Transfer a fresh invitation privately. After pairing, choose **Use my Soma account**, check the account and host fingerprint, then authenticate on the Mac. Skip leaves the host paired without model access. If the option is unavailable, use **Connect Soma** instead. Revoke a host or authority independently in Soma’s Connected Apps. If a response is lost, check there before trying again.

For a protected build, set `CALLOSUM_SIGN_IDENTITY`, `CALLOSUM_TEAM_ID` and `CALLOSUM_PROVISIONING_PROFILE` together when running `scripts/build-desktop.sh`. The Developer ID profile must authorize `TEAM_ID.CallosumDesktop` and both `.soma-authority` and `.soma-runtime` keychain groups. The default ad hoc build cannot approve devices. Verify hardware key isolation and consent on a signed build before rollout; see [task 4](../../docs/plans/2026-12-23-soma-enrollment.md).

**Connect Soma.** Select the host in **Settings → Connections**, enter your Soma server and click **Connect Soma**. Click **Open Approval Page**, sign in, check the code and approve; older Soma versions ask you to type it. The app follows the sign-in until it is approved, denied or expired; **Cancel** ends it. The host then uses your Soma account’s default model; choose another for this host, or **Use Account Default** to return. **Disconnect…** revokes only this host’s access and **Manage in Soma** opens your account settings. The app suggests the server you used last. The host performs the sign-in and keeps the token: the app never receives it. You can close the app while the host waits. If Soma revokes the connection, the host’s entry says so; click **Reconnect Soma**. This Mac stays paired. A host its operator configured by hand shows **Configured on the host** and keeps working until you connect it. The app uses `callosum host soma --credential-file -`.

**Attachments.** Choose, paste or drop files as in a chat on this Mac. The command uploads them, and the host keeps its own copies. If a message is refused or unconfirmed, its files return to the composer with it. The app fetches a saved image when its tile appears and any other file when you click it (`callosum host assistant … attachment ID RUN_ID INDEX`). It never uses the host’s file paths. Fetched copies stay in a private temporary folder until you quit or remove the host. Both this Mac’s command and the host must support attachments; otherwise the message is refused, not sent without its files.

In a paired chat, `/skill` uses the host’s skills and the model picker lists that host’s models. Applying an avatar updates the host’s assistant. Open a project result to read its transcript from the host, not to open a matching local path. In **Settings → General**, select the hosted assistant for the menu bar by name and address. Removing its host leaves that selection unavailable rather than sending messages to another assistant.

## Assistants

Paired assistants appear with their host address. Use **New Assistant → Create on** to choose this Mac or a paired host. Select an existing hosted assistant to change its profile and skills, append memories, assign projects and integrations, assign or end responsibilities, or archive it. Projects and responsibilities belong to that host; opening Settings never runs them. **Integrations** sends a private copy of the selected definition to the host, so only add definitions you trust to run there. If a change loses its reply, refresh before retrying to avoid duplicate memories or assignments.

The hosted default model is shared across that runtime’s assistants. Override it for a message from the chat. The checkout-specific **Trigger** and **Open Conversation** actions below are local only. Project results linked from a hosted chat open read-only.

Settings lists the persistent assistants of the data directory ([spec 0021](../../docs/specs/0021-assistants.md)). It lists them (`callosum read assistants`; an empty list is normal, no assistant is required), creates one by name (`callosum assistant create -- NAME`), and shows one assistant's `MEMORY.md` ([spec 0070](../../docs/specs/0070-assistant-files.md)), its responsibilities with their directory and state, and each trigger with its run and outcome (`callosum read assistant NAME`). Assign gives the selected assistant a responsibility in the selected checkout (`callosum assistant assign -- NAME "objective"`) and starts nothing. Trigger is offered only for an active responsibility assigned in the selected checkout; it opens a confirmation sheet, naming the checkout and stating that an agent with file editing and native shell runs without approval prompts, and only Run Check runs `callosum assistant trigger RESPONSIBILITY_ID` there. Progress and Stop work as for a follow-up, and the record is reloaded when the command exits. Opening the panel only reads. The command decides what is valid; the app shows its message. Remember appends to `MEMORY.md`; **Open MEMORY.md** edits it. A profile save is refused, keeping the draft, when `SOUL.md` changed since it was loaded.

Edit **Profile** to set instructions for future standalone and project chat turns and select user skills. **Save Profile** replaces both fields without starting work. If a saved skill is no longer available, deselect it before saving. Use **Revert** to discard unsaved changes.

**Open Conversation** on accepted work reads the exact saved conversation and checks that it contains the recorded run. It opens in the responsibility’s checkout, switching to it if listed in the current project. Otherwise select that checkout first. Unaccepted work, missing links and unavailable conversations are shown as such. Opening a result never starts a run or sends a message, and each composer keeps its draft.

## Inbox

Open **Inbox** in the inspector (Shift-Cmd-I) to see the latest recorded trigger of each responsibility across assistants in the selected checkout. The conversation and its composer stay in place. The inbox uses `callosum read inbox` ([spec 0039](../../docs/specs/0039-ade-inbox.md)); it keeps the command’s order, shows when each check triggered and its recorded outcome, and shows when no run was accepted.

**Open Conversation** verifies the exact saved conversation and run before opening them in this checkout. If the link is missing or the conversation cannot be read, the current conversation and drafts are left alone. Switching checkouts discards pending inbox reads. Refresh Inbox (or Cmd-R while the inbox is shown) reads the latest records on demand. The inbox does not poll, track unread items, or start work.

For a completed check, **Show Decision Brief** reads the decision for that exact run and conversation (`callosum read decision RUN_ID`). If the saved answer contains no brief, the row says so; you can still open the conversation. **Hide Decision Brief**, refreshing, leaving the inbox or switching checkouts dismisses the brief and cancels any pending read. Reading the brief does not change the open conversation or its draft, call a model, or act on the recommendation.

## New checkouts

New Checkout (in the sidebar, below the selected project's checkouts) runs `callosum workspace create` in the selected checkout. It adds a clean, detached Git worktree of that checkout's commit in `workspaces/` of `CALLOSUM_HOME`. Your checkout's files, index and branches do not change, and it works while an agent is busy there. The app then lists the new checkout with the others, selects it and opens a new conversation, so a second assignment can run in parallel. Review shows only that checkout's changes. Select the other checkout to go back. A refusal (for example, a directory outside a Git repository) shows the command's message. Nothing in the app removes a checkout: run `git worktree remove PATH` when you no longer need it. See [spec 0035](../../docs/specs/0035-parallel-checkouts.md). Each checkout has its own host: a new checkout runs locally until `callosum host serve` runs in it.

## Privacy

The app stores only the chosen project directories, binary paths and any remembered upstream, model and effort, plus the credentials of paired personal hosts in your Keychain. It logs no prompts, answers, diffs or environment. Run IDs, drafts and conversation titles stay in memory for the session. Invitations for computers stay in memory until you leave their page.

## End-to-end check

`python3 scripts/desktop-e2e.py CALLOSUM CALLOSUM_REVIEW` (from the repository root, with built binaries) saves a real conversation in a temporary Git worktree through a loopback provider, then runs the `EndToEndTests` suite, which drives the app model headlessly: checkouts, conversation, review, changed file to run and back to the conversation with its draft, a follow-up, a new conversation started in the empty main checkout, and a second assignment in a checkout created from the main one. It then runs `AssistantEndToEndTests`, which creates an assistant, assigns it in the worktree, triggers it there after confirmation, and opens the saved result from a fresh app model. Plain `swift test` skips both suites. No window opens.

`python3 scripts/desktop-hosted-e2e.py CALLOSUM` serves a real durable host in a temporary checkout with a loopback provider whose requests wait for the test, then runs the `HostedEndToEndTests` suite: a hosted start, stopping to follow as on quit, a resent start reported as a duplicate, a new session that finds and follows the run, a continued conversation, and an explicit stop. It checks that the provider saw exactly one request per run.

`python3 scripts/desktop-parallel-e2e.py CALLOSUM` runs the `ParallelHostedEndToEndTests` suite: the app creates two checkouts, a host serves each, a conversation starts in each host and both wait in the provider at once, and after the app stops following a new session finds and follows each run in its own checkout.

## Known limits

- Follow-up progress (run ID, state, notices) is read from the command's stderr lines while it streams. Saved work is read as typed JSON.

- Activity lists the checkout's saved runs across all its conversations, newest first, up to 200, read from the command's history. A run still working is marked live, and one with no recorded outcome is shown as unfinished, not as failed. You can still enter a run ID.
- Conversation titles come only from conversations opened this session: `read conversations` has no title.
- `callosum-review` is delivered separately (`cmd/callosum-review`). Without it, Review explains what is missing and the rest of the app still works.
- Hosted work needs a `callosum` with `host bridge`. An older command refuses it and the app works locally. A host started after a checkout was selected is noticed on Refresh or a click on the label.
- Activity lists a hosted run once it ends; while it runs it shows in its conversation.
- One window. It cannot follow a local run started elsewhere, edit files, or remove worktrees. New Checkout always uses the selected checkout's commit. The composer can choose a model target and effort and invoke a skill, but cannot set run limits.
