# Enforce authority at the point of action

**Superseded by [0011 — Trust agents by default](0011-trusted-agents.md).**

The runtime and execution environment enforce authority, not model instructions. Delegation and child runs cannot increase authority without a separate explicit grant. Code Mode starts without ambient filesystem, network, process or credential access and must use the same permission checks as ordinary tools.

Explicitly trusted local use may allow unrestricted native execution. A shell with the user’s operating-system privileges can bypass restrictions on individual file tools, so those restrictions alone cannot promise isolation.
