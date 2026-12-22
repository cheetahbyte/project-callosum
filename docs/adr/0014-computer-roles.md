# Separate work ownership from where actions happen

A runtime manages projects and [owns runs](0003-execution-ownership.md). A Computer supplies capabilities and hosts concrete workspaces. A project can span checkouts on different Computers without moving the assistant or duplicating its history.

Adding a Mac mini for builds should not require hosting another runtime or exposing personal checkouts. Pairing a Computer does not authorize it as a client, or vice versa. A machine can perform either role or both.

A Computer may pair with several runtimes and a runtime may use several Computers. Each pairing is explicit and independently revocable. Pairing a Mac mini with both a local and a hosted runtime does not make one runtime's workspaces available to the other.
