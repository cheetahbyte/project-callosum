# Separate work ownership from where actions happen

A runtime manages projects and [owns runs](0003-execution-ownership.md). A Computer supplies capabilities and hosts concrete workspaces. A project can span checkouts on different Computers without moving the assistant or duplicating its history.

Adding a Mac mini for builds should not require hosting another runtime or exposing personal checkouts. Pairing a Computer does not authorize it as a client, or vice versa. A machine can perform either role or both.

A Computer may pair with several runtimes and a runtime may use several Computers. Each pairing is explicit and independently revocable. A pairing never synchronizes runtime state. Runtimes connected to the same OS account can nevertheless see the same files, processes and desktop. Use separate OS identities or VMs for separation.

On the filesystem, compare directory identities rather than path spellings so aliases cannot appear to name a separate workspace. Keep one stable lock inode for pairing-state writes and socket replacement; unlinking it would let two owners hold different locks. Write the Computer certificate first and its key last so the key marks a completed identity.

A paired Computer advertises operations, not workflows. As with [local tools](0011-trusted-agents.md), an agent can discover and use its runtime’s connected Computers without a per-agent permission layer. An app test combines ordinary transfer, process and desktop operations. Neither the protocol nor the UI requires a test mode. Transfers stage under the destination root and publish with an exclusive rename so readers see no partial destination and an existing destination cannot be replaced. Serialize publications within a receiver and verify that the writer slot still names the directory being written. The sender chooses the transfer ID so it can abort even if the begin reply was lost. Exclusive control of a desktop coordinates input; it is not an access policy.
