# Run Callosum without an open terminal

The three services do different jobs. Install only the ones you need. **Nothing is installed by pairing, starting the app or opening Settings.**

| On this machine | Service | What keeps running |
| --- | --- | --- |
| MacBook or Linux runtime machine | Computer hub | The listener for paired Computers. No model or chat work. |
| Paired Computer, e.g. a Tart guest | Connector | Outbound connections to one or more hubs. No model credentials. |
| Local development machine | Checkout host | Conversations started through the private host of one checkout. No network listener. |

Linux [managed personal runtimes](managed-hosting.md) already have system services. Do not install a second checkout host to supervise them.

## Move an existing Computer connection into the background

Use the **same state paths and listener address** you used for [pairing](computers.md). Don't pair again. First let active work finish and stop the corresponding foreground processes with Ctrl-C. A new process cannot adopt an in-flight operation; a disconnected action may already have happened. Do not delete the lock files or keys.

Use a stable executable path. The current Mac app includes both helpers in `/Applications/Callosum.app/Contents/MacOS`. Alternatively, `mise run computer:install` or `./scripts/install-cli.sh --computer` puts the Computer CLI in `~/.local/bin`, without starting a service. Add that directory to PATH or use the full path. In a VM without Go, copy the matching Mac `callosum-computer` executable to `~/.local/bin` and make it executable. Don't register a service from Downloads or a temporary build path.

### On the MacBook

In **Settings → Background Services**, install the Computer hub with the same LAN address as before. Or use the CLI, substituting your MacBook's address (not the VM's):

```sh
callosum-computer runtime install --state "$HOME/.callosum/computers" --listen 192.168.1.10:7777
callosum-computer runtime status
```

For a custom `CALLOSUM_HOME`, use its `computers` subdirectory. The address must be a specific IP and a nonzero port. Keep it stable; the guest stores that endpoint. Don't forward it publicly.

### On the Computer

From the guest's logged-in account, make sure Cua Driver is on PATH before installing. For the one MacBook pairing:

```sh
callosum-computer computer install --state "$HOME/.callosum/from-mac" --workspace "work=$HOME/Work"
callosum-computer computer status
```

For two pairings, stop the connector first, then use a **single** `computer install` with both `--state` arguments as in [the pairing guide](computers.md#3-pair-twice-connect-once). Each directory must already be paired. Use absolute state paths. All named runtimes share the same OS account and can run native commands outside the named workspace. This is not a sandbox. The old file-only `computer serve` is not converted automatically.

The connector runs independently of the terminal. It reconnects when the network returns, and stops trying a revoked identity. Desktop interaction still needs a logged-in, unlocked GUI session and Cua Driver running with its own OS permissions. The connector does not install, grant permissions to, or supervise Cua Driver. Check `cua-driver autostart status` for the driver's platform-specific instructions. A VM reboot still requires signing in.

Back on the MacBook, confirm actual connectivity rather than relying on a process state:

```sh
callosum-computer runtime computers --state "$HOME/.callosum/computers"
```

Look for `connected: true` and the capabilities you need. The hub and connector have separate `status`, `start`, `stop`, `restart` and `uninstall` commands. For example, `callosum-computer computer uninstall` on the guest removes its startup entry, not its pairings.

## Keep a checkout running after quitting the Mac app

Select the checkout, open **Settings → Background Services**, and install its checkout host. Or run the following in the checkout, using the `callosum` binary from the same release:

```sh
callosum runtime install
callosum runtime status
```

Refresh the checkout's host status and confirm the app is connected **before** sending a message. The existing hosted conversation flow lets the desktop detach and reconnect; quitting doesn't cancel a host-owned run. A host that's offline cannot protect a new standalone run. Existing local runs aren't moved. This does not turn every CLI call, standalone assistant or project agent chat into hosted work. A standalone CLI command still works without any services. Host-owned progress doesn't contain private local command previews.

The host uses the checkout's canonical path and `CALLOSUM_HOME`, not a shell profile. Use `callosum soma connect` for a saved credential. Ensure the tools needed by the checkout are on the service PATH. Each checkout is independent; run `callosum runtime uninstall` from the same checkout **before** moving or deleting it.

## Lifecycle and logs

Install starts the job now and at login. On macOS these are user LaunchAgents, not boot daemons. Linux uses the logged-in user's systemd manager; boot without login requires an administrator to enable lingering for that account. Run user service commands without sudo. For a managed Linux account without a user manager use the [system unit example](managed-hosting.md#computer-hub-at-boot).

Stop is temporary. Uninstall removes startup registration and leaves files, keys and history. Stopping, restarting or uninstalling a checkout host cancels active runs. A restart of a hub invalidates pending pairing invitations. After a binary update, restart services to use the new code. If an install fails, check status before trying again. A running process is not proof of network connectivity, Soma access or a usable GUI.

The JSON `label` identifies the service. On macOS check `~/Library/Logs/Callosum/LABEL.log` and the system's Login Items settings. On Linux use `journalctl --user -u LABEL`. Don't share logs without reviewing them for private details.
