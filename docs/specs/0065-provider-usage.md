# 0065 — Provider usage in the desktop sidebar

**Status: Accepted** · M8 · 2026-12-21. Proposed for the smallest read-only sidebar slice; the user explicitly approved the presentation, Go/Swift boundary and local/host routing. See [verification](#verification) for results and limits.

## Behavior

- Pin one compact row per reporting provider (`api`) in the native sidebar footer, immediately above Settings and outside the scrolling assistant/project list. Label known providers **Claude** and **Codex**, using the official Claude Spark and OpenAI Blossom as monochrome marks in the native semantic secondary color. Use a readable label and generic gauge for an unfamiliar API. Use flexible, rounded 4 pt-high meters that fill the available width, with aligned tracks and a right-aligned column of tabular percentages. Use neutral fill below 75% and amber at or above 75%, based on the unrounded value. No heading, card, extra glass, placeholder or hardcoded provider rows.
- Show the highest actual percentage among the provider’s fresh windows, not a sum, average or assumed window. Break equal percentages by name for stability. Tooltip and VoiceOver identify the selected window and its duration and include every fresh reported window with its duration and percentage. Use `windowMinutes` for duration, not `primary` or `secondary`. Keep model-specific labels distinct (e.g. weekly Opus and weekly Sonnet).
- Fetch asynchronously when the main sidebar becomes active with a configured helper, then roughly every five minutes while active; no overlapping reads. Reevaluate on route changes, cancel on disappearance or route change and ignore late results from an obsolete route. Expire readings on the local clock at the earlier of `observedAt + 900` and `resetsAt`, including during an in-flight refresh. Still-fresh rows may remain visible during a same-route refresh; an empty or failed result removes them. Initial loading, unavailable routes and failures have no row or error banner. An actual reported 0% is valid; absence is not zero.
- Use the selected usable checkout’s durable host when detected, through its local socket and with that host’s settings. Otherwise use the configured local helper in a neutral directory, so local usage uses user and environment settings from launch and does not change with local navigation. Project settings cannot select a provider endpoint or credential. A failed hosted lookup never falls back to local. Neither route requires a selected upstream or model, starts a turn, or persists usage in Callosum.

## Version 1 contract

`callosum usage --json` writes one result to stdout. The socket host bridge accepts `{"version":1,"op":"usage"}` and returns `{"version":1,"usage":<result>}` (the bridge identifies success by its operation field); bridge-level refusals retain the existing bridge error envelope. Both routes use the same result:

```json
{"version":1,"windows":[{"api":"codex","name":"primary","usedPercent":78.5,"windowMinutes":300,"observedAt":1797850000,"resetsAt":1797853600}]}
```

`windows` is always an array, keyed by `(api, name)` without duplicates. `usedPercent` is a finite number in 0–100 inclusive; `windowMinutes` is a positive integer; timestamps are integer Unix seconds. A successful empty result has `windows: []` and no `error`. A failed lookup has `windows: []` and a sanitized `error` string; omit `error` on success. A malformed reply is a failed lookup; expired readings are simply omitted. CLI exit zero means the result was emitted, not that usage is available. Invalid invocation or inability to emit a result is nonzero. No credentials, account identifiers, endpoint URLs or raw upstream diagnostics may appear in output or logs.

## Evidence and design choice

- **Observed:** [Soma main at `bd4a3f74`](https://github.com/cheetahbyte/soma/commit/bd4a3f74fbe08d663b3d63afa49c5a769abb01c3) serves authenticated `GET /v1/limits` with `Soma-Protocol: 2` and a bearer credential. Its [limits handler](https://github.com/cheetahbyte/soma/blob/bd4a3f74fbe08d663b3d63afa49c5a769abb01c3/pkg/server/limits.go) returns `{"limits":[...]}` with fresh windows per `(api, name)` and drops them at 15 minutes or reset. The revision adds the idle Codex `/wham/usage` probe at most every five minutes per account; supported isolated Claude Code accounts can also be probed. Absence can be a normal result. The currently pinned [Soma module `d96eef20e169`](https://github.com/cheetahbyte/soma/tree/d96eef20e169/pkg) has protocol v2 wire constants, but no client `Limits` method. The module pin does not tell us what server is deployed; without the new server behavior, idle Codex readings are not assured.
- **Keep the current interface:** no sidebar request or result; consult provider tooling separately. This avoids another read and deployment dependency, but the model catalog can’t tell the user how close they are to a limit.
- **Fetch in Swift:** `loadLimits(endpoint, token)` could render on success and hide on failure. It would make Swift learn Soma auth, protocol, expiry and host credential routing, or would require exporting credentials. A change to protocol or host configuration would affect both languages.
- **Return rows from Go:** `usage()` could return ready-made rows (or `[]` on failure). This simplifies the immediate view but makes Go own desktop duration labels, accessibility copy and window selection; changing the presentation would change the shared backend contract.
- **Accepted:** `usage()` returns domain windows or a safe failure. Go owns configuration, authentication and wire normalization; Swift owns lifecycle, selection and native presentation. The extra versioned seam costs one contract test per language but keeps Soma changes in Go and presentation changes in Swift. This follows [model discovery](0045-model-discovery.md), [deployment parity](../adr/0001-deployment-parity.md), and the [runtime ownership guide](../engineering.md#runtime-ownership).

## Acceptance

1. Against a scripted Soma endpoint configured with only endpoint and token, direct Go, CLI and the local socket host return the same v1 windows without inference. Verify host settings win in hosted mode and that the route is socket-only.
2. Test empty, unsupported server, invalid/missing fields, auth failure and cancellation. No invented zero, fallback, secret leakage or late result from an old route. Verify refresh cadence and expiry using a controlled clock, including reset during a pending refresh.
3. With fixtures, show one pinned row per reporting API at 74% and 75%, with two or more windows on one provider. Check scroll and resize, light/dark appearance, tooltip and VoiceOver duration and model-specific labels. Then return empty or failure and confirm Settings remains in place and the rows disappear.

No new dependencies, paired/remote endpoint, provider account management, manual refresh control, forecasting, usage history or live inference. See the [implementation plan](../plans/2026-12-21-provider-usage.md).

## Verification

- **Automated:** The final verification passed `go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run ./...` and `golangci-lint config verify`. Earlier environment failures cleared when using the normal temporary directory; `go test ./...` passed on retry after an unrelated shell cancellation flake. `swift test --package-path apps/desktop-old` passed all 166 tests.
- **Native UI:** The [sidebar evidence](../evidence/0065-provider-usage.md) records offscreen native SwiftUI renders at 220 pt in light and dark, showing the latest labels and marks, flexible meters and aligned percentages. An earlier live-window pass verified footer placement, scrolling, resizing, warning thresholds, and row removal after empty results, but the latest presentation was not rechecked in the live window. The earlier pass inspected accessibility values; the visual tooltip and actual VoiceOver speech were not verified.
