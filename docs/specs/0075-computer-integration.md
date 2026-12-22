# Add a Computer to a personal runtime

**Proposed** · #14 · [Computer roles](../adr/0014-computer-roles.md)

For current CLI pairing and general Computer access, see [0077](0077-paired-computers.md) and [setup](../computers.md). The native pairing UI below remains proposed.

From the Mac app, choose the runtime that should use a Mac mini and create a Computer invitation. On the mini, confirm the destination and what to contribute. Pairing requires neither a second runtime nor client access to conversations. Show connection state and available capabilities in Computers.

A Computer can contribute resources for a fresh managed workspace without exposing existing personal directories. Separately, its operator may expose an existing checkout. Neither action imports a project. An action targeting that checkout stays bound to it.

At `52b3228`, [0018](0018-computers.md) covers outbound pairing, reconnection and bounded file operations on exposed workspaces. Managed workspace creation and running builds are future capabilities. Do not advertise them until supported. Pairing alone is not shell isolation.

**Check:** Pair a mini to one runtime without exposing an existing checkout. Verify no personal directory is listed. Explicitly expose a test checkout and read a fixture from it. Disconnect mid-operation: report uncertainty where necessary, without retrying elsewhere. Revoke pairing and verify reconnection fails. Cancel a fresh pairing before enrollment and verify no new Computer appears.

**Multiple pairings:** Pair the same mini separately with one person's local and hosted runtimes. Where both pairings use `computer connect` under the same OS identity, verify both can use the same guest directory. Do not claim file isolation under shared native execution. Revoke the local pairing and verify the hosted connection still works.

**Resource reporting (proposed):** Show what a Computer can do separately from how busy it is. Report supported operations, platform and relevant tools alongside CPU, memory, GPU and disk capacity and current availability where measurable. Installed software alone does not imply the Computer can run it. Resource readings are estimates, not reservations. Report only aggregate values, not other users' processes.

**Check:** Connect a mini with Xcode installed but no build operation. Confirm Xcode is visible without offering builds. Disconnect it and verify the last readings are marked stale, not treated as idle capacity. An unavailable GPU reading is unknown, not zero.

**Open:** What isolation is required before different people can share a Computer? How are workspace writers and resource limits coordinated, and how is work placed? Automatic scheduling is outside this first pairing check.
