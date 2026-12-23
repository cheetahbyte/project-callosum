# Connect a Computer to personal runtimes

Use one Computer from both a MacBook runtime and a Linux personal runtime. The example uses a macOS 27 guest in Tart on a Mac mini. The guest **dials out** to each runtime. You need the MacBook and Linux machines’ LAN addresses, not the VM address. There is no SSH service, public port, shared Soma credential or special testing mode.

**Pair only runtimes you trust as the logged-in user.** Any agent on a connected runtime can use the Computer. A workspace sets a starting directory, not a sandbox. Commands can access anything the OS account can, including outside that directory. The same guest user shares files, processes and a screen across pairings. Use a disposable VM without private files, personal logins or host folder mounts. Keep the existing `computer serve` command for legacy file-only use; upgrading alone does not turn it into `computer connect`.

## 1. Prepare the executables

Use a matching checkout and Go 1.27 or newer on the MacBook and Linux server. From each repository root:

```sh
go build -o ./callosum-computer ./cmd/callosum-computer
```

On the MacBook install the updated desktop app with `mise run desktop:install`. On Linux update the managed service following the [hosting guide](managed-hosting.md). The steps below run the Computer hub in the foreground. Once connected, use [background services](background-services.md) to start the same hub and connector at login without re-pairing. The VM only needs the `callosum-computer` executable (copy the Mac build to the guest with the same architecture, or build it there). It needs no model configuration or Xcode for running an already-built app.

For desktop interaction, install [Cua Driver](https://cua.ai/docs/cua-driver) **inside the guest**. In the logged-in guest GUI session run `cua-driver permissions grant`, approve Accessibility and Screen Recording yourself, and check `cua-driver doctor`. Keep the desktop logged in and unlocked. Start Cua Driver in that session (`cua-driver serve` in a separate terminal if not already running). `computer connect` detects `cua-driver` on PATH when started. If not installed, file and shell operations still work. Restart the connector after installing it.

## 2. Start a hub beside each runtime

Use the runtime's actual data directory: Callosum looks for `computers/control.sock` inside it. Give the VM a route to each listener; allow TCP 7777 from the guest on each computer's LAN firewall. Use stable addresses. The examples below use example LAN addresses; substitute your own. Keep the hubs running in separate terminals.

MacBook (assuming the default data directory):

```sh
./callosum-computer runtime serve --state "$HOME/.callosum/computers" --listen 192.168.1.10:7777
```

Linux host (replace `ada` with the managed user; do not run the hub as root):

```sh
sudo install -o root -g root -m 0755 ./callosum-computer /usr/local/bin/callosum-computer
cd /
sudo runuser -u callosum-ada -- /usr/local/bin/callosum-computer runtime serve \
  --state /var/lib/callosum/ada/.callosum/computers --listen 192.168.1.20:7777
```

The existing host client port is separate. Only the chosen user's runtime sees its hub. A LAN connection does not require adding the guest to the tailnet. If your Tart network cannot reach either listener, fix guest routing before pairing.

## 3. Pair twice, connect once

On the MacBook, in a second terminal at the repo root:

```sh
./callosum-computer runtime pair --state "$HOME/.callosum/computers" --name mini
```

On the Linux host, in a second terminal:

```sh
cd /
sudo runuser -u callosum-ada -- /usr/local/bin/callosum-computer runtime pair \
  --state /var/lib/callosum/ada/.callosum/computers --name mini
```

These are different single-use tokens, valid for ten minutes. Transfer each privately. In a terminal inside the VM, run each pairing command and paste only its matching token on stdin. Keep the state directories outside the workspace. Do not send tokens through chat, arguments or logs.

```sh
./callosum-computer computer pair --state "$HOME/.callosum/from-mac"
./callosum-computer computer pair --state "$HOME/.callosum/from-linux"
mkdir -p "$HOME/Work"
./callosum-computer computer connect \
  --state "$HOME/.callosum/from-mac" --state "$HOME/.callosum/from-linux" \
  --workspace "work=$HOME/Work"
```

Use a single connector with both state directories so both pairings coordinate desktop actions. The connector reconnects after network outages. To use one runtime only, omit the other pairing and its `--state`. After a restart, repeat `runtime serve` and `computer connect`, not pairing. To stop sharing, interrupt the connector. To revoke just one pairing run `runtime revoke --state DIR --computer ID` on its hub.

## 4. Try it from chat

On the MacBook, `./callosum-computer runtime computers --state "$HOME/.callosum/computers"` should show `mini`, its ID, `connected: true`, and the advertised capabilities. Check the Linux hub under its service account the same way. IDs are local to the respective hub. Start a **new turn** after the hub is up. Try this first from each runtime:

> Discover my Computers. On mini, run `sw_vers` and `pwd` in work. List the running applications using the desktop tool. Don't fall back to another computer.

To test the working copy from the Mac, build it first with `./scripts/build-desktop.sh`, then prompt the local project chat:

> Transfer `apps/desktop/.build/Callosum.app` to mini's work workspace as `Callosum-1.app`. Check its signature on mini with `codesign --verify --deep --strict Callosum-1.app`. Launch the transferred app by absolute path, inspect its window and take a screenshot. Report what you observed.

Or send any file or directory from the Mac yourself, replacing `COMPUTER_ID` with the Mac hub's ID:

```sh
./callosum-computer runtime send --state "$HOME/.callosum/computers" \
  --computer COMPUTER_ID --workspace work \
  --source apps/desktop/.build/Callosum.app --destination Callosum-1.app
```

Use a fresh destination for each build. Only the sending runtime needs access to the source. From the hosted assistant ask to inspect the same app on `mini` using the existing path in `work`, not to transfer it again. Quit any other running copy first: macOS may reuse an app with the same bundle ID. Verify the running path before drawing conclusions about the build.

The **Screenshots** row on a saved turn loads its images on demand. A screenshot is sent to the model and saved by the owning runtime unless the run is ephemeral. Don't capture sensitive windows. Only one run controls the desktop at a time; a conflicting action fails rather than waiting. A lost connection can leave an action's effect unknown. Inspect the result before retrying. The Computer never redirects a failed operation to your MacBook.
