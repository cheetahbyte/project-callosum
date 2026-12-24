# Background services for Computers and local work

**Proposed** · #14, #13 · builds on [Computer pairing](0077-paired-computers.md) and [persistent checkout hosts](0016-hosted-connectivity.md). At 5df5b80 `runtime serve` and `computer connect` both require a foreground terminal. Mac project conversations already follow a host when one is present (`AppModel+Hosted.swift`); closing a standalone app-owned process is not equivalent to leaving a host.

A user explicitly installs a Computer hub, a Computer connector, or a persistent checkout host. Each runs with that user's identity, independently of terminal windows. Use launchd LaunchAgents at macOS GUI login and systemd on Linux, not a supervising Callosum daemon. Keep legacy file-only invocations and daemon-free CLI usage unchanged. Linux managed personal runtimes already use systemd. The desktop Settings UI should expose local status and allow explicit changes. An install on one machine does not install on another.

Reuse existing keys and state. No credentials in service definitions. No network listener for a checkout host; a Computer hub needs an explicit address. A connector reconnects to its paired runtimes. Its installed environment must find Cua Driver if available. The OS still requires a logged-in GUI and its permissions. Status distinguishes service state from connectivity. Stop, restart and uninstall are explicit; uninstall leaves pairings, history and files intact. Reject collisions and unsafe arguments. Never replace a foreign job or silently adopt a running foreground process.

**Checks:** use temporary homes, stand-in service managers, valid native definitions and isolated processes. Test install/status/restart/removal, failure and cancellation, two pairing directories, host disconnect and reconnect without new work, and no secret capture. Manual: confirm start at login, including a real Tart guest; quit and reopen the desktop during a hosted checkout turn. Starting services on the operator's machine, backgrounding every checkout automatically, migrating running work, scheduling and a global login daemon are out of scope.

## Guided setup

An administrator can enable a hub on an explicit IP and port for an existing managed Linux account without editing systemd files, then create a Computer invitation. On a Mac the owner can paste that invitation into Settings, review the native access and enable sharing. A single terminal setup command is also available without the desktop app. Adding a runtime preserves previous pairings and workspace choices. Declining must not start a service. A consumed invitation and failed service installation must be distinguishable from a failed pairing. Include instructions for macOS Local Network access, a separate decision from Accessibility and Screen Recording. See the [integration plan](../plans/2026-12-23-computer-setup.md).

## Implementation and verification

- [Operator guide](../background-services.md): commands, login semantics, limitations and removal. Checkout supervision uses the existing per-checkout socket. The Mac app is not a permanent local client for standalone assistant turns.
- [Native lifecycle fixtures](../../internal/background/background_test.go): user service definitions, idempotent start/stop/removal, refusal of edited files, install failures, cancellation, argument quoting and environment boundaries.
- [Checkout owner test](../../cmd/callosum/runtime_service_test.go): start an isolated real host with a stand-in manager, observe it with independent clients, refuse a second owner, verify restart changes its instance identity and uninstall returns ownership to a foreground process.
- [Computer setup](../../internal/computercli/service_test.go) and [lifecycle routing](../../internal/computercli/lifecycle_test.go): preserve both pairing directories and canonical workspace locations, reject a missing identity and an in-use state directory, and report status separately from inventory.
- Settings tests: service selection, confirmations and errors with scripted commands. The connector is installed explicitly from its own machine. No implicit sharing when the app launches.
