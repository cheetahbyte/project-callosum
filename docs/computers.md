# Connect a Computer to personal runtimes

Use one Computer from both a MacBook runtime and a Linux personal runtime. The example uses a macOS 27 guest in Tart on a Mac mini. The guest **dials out** to each runtime. You need the MacBook and Linux machines’ LAN addresses, not the VM address. There is no SSH service, public port, shared Soma credential or special testing mode.

**Pair only runtimes you trust as the logged-in user.** Any agent on a connected runtime can use the Computer. A workspace sets a starting directory, not a sandbox. Commands can access anything the OS account can, including outside that directory. The same guest user shares files, processes and a screen across pairings. Use a disposable VM without private files, personal logins or host folder mounts. Keep the existing `computer serve` command for legacy file-only use; upgrading alone does not turn it into `computer connect`.

Run `callosum computer --help` for connector and hub commands. When upgrading scripts, replace `callosum-computer setup` with `callosum computer setup`, `callosum-computer computer` with `callosum computer`, and `callosum-computer runtime` with `callosum computer hub`. The separate `callosum runtime` command still manages a checkout host.

## 1. Create a Computer invitation

Start with the runtime you want to use. For two runtimes, repeat this step for each. You need a stable listener address on the **runtime machine**, not the guest. The example uses TCP 7777 on the LAN, separate from the personal host's client port. Use the actual interface IP and let the guest reach it through the firewall. Do not expose it on the public internet.

- **MacBook:** Open **Settings → Connections** in the installed app and click **Add a Computer…**. Install the Computer hub if needed, then name the Computer, for example `mini`, and select **Create Invitation**.
- **Managed Linux runtime:** [Install its hub](managed-hosting.md#computer-hub-at-boot) once, then run `sudo callosum server hub invite ada mini`. Replace `ada` with the managed user.

Transfer each single-use invitation privately. They expire after ten minutes. Do not paste them into shell commands, chat messages or logs. Existing pairings don't need a new invitation to keep working.

### Using a Mac mini for a chat

The mini only needs to be a **Computer**. Pair it to the runtime that will own the chat. The runtime keeps the conversation, model credentials and execution history. Selecting the mini directs workspace tools to its advertised folder, not the folder on your laptop. Put the files you want to work on in that folder first. Pairing does not synchronize files or provide a sandbox.

For example, if the mini is paired to This Mac, choose This Mac as the runtime and the mini’s `work` workspace as the execution target. If you choose a different runtime, it must have its own pairing with the mini. If the mini is offline, reconnect it rather than retrying the command on a different Computer.

## 2. Connect the guest

For desktop interaction, install [Cua Driver](https://cua.ai/docs/cua-driver) **inside the guest** and follow its instructions for Accessibility and Screen Recording. Keep that GUI session logged in and unlocked with Cua Driver running. No Xcode or Soma account is required to run an already-built app.

On the guest itself, open the installed Mac app's **Settings → Connections → Connect This Mac**. Paste the invitation, review which runtime you trust and confirm. To add a second runtime use its own invitation. This connects the guest's files, shell and desktop; **Pair a Host…** instead gives a client access to conversations.

For a guest without the app, put the matching `callosum` executable at a stable path such as `~/.local/bin/callosum` and run it without sudo:

```sh
~/.local/bin/callosum computer setup
```

Paste one invitation per line, press Enter on a blank line and review the access before typing `yes`. A new setup uses `~/Work` as the `work` workspace. To add a hub, use **Connect to Another Hub** or run setup again with only the new invitation. It keeps existing service pairings and workspace paths, but reconfiguring restarts the connector, so let work finish first. If setup reports a pairing succeeded but installation failed, retry the same invitation on this Computer. For a foreground-only setup, see [background services](background-services.md) before changing any paths. The connector runs at login and reconnects after network outages. It finds Cua Driver on PATH at startup. Cua Driver has its own lifecycle and permissions.

**Allow Local Network on the guest Mac.** This is separate from Accessibility and Screen Recording. If the service runs but the hub stays disconnected, see [Local Network troubleshooting](background-services.md#on-macos-running-but-disconnected). A successful connection from Terminal doesn't rule out a denied background connection.

## 3. Check connectivity

On the MacBook, look in **Settings → Connections** for `mini` and its workspaces. On Linux, run `sudo callosum server hub computers ada`. The two hubs assign different IDs. Each should report its own connection and available capabilities. The desktop can be controlled by only one run at a time.

## Send an attached file to the Computer

In a chat whose tools run on `mac-mini · work`, attached files stay with the runtime until the agent copies them. Ask it to copy the attachment to a new path in `work`. Only files attached to that conversation can be copied this way, and an existing destination is never overwritten. If the connection is lost during the copy, check the destination before trying again.

## Return a file to chat

For a chat whose tools run on `mac-mini · work`, ask the agent to create a file inside `work` and attach it. For example:

> Run the macOS example, save a screenshot as `demo.png` in the workspace, and use `attach_file` with `path` set to `demo.png`. Don't open it on the mini.

The runtime retrieves the file from the selected Computer and saves it with the reply. The Mac app reads the saved copy from the runtime, so the mini can disconnect afterward. An existing screenshot on the mini needs a new attachment request; old replies containing paths don't import files automatically. Keep private material out of attachments. The Mac app, owning runtime and Computer connector all need versions that support reply files. Wait for active work before restarting them.

## 4. Try it from chat

Start a **new turn** after the hub is up. Try this first from each runtime:

> Discover my Computers. On mini, run `sw_vers` and `pwd` in work. List the running applications using the desktop tool. Don't fall back to another computer.

To test the working copy from the Mac, build it first with `./scripts/build-mygo-desktop.sh`, then prompt the local project chat:

> Transfer `apps/desktop/.build/Callosum.app` to mini's work workspace as `Callosum-1.app`. Check its signature on mini with `codesign --verify --deep --strict Callosum-1.app`. Launch the transferred app by absolute path, inspect its window and take a screenshot. Report what you observed.

Or, with the [Computer CLI](background-services.md) installed, send any file or directory from the Mac yourself. Replace `COMPUTER_ID` with the Mac hub’s ID:

```sh
callosum computer hub send --state "$HOME/.callosum/computers" \
  --computer COMPUTER_ID --workspace work \
  --source apps/desktop/.build/Callosum.app --destination Callosum-1.app
```

Use a fresh destination for each build. Only the sending runtime needs access to the source. From the hosted assistant ask to inspect the same app on `mini` using the existing path in `work`, not to transfer it again. Quit any other running copy first: macOS may reuse an app with the same bundle ID. Verify the running path before drawing conclusions about the build.

A desktop screenshot is sent to the model and saved by the owning runtime unless the run is ephemeral. To show it in chat, the agent can call `attach_file` with the screenshot’s operation ID in `screenshot` during the same run. Don't capture sensitive windows. Only one run controls the desktop at a time; a conflicting action fails rather than waiting. A lost connection can leave an action's effect unknown. Inspect the result before retrying. The Computer never redirects a failed operation to your MacBook.
