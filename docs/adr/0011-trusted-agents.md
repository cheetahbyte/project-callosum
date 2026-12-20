# Trust agents by default

Supersedes [0010](0010-authority.md). Callosum is a personal runtime. Every agent, including a delegated agent, is trusted to use the tools available on its computer without Callosum grants, approval prompts or permission modes. The operating system and connected services enforce access. MCP servers decide which operations they permit; Callosum neither requires a native grant to connect nor duplicates server policy with an allowlist.

Choosing which computers and servers to connect is configuration. Authenticating remote clients, protecting secrets, validating arguments, managing resource limits, coordinating writers, cancellation and recovery remain separate concerns. Trusting an agent does not authenticate an arbitrary network caller or make repository text a user instruction.
