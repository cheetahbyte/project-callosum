# Separate work ownership from where actions happen

A runtime manages projects and [owns runs](0003-execution-ownership.md). A Computer supplies capabilities and hosts concrete workspaces. A project can span checkouts on different Computers without moving the assistant or duplicating its history.

Adding a Mac mini for builds should not require hosting another runtime or exposing personal checkouts. Pairing a Computer does not authorize it as a client, or vice versa. A machine can perform either role or both.

A Computer may pair with several runtimes and a runtime may use several Computers. Each pairing is explicit and independently revocable. A pairing never synchronizes runtime state. Runtimes connected to the same OS account can nevertheless see the same files, processes and desktop. Use separate OS identities or VMs for separation.

A paired Computer advertises operations, not workflows. As with [local tools](0011-trusted-agents.md), an agent can discover and use its runtime’s connected Computers without a per-agent permission layer. An app test combines ordinary transfer, process and desktop operations. Neither the protocol nor the UI requires a test mode. Exclusive control of a desktop coordinates input; it is not an access policy.
