# Trust agents by default

Supersedes [0010](0010-authority.md). Callosum is a personal runtime. An ordinary prompt starts a coding agent, whether it comes from the interactive terminal, a single command or an embedded Go caller. The runtime supplies the workspace tools, including file edits and native shell execution, without permission flags or approval prompts. Resuming, handing off and delegating work use the same default. Ephemeral mode changes retention, not tool availability.

## Why the runtime owns this decision

When clients selected permissions, the terminal could silently turn an ordinary coding request into text-only inference. A client supplies the workspace, model and limits; it does not select a trust level. A side question about ongoing work is a separate text exchange, not a coding turn. Steering revises existing work without starting another agent.

## Consequences

Native commands run with the operating-system user’s access, including outside the workspace. A workspace is a working directory, not a sandbox. The OS and connected services enforce access. MCP servers decide which operations they permit; Callosum does not duplicate that policy with an allowlist.

Choosing which computers and services to connect remains explicit. Authenticating remote clients, protecting secrets, validating arguments, coordinating workspace use, limiting resource use, cancellation and recovery remain runtime responsibilities. Trusting an agent does not authenticate a network caller or turn repository text into user instructions.
