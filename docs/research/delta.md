# Delta / DeltaDB as a basis for Callosum

Researched 2026-12-20 from first-party sources only (delta.dev, zed.dev, `zed-industries` on GitHub). Nothing was installed or run. Delta version at the time: public beta, v0.33.0 [101].

## Verdict

**Avoid as a foundation. Avoid as an embedded dependency. Optional narrow use: an export/integration target, and a source of design ideas.**

Delta is a proprietary, account-bound product written in Rust. I found no documented way to embed it in a Go executable, skip sign-in, or self-host without contacting the vendor and using Cloudflare. Each of those alone conflicts with a Callosum product commitment (standalone use, self-hosting, deployment parity, single Go executable).

## What it is

- Delta is "a collaborative agent workspace": a desktop app, web client, CLI and agent-harness plugins from Zed Industries [docs] [beta].
- DeltaDB is the store behind it: a set of CRDTs (`Register`, add-wins `Map`, text `Buffer`, Git-layered `Worktree`) linked in a causal DAG of deltas. Messages, comments, file-tree changes and edits are all deltas [fg] [deltadb].
- It complements Git; a project must be the top level of a Git checkout and must have a configured remote [git].

## Findings against Callosum's requirements

| Concern | Finding | Source |
| --- | --- | --- |
| Go / embedding | Implementation and client API are Rust (`deltadb::Client`, `#[derive(Replicate)]`). No Go binding, C ABI, or documented wire protocol was found. No `deltadb` crate from Zed on crates.io. The only supported integration surfaces are the `delta` CLI (`--json` on stdout) and harness plugins that shell out to it; an MCP server is "Up Next". | [fg] [cli] [claude] [roadmap] |
| License | "Delta itself is proprietary"; the Nix package is marked `unfree` and fetches binaries. Only the Claude plugin is open (AGPL-3.0-only), which is itself awkward for an undecided-license project. | [nix] [claude] |
| Standalone, no account | "Signing in is required to use Delta." The CLI starts with `delta auth login`. Telemetry is tied to the account and cannot be disabled. | [privacy] [cli] |
| Self-hosting | Not self-serve: the page offers a contact form. Server runs one Cloudflare Durable Object per thread; today it runs multi-tenant or single-tenant "bring your own Cloudflare". Portability to other platforms is a stated design goal, not a shipped option, and needs an object store, fault-tolerant Postgres and addressable single-threaded processes with transactional storage. That is not "entirely on a Mac". | [deltadb] [fg] |
| Durability | Local: deltas are saved in SQLite by a dedicated writer thread before upload; clients work offline and sync later over WebSocket. But the local copy is not the system of record: once the server has a full copy, an archived thread's local history is removed after three days and reopening needs a connection. No published fsync/crash-safety guarantees, backup format or export format (terms defer export to docs). | [fg] [101] [terms] |
| Transactions | Convergence, not transactions. Primitives are last-writer-wins registers, add-wins maps and CRDT text; concurrent text inserts are tie-broken by actor ID. There is a local SQLite commit per write batch, but no documented multi-key atomic or conditional write, and no documented client operation to reject a conflicting write. | [fg] [future] |
| Maturity | Public beta since 2026-09-16; pricing, plans and scope are still changing; Jujutsu support "incomplete"; several features account-gated. | [beta] [git] [101] |

## Concrete test (reasoned, not run)

Scenario from ADR 0003: two clients attached to one execution send conflicting instructions (one cancels, one continues); the owning runtime must pick exactly one outcome, and a runtime that lost its connection must not be able to take over.

- If clients write directly to a replicated register, both writes are accepted locally and merged. A `Register` resolves last-writer-wins, so the result is deterministic but decided by ordering metadata, not by an authority, and the loser is never told its write was refused [fg]. That is the right behaviour for shared text and the wrong one for lifecycle ownership, leases, scheduling ("run this job once") or permission grants.
- Callosum could still route commands through the owning runtime and replicate accepted results. Convergence alone does not enforce that ownership, and a replica adds little to the first single-user deployment.

Second check, from the README: "a single executable supports local coding without a daemon, external database, container runtime or Callosum account". Delta needs a separately installed proprietary app (the CLI "finds the app next to itself"), a Zed account and, for anything shared, Zed's or a Cloudflare deployment [cli] [privacy] [fg]. Fails without running anything.

## Narrower use worth considering

- **Integration target, later and optional.** If sharing Callosum work with Delta users ever matters, publish through the `delta` CLI the way the Claude Code and Pi plugins do. Keep it an adapter at the edge; no core feature may depend on it.
- **Ideas to borrow, not code.** Conversation and file changes in one causal history; frontiers instead of version vectors when actors are numerous and short-lived; copy-on-write B+ trees in SQLite for cheap snapshots of any version; rewind a thread and its files together; per-character provenance back to the conversation [fg] [future]. The underlying text CRDT approach is public (Eg-walker paper, diamond-types) and can be implemented independently.
- **SQLite** is a candidate for local storage, not a decision. Delta’s use of it [fg] is a precedent, not a test of Callosum’s requirements.

## Uncertainty

- **Source access is the main unknown.** I found no public DeltaDB repository or crate, but did not prove none exists under another name. Zed open-sourced its editor and GPUI later, so DeltaDB could follow; nothing first-party promises it.
- **Self-hosted terms** (price, license, whether a non-Cloudflare or single-machine server exists) are only obtainable by contacting Zed. A cheap single-binary server would weaken the self-hosting objection but not the Go, license or account objections.
- **Sign-in requirement for CLI-only local use** is inferred from the privacy page and CLI setup, not tested. The docs say a private thread uploads "in the background, even if you're offline", which implies local work continues offline after sign-in.
- **Durability and transaction claims are from blog posts**, not a specification or code. Server-side write handling is explicitly deferred to "a future post".
- The Delta Early Access Agreement and Zed general terms were not read in full; only the Delta product terms were.
- The product is three months into public beta; re-check if Zed publishes DeltaDB source, a wire protocol or a self-hosted server.

## Sources

- [docs] https://delta.dev/docs/getting-started
- [deltadb] https://delta.dev/deltadb
- [git] https://delta.dev/docs/concepts/delta-and-git
- [fg] https://delta.dev/blog/fine-grained-version-control-for-agents (Antonio Scandurra, 2026-10-29)
- [future] https://delta.dev/blog/future-of-version-control (Conrad Irwin, 2026-10-15)
- [beta] https://zed.dev/blog/delta-public-beta (2026-09-16)
- [cli] https://delta.dev/docs/cli/get-started and https://delta.dev/cli
- [101] https://delta.dev/docs/delta-101.md
- [privacy] https://delta.dev/docs/privacy-and-security/privacy
- [terms] https://delta.dev/terms
- [roadmap] https://delta.dev/roadmap
- [pricing] https://delta.dev/pricing
- [nix] https://github.com/zed-industries/delta-nix (README, `flake.nix`)
- [claude] https://github.com/zed-industries/delta-claude
- crates.io search for `deltadb` and GitHub search `org:zed-industries delta`, both 2026-12-20
