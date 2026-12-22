# Host personal runtimes on a Linux machine

`callosum server` sets up one runtime per person on a Linux machine with systemd. Each person gets a system account, private directories, a credentials file and a service on its own port. See the [specification](specs/0072-managed-hosting.md) and [decision](adr/0013-managed-hosting.md).

## Before you start

- Install Tailscale on the machine and on each client.
- Install the binary as a root-owned file, for example `sudo install -o root -g root -m 0755 callosum /usr/local/bin/callosum`. `init` refuses a binary that another user could replace. Do not run it from `/root` or `/home`: the services cannot read those.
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
| `/etc/callosum/credentials/NAME.env` | Soma settings | root only |
| `/var/lib/callosum/NAME` | home, workspace, history, certificate and paired devices | `callosum-NAME` only |
| `/etc/systemd/system/callosum-NAME.service` | service definition | written by root |

## Connect Soma

Until device sign-in is available, put each person's own settings in their credentials file. Never share a token between users.

```sh
sudoedit /etc/callosum/credentials/ada.env
sudo systemctl restart callosum-ada
```

Restarting cancels that person's active work. systemd reads the file as root and passes the values to the service. The person's agents run as the same account as the service, so treat the token as readable by them.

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

Before an update, stop the services and back up `/etc/callosum` and `/var/lib/callosum`, including permissions. The certificates and paired devices are in there; without them every device must be paired again.

There is no command to remove a user or change the address yet.

## What the separation covers

The services have no privileges and cannot write outside their own directory and private temporary files. Different accounts keep one person's files and credentials from the other. This is not a sandbox for hostile code: agents can use the network, including services on this machine and the tailnet, read world-readable files and use up shared resources. Use a virtual machine per person if you need more.
