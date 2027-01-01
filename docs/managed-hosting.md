# Host personal runtimes on a Linux machine

`callosum server` sets up one runtime per person on a Linux machine with systemd. Each person gets a system account, private directories, a credentials file and a service on its own port. See the [specification](specs/hosting-and-computers.md#managed-hosting--background-services) and [decision](adr/0013-managed-hosting.md).

## Before you start

- Install Tailscale on the machine and on each client.
- With Go 1.27+, Bash and sudo, run `./scripts/server.sh install` or `mise run server:install` from the repository. This builds as your user, then installs `callosum` in `/usr/local/bin` as root. It does not initialize or restart services. `init` refuses a binary that another user could replace. Do not run it from `/root` or `/home`: the services cannot read those.
- `useradd`, `runuser` and `systemctl` must be available.

## Set up

```sh
sudo callosum server init --address "$(tailscale ip -4)"
sudo callosum server user add ada
sudo callosum server user add ben
callosum server status
```

`init` records the address and the first port (default 8443, change it with `--first-port`). It accepts only a Tailscale address, or a loopback address for a trial. Each user gets the next free port and keeps it. Allow these ports in your tailnet policy and host firewall if they restrict traffic.

`user add` never replaces an account, directory or file it did not create. If it fails or you interrupt it, it lists what it created and leaves it in place. Run the same command again to finish.

| Path | Content | Access |
| --- | --- | --- |
| `/etc/callosum/managed.json` | address, ports and users, no secrets | written by root |
| `/etc/callosum/credentials/NAME.env` | optional manual Soma settings | root only |
| `/var/lib/callosum/NAME` | home, workspace, history, Soma token, certificate and paired devices | `callosum-NAME` only |
| `/etc/systemd/system/callosum-NAME.service` | service definition | written by root |

## Connect Soma

Each person connects their own runtime from their Mac after [pairing it](#invite-a-device):

1. Open **Settings → Connections**, select the host, enter the address of your Soma server under the host and click **Connect Soma**.
2. Click **Open Approval Page**, sign in to Soma, check that the page shows the code on the Mac and select **Approve**. Older Soma versions ask you to type the code.
3. The runtime uses the default model and effort of your Soma account. To use others on this runtime, choose a model.

The Mac suggests the address you used before. Each runtime still needs its own approval.

The token can only run models and read your preferences. This needs a Soma server that supports limited tokens. With an older one, the runtime revokes the token, saves nothing and says so. Connections made before this keep their full access until you reconnect.

The runtime, not the Mac, talks to Soma. Use an `https` address that both can reach. The runtime waits for the approval even if the Mac disconnects, but a restart ends an open sign-in. No restart is needed afterwards.

The runtime keeps the token in `.callosum/soma.json` in that person's home, readable only by their account, and sends it only to the address it was issued for. The person's agents run as the same account, so treat the token as readable by them. Soma lists it as *Callosum on HOSTNAME*. After it is revoked there, the Mac asks to connect again; pairing and other people's runtimes are not affected. Connecting again does not revoke the earlier token. **Disconnect…** revokes this runtime's token and no other. If Soma does not confirm that, revoke it there under connected applications.

Saved chats are tied to the exact address they started with. Connecting to a different server leaves them readable, but new messages in them are refused.

Without a Mac app, use `callosum host soma --credential-file FILE connect https://soma.example`, then `status`, `models`, `use [--effort E] UPSTREAM MODEL`, `use --account-default` and `disconnect`.

### Configure it by hand

Existing settings in the credentials file keep working. A connection made from the Mac replaces them completely, also after its token is revoked: the runtime never falls back to the operator's token. To return to them, disconnect the runtime. An upstream, model or effort set there also overrides the Soma account's default while the runtime is connected.

```sh
sudoedit /etc/callosum/credentials/ada.env
sudo systemctl restart callosum-ada
```

Never share a token between users. Restarting cancels that person's active work. systemd reads the file as root and passes the values to the service.

## Create an assistant

Assistants belong to a runtime's data directory, so create them as the service account. Running `callosum assistant create` as yourself or as root would create one in the wrong place.

```sh
cd /
sudo runuser -u callosum-ada -- env HOME=/var/lib/callosum/ada \
  CALLOSUM_HOME=/var/lib/callosum/ada/.callosum \
  /usr/local/bin/callosum assistant create NAME
```

The service can stay running.

## Invite a device

```sh
sudo callosum server invite ada mac
```

This writes one invitation to stdout. It is a secret, works once and expires after 10 minutes or when the service restarts. Send it over a channel you trust. If the runtime is not ready, no invitation is issued.

To list or revoke devices, use the same `runuser ... env ...` prefix as above with `callosum host list` or `callosum host revoke mac`, adding `--socket /var/lib/callosum/ada/host/callosum.sock` before the device name.

## Check and operate

| State | Meaning |
| --- | --- |
| `ready` | the service runs and its endpoint accepts connections |
| `starting` | it runs, but nothing answers at the endpoint yet |
| `retrying` | it exited and systemd starts it again every 5 seconds, for example while the Tailscale address is not up |
| `stopped`, `failed` | see `journalctl -u callosum-NAME` |
| `missing` | systemd cannot load the service definition |
| `incomplete` | `user add` did not finish; run it again |

Stop, start and restart a service with `systemctl`. Stopping one does not affect the others or delete data. To limit resources, add for example `MemoryMax=` with `sudo systemctl edit callosum-ada`.

## Updating and restarting

For the standard `/usr/local/bin/callosum` installation, run these from a trusted checkout as your usual user, not under sudo. The script asks for privileges when needed. Wait for active work to finish: a restart interrupts it and invalidates pending invitations.

| Bash | Optional mise task |
| --- | --- |
| `./scripts/server.sh status` | `mise run server:status` |
| `./scripts/server.sh restart ada` | `mise run server:restart ada` |
| `./scripts/server.sh restart` | `mise run server:restart` |
| `./scripts/server.sh logs ada` | `mise run server:logs ada` |
| `./scripts/server.sh update` | `mise run server:update` |

A named restart can start a stopped service. Without a name, restart and update target only runtimes reported as ready, starting or retrying. Logs follow until Ctrl-C.

Keep a protected backup of `/etc/callosum` and `/var/lib/callosum`, including permissions, certificates, device records and Soma tokens. For a consistent offline backup stop services before copying and start them again before updating.

When upgrading from a version that built `callosum-computer` separately, run `git pull --ff-only` once before `mise run server:update` to use the unified installer. If `/usr/local/bin/callosum-computer` exists, the installer replaces it with a hard link to the new `callosum`. Existing units keep their old command line and pairing data. Updates ask systemd to restart active, recognized Computer hubs; stopped and unmanaged hubs are left alone.

`update` requires a clean checkout. It runs `git pull --ff-only`, builds before changing the installation, saves previous executables with the `.previous` suffix, then replaces each atomically. If restarting fails or any targeted runtime fails to report `ready` within 30 seconds, it restores the previous executables, attempts to restart the same services and returns an error. Readiness checks the listener, not model access. Rollback does not undo a Git pull or changes to data. Update the Mac app separately.

There is no command to remove a user or change the address yet.

## What the separation covers

The services have no privileges and cannot write outside their own directory and private temporary files. Different accounts keep one person's files and credentials from the other. This is not a sandbox for hostile code: agents can use the network, including services on this machine and the tailnet, read world-readable files and use up shared resources. Use a virtual machine per person if you need more.

## Computer hub at boot

Use this only for a personal runtime that should use paired Computers. No unit file or interactive login for the service user is required. With current binaries installed, replace `ada` with the managed user and `192.168.1.20` with the server’s own LAN IP. Use a distinct port per user. Do not expose the port publicly.

```sh
sudo callosum server hub install ada --listen 192.168.1.20:7777
sudo callosum server hub invite ada mini
```

The first command sets up `callosum computer hub serve` to run at boot under `callosum-ada`. The second prints a private single-use **Computer invitation**, not a client invitation. [Accept on the guest](computers.md#2-connect-the-guest), then check `sudo callosum server hub computers ada` for the actual connections. An installed service is not proof the guest is online.

For existing installations, use `callosum server hub list` before changing anything. A service that matches the previous guide exactly is recognized in place, including the old unit name. There is no need to re-pair. A modified unit shows as `unmanaged`: you can still invite and list Computers on a running hub but Callosum will not replace, restart or uninstall that unit. Use a specific interface IP and a port from 1024 through 65535. Changing the endpoint requires updating the pairing, so the installer refuses to change it in place.

Use `callosum server hub status ada` to check the service and `sudo callosum server hub restart ada` to restart it. Restarting disconnects Computers and invalidates pending invitations. They reconnect with their existing keys. `sudo callosum server hub uninstall ada` removes the service but not the user's saved data.
