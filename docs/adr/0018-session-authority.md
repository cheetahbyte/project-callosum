# Separate starting a chat from delegating work

A personal assistant can start a coding conversation in an assigned project. The conversation owns a delegation tree. A worker is a leaf; a lead is the child allowed to delegate one level. Both use the same recorded parent link, workspace, deadline, cancellation and result delivery as [existing delegation](../specs/0014-delegation.md). Role names describe this execution, not permanent new agent profiles. The history transaction remains authoritative, even if a model requests a role that its parent cannot grant.

Starting an independent CLI process for each child would lose those links and reset the budget. Prefer the existing runtime tools. Refuse nested CLI entry from marked agent shells and protect private state from their direct shell access on macOS, while keeping normal build and network access. No new count limits or shell command allowlist.

This narrows [native shell trust](0011-trusted-agents.md), not [personal runtime ownership](0012-personal-runtimes.md). An environment marker prevents mistakes, not adversarial execution. It does not authenticate a user. An independent shell under the owner's OS identity is still an owner. For an untrusted program use a separate OS identity or machine without the owner's control endpoints or credentials. A shared writable checkout is not an isolation boundary.
