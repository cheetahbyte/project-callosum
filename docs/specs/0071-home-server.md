# Assistants on a home server

**Retired without acceptance.** Historical draft only. Its assumptions, decisions and rollout order are not requirements. See [Personal runtimes and Computers](README.md#personal-runtimes-and-computers) instead.

Two people each talk to their own assistants from a phone, a browser or a Mac. The assistants live on one always-on Linux machine. Closing the client never ends a reply. This replaces the shared Crumble server.

At `52b3228`, `callosum host serve` hosts the runs of one checkout. An assistant's main chat ([0058](0058-standalone-assistant-chats.md)) has no hosted endpoint and ends with the client that started it. Recurring checks need a separate foreground owner per checkout ([0038](0038-recurring-responsibilities.md)). The browser adapter only accepts loopback, one shared token and a conversation ID typed by hand.

## Multi-user means one instance per person

Each person has a Linux user, a `CALLOSUM_HOME`, model credentials and one Callosum service. Nothing is shared, and Callosum has no accounts or roles.

Agents run native commands as their OS user ([ADR 0011](../adr/0011-trusted-agents.md)). Accounts inside one shared runtime would not keep one person's agent away from the other person's files, so the separation has to be the operating system's. A shared assistant could later live in an instance of its own.

## Behavior

- **One service per person.** `callosum serve` owns that person's assistants: main chats, the project work they start, reports back, and recurring checks in every checkout. It runs in the foreground; systemd starts it at boot and restarts it. Nothing starts it implicitly, and local use without it stays unchanged.
- **Chats outlive clients.** A client starts a turn with a request ID and follows it by cursor, as in [0016](0016-hosted-connectivity.md). Disconnecting changes nothing. A resend starts nothing new. After a restart, an unfinished turn shows as interrupted and is not repeated.
- **One owner per data directory.** While the service runs, the CLI on that machine sends chat turns through it. A second service for the same directory is refused.
- **Web client.** A page that works on a phone lists the person's assistants with avatar and state, opens the main chat, streams the reply, sends files, stops a turn and shows reports that arrived meanwhile.
- **Devices, not passwords.** On the server, `callosum device add NAME` prints a link and code that work once and expire after ten minutes. The device then holds its own credential. `device list` and `device remove` manage them; removal closes open streams immediately and leaves accepted work running. This reuses the registry of [0017](0017-remote-clients.md).
- **Network.** The service listens on loopback only. The documented setup publishes it with HTTPS to the private network through `tailscale serve`, one port or name per person. Callosum does not depend on Tailscale, and being on the network is never enough to get in: every request needs a device credential.
- **Mac.** The desktop can add a server as a paired device and chat with its assistants beside local ones. Coding sessions on the Mac keep running in the Mac's own runtime.
- **Computers.** The runtime on the server is where an assistant lives; the computers it can act on are a separate choice. It always has the server itself. A Mac paired as a [Computer](0018-computers.md) is meant to be a second one, limited to the directories its owner exposes and available only while it is awake and connected. Today that covers listing, reading and editing existing files, and assistants' chats cannot select a Computer yet. Until a slice below closes that gap, assistants on the server work only in checkouts on the server.

## Protection and its limits

Neither Linux user has `sudo`, membership in a container or VM group, or read access to the other's home. The service refuses to start as root or when its data directory is readable by others.

This does not contain an agent. It can still use the network, reach other devices at home, read whatever that Linux user can read, and use up the machine. A person who needs more isolation puts an instance in a VM; nothing in Callosum changes.

## Operation

The guide covers installing the binary, the two users, the systemd unit with restart and resource limits, model credentials in a file only that user can read, `tailscale serve`, updates and backups. A backup is a consistent copy of the whole data directory, taken nightly and before every update, because an older binary cannot open an upgraded database. Restoring one is part of the acceptance check.

## Non-goals

Sharing anything between people, accounts, roles, access from the public internet, moving assistants between machines, Discord and other messaging clients, and push notifications.

## Open decisions

1. **Her main client.** *Assumed:* a phone browser. If she mainly uses Discord, a Discord client moves ahead of the web client.
2. **Linux users or VMs.** *Recommended:* Linux users, if the mini PC holds nothing more sensitive than the assistants. If it also runs services or stores data that an agent must never touch, use one VM per person.

## Slices and acceptance

Use real processes, temporary data directories and a scripted provider.

1. **Hosted main chat.** Kill the client during a reply; a second client shows the complete reply. Resending the request makes no second model request. Kill the service during a reply; after the restart it shows as interrupted, and the next turn works.
2. **Service on the mini PC.** Both instances survive a reboot. Each Linux user is denied the other's data and gets no answer from the other's service without a device credential. A backup restores into a working instance.
3. **Web client.** From a phone: pair, chat, send a photo, lock the phone during a reply and return to the finished answer. A removed device is locked out at once.
4. **Mac client.** One conversation continues from phone to Mac and back.
5. **Mac as a Computer.** From the phone, an assistant on the server changes a file in an exposed checkout on the Mac and runs its tests there. With the Mac asleep it says so, and never uses another computer instead. This needs remote commands and Computer selection in assistant chats, specified in 0018 first.
6. **Switch over.** Import the Crumble bots ([0070](0070-assistant-files.md)), use both side by side, then stop Crumble with a full backup kept. What else must be carried over, such as schedules, credentials and old chats, is decided before this slice.
