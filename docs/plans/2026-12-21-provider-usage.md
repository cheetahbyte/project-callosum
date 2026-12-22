# Provider usage implementation plan

> Execute with `implement`. This handoff is documentation-only; do not dispatch from it.

**Goal:** Show reported provider usage above Settings without starting a turn.
**Architecture:** Go owns the read through Soma and publishes one versioned result through CLI and local socket. Swift decodes, refreshes and presents the result. Both workers can develop against the accepted wire contract independently.
**Source:** [Spec 0065](../specs/0065-provider-usage.md) is authoritative for the result, bridge envelope and behavior.

## Decisions and constraints

- Mirror the [model catalog](../specs/0045-model-discovery.md) route and configuration, not its request fan-out. Use the existing connection validation and the pinned Soma `pkg/wire` v2 constants (`go.mod:7`), not a module upgrade or inference. Do not copy model-specific catalog error text into usage. Bound the one Soma GET to 10 seconds and at most 4 MiB, matching the catalog's bounds (`internal/inference/effort.go:23–26`); this allows for Soma's sequential short provider probes. Respect shorter caller deadlines, do not follow redirects, require a compatible response, and do not surface raw failures.
- Keep provider/window selection and presentation in Swift. The native pane map remains scrolling source list | pinned usage and Settings footer | existing detail pane. The usage footer adds no container, material, animation or new control. Unknown APIs must work without app changes.
- Go `1.27.0` module (`go.mod:3`); Swift tools 6.0 and macOS 27 (`apps/desktop/Package.swift:1–6`). No new dependencies. The existing pinned mascot vendor build is a Swift prerequisite (`mise.toml:1–3`); don't touch its concurrent changes.
- Shared dirty `main`: read current hunks before editing; no reset, stash, overwrite, commit, push or external writes. Use the [engineering guide](../engineering.md#verification) and `AGENTS.md` for checks. No live inference, new remote endpoint, account configuration, pricing or usage history.

## Acceptance and review focus

- `test` (spec 1, Go): `TestProviderUsage*` directly through runtime with a loopback Soma, through local CLI, and through an actual socket host/bridge. Assert only the selected runtime's endpoint is contacted, only `GET /v1/limits` is sent, and a remote listener does not expose the socket route.
- `test` (spec 2, Go + Swift): `TestProviderUsage*`, `ProviderUsageTests`, `SidebarUsageTests`: distinguish zero, empty and failure; cover malformed or oversized replies, unsupported Soma, credential echo, redirect refusal, cancellation, route identity, refresh cadence and expiry. Exercise a reset during an in-flight refresh with a controlled clock, and a cancelled old route completing after a new route.
- `test` (spec 3, Swift): `SidebarUsageTests` checks grouping, highest real percentage, threshold at 75, equal values, selected duration and distinct model-specific detail labels.
- `shown` (spec 3, coordinator): `docs/evidence/0065-provider-usage.md` with light/dark sidebar captures and VoiceOver/tooltip observations; demonstrate scroll, resize and then hidden rows on empty/failure with Settings unmoved.
- `manual` (user): review footer density, percentage legibility at narrow widths, and VoiceOver usability. Automated checks and fixtures do not establish native appearance.

## Tasks and file ownership

Task 1 ← none · Task 2 ← none · Task 3 ← 1, 2.

### Task 1 — Local and socket-host usage reads (Go worker)

**Delivers:** An independently verifiable read-only Go capability and both adapters. **Blocked by:** None.

**Files:** New `internal/inference/usage.go` for the Soma adapter, `internal/runtime/usage.go` and `usage_test.go` for the headless runtime, and `cmd/callosum/usage_test.go` for command/bridge tests. Owners can reuse small transport helpers from `internal/inference/effort.go` without changing catalog behavior. Extend only the usage-adjacent seams of `internal/hosted/http.go`, `internal/hosted/client/client.go`, `cmd/callosum/main.go` and `cmd/callosum/bridge.go`. No Swift, avatar, typing, chat or docs edits.

**Consumes:** Settings/credential resolution as in `(*Runtime).ModelCatalog` (`internal/runtime/catalog.go:28–39`); socket-only registration in `(*Host).routes()` (`internal/hosted/http.go:28–46`); existing bridge command/validation (`cmd/callosum/bridge.go:95–125,181–205`). Soma: authenticated `GET /v1/limits` with v2 header → `{"limits":[...]}` (spec evidence).

**Produces:** `(*runtime.Runtime).ProviderUsage(ctx context.Context) runtime.ProviderUsage`; runtime result implements spec 0065 v1 JSON. Socket-only `GET /v1/usage` returns that result, read by `(*client.Client).Usage(ctx context.Context) (runtime.ProviderUsage, error)`. Local `callosum usage --json` returns the result, and `callosum host bridge` request `{"version":1,"op":"usage"}` returns `{"version":1,"usage":<result>}` using the standard bridge refusal for transport errors.

- [ ] Add direct runtime tests using controlled loopback HTTP: endpoint/token only, exact headers/path, valid fresh windows (including real zero), expired windows, and empty array. Reject unreadable/missing envelope or invalid fields without inventing zero; verify safe errors for unsupported/invalid replies, redirect, credential echo, and cancellation. Add adapter tests checking exact v1 shape and routing: CLI local, bridge durable host with distinguishable settings, no fallback on host failure and no paired/remote route.
- [ ] Run `go test ./internal/runtime ./internal/hosted/... ./cmd/callosum -run '^TestProviderUsage'`. Expected: red for missing usage behavior.
- [ ] Implement the Soma read and projection once, using bounded cancellable HTTP and fixed safe errors. Require all six fields, validate ranges and identifiers, exclude expired windows, and never forward raw upstream bodies. Adapt the same runtime result in CLI and durable socket host. Preserve catalog and existing bridge behavior.
- [ ] Run `go test ./internal/runtime ./internal/hosted/... ./cmd/callosum -run '^TestProviderUsage'`. Expected: green with no live network besides loopback fixtures.

### Task 2 — Native sidebar rows and lifecycle (Swift worker)

**Delivers:** A fixture-verifiable sidebar read and presentation. **Blocked by:** None; use spec 0065 fixtures without waiting for Go binaries.

**Files:** New `apps/desktop/Sources/CallosumKit/ProviderUsage.swift` for load/decode, `apps/desktop/Sources/CallosumDesktopUI/Model/SidebarUsage.swift` for projection/lifecycle and `apps/desktop/Sources/CallosumDesktopUI/Views/SidebarUsageView.swift` for flat rows. Modify `HostBridge.swift`, `AppModel.swift` (only the usage route seam near `discoverModels`) and `SidebarView.swift` (only lifecycle/footer). New `ProviderUsageTests.swift` in `Tests/CallosumKitTests` and `SidebarUsageTests.swift` in `Tests/CallosumDesktopUITests`. All paths under `apps/desktop/`; do not edit `StandaloneAssistantChatView.swift`, `AssistantsModel.swift`, or adjacent typing/avatar files/tests. In `SidebarView.swift`, preserve the existing removal of the Assistants heading/refresh button and all avatar/navigation work.

**Consumes:** `callosum usage --json` or `callosum host bridge` with `{"version":1,"op":"usage"}` → `{"version":1,"usage":<result>}` (spec 0065 result). Follow `ModelCatalog.load(executable:checkout:hosted:)` (`CallosumKit/ModelCatalog.swift:42–68`), `AppModel.discoverModels()` (`CallosumDesktopUI/Model/AppModel.swift:1155–1160`) and the existing process cancellation seam (`CallosumKit/ProcessRunner.swift:79–106`).

**Produces:** The spec 0065 native footer immediately above Settings (`CallosumDesktopUI/Views/SidebarView.swift:71–79`), with no effect on navigation or the existing assistant list.

- [ ] Add `ProviderUsageTests` for exact local and hosted helper calls, reply decode and version rejection, failure/empty results, and no retry through the other route. Add `SidebarUsageTests` with a controlled clock and gated loader for activation/periodic refresh, no overlap, cancellation/late completions, empty/failure hiding and expiry at reset or 900 seconds. Test distinct windows with equal duration, unknown API, reported zero, 74%/75%, and max/tie selection.
- [ ] Run `swift test --package-path apps/desktop --filter 'ProviderUsageTests|SidebarUsageTests'`. Expected: red for missing usage behavior.
- [ ] Implement cancellation-aware decoding and refresh keyed to the usable catalog route (helper, checkout and run mode), separate the expiry wakeup from polling, and place the flat noninteractive rows in the footer. The shared tooltip/AX detail must include selected duration and all reported fresh windows. Do not show error text or keep obsolete-route rows while fetching.
- [ ] Run `swift test --package-path apps/desktop --filter 'ProviderUsageTests|SidebarUsageTests'`. Expected: green without invoking real Soma.

### Task 3 — Combined checks and evidence (coordinator)

**Delivers:** Verifies both workers' outputs together on shared `main`. **Blocked by:** Tasks 1 and 2 (both usage adapters plus sidebar).

**Files:** New `docs/evidence/0065-provider-usage.md` and linked captures beside it; update proof in spec 0065 after checks. No unrelated fixes. **Consumes:** Task 1's CLI/bridge v1 interfaces and Task 2's native footer.

- [ ] Run the following once on the combined change. Expected: exit zero; report failures and skipped checks without attributing them to this feature unless isolated.
  - `go build ./cmd/callosum`
  - `go test ./...`
  - `go test -race ./...`
  - `go vet ./...`
  - `golangci-lint config verify`
  - `golangci-lint run ./...`
  - `swift test --package-path apps/desktop`
- [ ] Launch the real app with the built helpers (`mise run dev`) and a controlled local Soma fixture, then exercise the local and socket-host routes without live inference. Record actual results plus the footer captures and tooltip/VoiceOver observations in `docs/evidence/0065-provider-usage.md` and link proof in the spec. Record any unmet acceptance, not inferred success.
- [ ] Request a fresh `vet` review against spec 0065 and Deviations.

## Deviations

None yet. During implementation record each change as task/step, planned, actual, why. Flag contract conflicts for a decision before changing the agreed seam.
