# See how this Mac, runtimes and Computers connect

**Accepted for implementation** · extends [background services](0078-background-services.md), [multi-runtime desktop](0074-multi-runtime-desktop.md) and [paired Computers](0077-paired-computers.md). Connection state was spread over separate Personal Hosts and Background Services pages. A user with several machines cannot see at a glance what is connected to what.

**Settings → Connections** replaces the Personal Hosts and Background Services pages. A map on top chooses; the settings of what is chosen, and only those, appear below it. This Mac holds its checkout host, sharing and Computer hub; a host its Soma account and removal; a Computer its revocation. Pairing a host and adding a Computer start from the map. A host can be given a name, while pairing or later. It is a label on this Mac only: the app shows it wherever it showed the address, adds the address if two hosts share it, and still identifies the host by address. If the chosen node is gone, this Mac is chosen.

The map draws only runtimes and Computers: this Mac in the middle, runtimes on the left (each personal host, and the selected checkout's host once there is one) and the Computers paired with this Mac's hub on the right. This Mac is [both a runtime and a computer](../adr/0014-computer-roles.md): its own agents use its files and shell directly, and agents of other runtimes can use it only through its connector. Its node names both roles, and the sides are headed as *other* runtimes and *other* computers, each with what it is for. Each node says what it does, such as which assistants it runs or that agents can use its files, shell and desktop. Accounts, assistants and the hub are not nodes. A [Computer](../adr/0014-computer-roles.md) is never drawn as a runtime. If the hub does not answer, the heading above the Computers says so.

- The page needs no legend: a node that is not connected says so. Its line is dashed; a solid line means it answered the latest check. A running process alone never makes a line solid.
- A moving dot marks work the app follows across that connection, and the node names who is working. With Reduce Motion the line is emphasized instead. An assistant whose chat has not been opened since launch can work without being marked, so the page never calls one idle.
- With many nodes the rows move closer, and connected nodes then show only their name. If even that does not fit, the map scrolls and starts around this Mac.
- Local checks repeat every five seconds and network checks every fifteen, only while the page is open. A slow host is not asked again before it answers or times out.
- Opening the page and choosing on the map only read. Every change keeps the confirmation it had before, and a change in progress survives choosing something else or leaving.

The map is a projection of state the runtimes already report, so it adds no backend behavior. Not included: Computers paired with a personal host, which its API does not expose to clients; which Computer a run is using; the hubs this Mac is shared with, since the connector reports only its process; dragging or saving a layout.

**Checks:** with scripted commands, show an answering and an unreachable host, connected and disconnected Computers, and a running hub that does not answer. Show no accounts or assistants as nodes. Recover after a host returns. Mark work only while a followed reply runs. Prove that refreshing calls only read commands. Manual: light and dark appearance, narrow window, keyboard, VoiceOver and Reduce Motion.

Proof: [topology tests](../../apps/desktop-old/Tests/CallosumDesktopUITests/TopologyTests.swift).
