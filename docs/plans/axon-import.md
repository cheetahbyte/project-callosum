# Axon import and first MCP slice

Publish Axon as part of Callosum, not by changing the standalone repository's visibility. Keep native execution available as the reference. Review the snapshot for private material before publishing.

- Import worker: `apps/axon/`; compare terminal sources with the original working tree, build and run terminal tests against the local SDK.
- Audit workers: separate `docs/research/axon-{terminal,execution,mcp}-parity.md` reports against the original checkout and Callosum #65.
- Discovery worker: runtime MCP catalog pagination and directly coupled tests. Follow [the accepted scope](../specs/0003-tools-and-integrations.md#axon-mcp-compatibility--accepted-scope); independent of credential integration.
- Publication reviewer: read-only snapshot review. Coordinator owns specs, integration checks and publication decisions. No live credentials in tests.
- Input worker: `apps/axon/cmd/axon/attach.go` and focused key tests. Verify Ctrl+E edits a nonempty Callosum draft like native Axon, without changing empty or remote behavior.

## Next parallel changes

- Attribution: NOTICE and root README attribution line only. Verify against upstream license files.
- CI: .github/workflows and scripts/check_comments.py plus direct tests. Check imported module independently without suppressing new violations.
- Local MCP: runtime, SDK and apps/axon Callosum adapter. Reuse user configuration only for explicit local Axon sessions. Test synthetic stdio and HTTP definitions, cancellation and credential isolation without live servers. Build on paged discovery. Keep unsupported credentials explicit.

## Behavioral parity, not prompt identity

Preserve editing and visual conventions. Shared behavior belongs in the headless runtime and public SDK. Use truthful Callosum guidance about the actual workspace, tools and skills, not a copied Axon identity. Each lane owns its focused tests; coordinate before touching shared files. Independent first wave:

- Guidance: runtime instruction/skill discovery and prompt assembly, excluding run orchestration. Inspect actual model requests.
- Recovery: inference loop empty responses and interrupted output. Prove a later turn succeeds without repeating effects.
- Background: job completion routing, not steering. Verify pending calls survive. Coordinate loop edits with recovery.
- Context: usage reads, context accounting and SDK reporting. Verify actual model limits, no invented token counts.
- Footer: apps/axon terminal rendering and status state only. Use existing data and settings, no simulated health.
- Attachments: apps/axon prompt submission and attachment handling. Test cleanup and rejection.
- MCP: runtime discovery/health and SDK only. Distinguish probe results from live connections.
- Continuity: history and resume, retained tool detail and replay safety. No destructive migration.

Follow with adapter wiring for jobs, delegation, MCP and queues after the contracts settle. Reassess compaction, hooks and historical import against recovery, trust and storage constraints. No default switch. Use focused tests and a combined verification pass.

- MCP adapter worker: apps/axon command dispatch and MCP-specific files only. Wire `/mcp` to SDK listing and explicit probes, test without live connections. Coordinate with footer worker; no rendering changes to status line.
- Saved notification display: one worker per client (apps/web and apps/axon history only). Confirm system notifications never appear as user steering; preserve actual user corrections.

- Idle notification attribution: runtime/history worker owns origin propagation through queues and SDK turns, plus narrowly coupled Axon and web readers. Test after restart, preserve ordinary user text.

## Cutover (approved)

- Axon lead owns apps/axon exclusively. Remove the native backend and route normal interactive startup through the public SDK. Preserve the renderer, behavior tests, settings and MCP integration. Keep --callosum as a harmless alias. Do not silently interpret legacy session IDs. No legacy RPC/headless engine; external consumers continue using their existing binary. Verify CLI startup, no native dependency and focused tests. Document any subdivisions here before delegating.
  - Lead: `cmd/axon` production code and the CLI contract, then integration and review.
  - Packages worker: `internal/` and `go.mod`, after the command builds. Keep only what the TUI, `axon mcp` and `axon search`/`fetch` use.
  - Tests worker: `cmd/axon/*_test.go`. Delete only tests of removed native behavior; port presentation tests to the Callosum session.
  - Docs worker: `README.md`, `IMPORT.md`, `GLOSSARY.md`, `CHANGELOG.md`, `docs/` and `scripts/` in `apps/axon`. Call the product Axon TUI; the executable stays `axon`.
- Homebrew worker owns Formula/ and docs/homebrew.md. One explicit URL tap from this repository, two formulae; Axon installs Callosum too. Verify install recipes locally without installing or publishing. Requires final CLI contract, not the native code.
- Coordinator owns root docs, CI, comment locks and combined checks. No change to external checkouts, installed binaries or live services.

## Restore the eight TUI slash commands

Each Opus worker owns the corresponding hosted_* and new terminal_callosum_* adapter files plus focused tests. Use targeted, non-overlapping session fields; coordinator owns docs and combined validation. Share backend behavior via SDK not terminal. Verify success, cancellation and errors without live services. Ownership:
- /compact and /handoff: one worker owns shared context transfer logic, runtime, hosted endpoints and SDK. Preserve original history; do not silently discard unsent work.
- /context: usage display from existing SDK, honest units.
- /tasks: list, output and stop scoped jobs using SDK.
- /btw: side questions isolated from history, idle and live.
- /scoped: local model picker scope, not inference policy.
- /cd: switch workspace safely, no process-wide cwd changes or cross-workspace resume.
- /ro: read-only turns via existing runtime, no background or MCP execution.
Coordinate before editing shared control flow. No legacy engine revival.
