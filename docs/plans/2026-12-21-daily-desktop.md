# Launchable desktop (#9, #19)

[Spec 0043](../specs/0043-daily-desktop.md). Base d02335f; each task in a separate worktree. No external dependencies or installations.

1. Package: scripts/build-desktop.sh, minimal bundle metadata, BinaryLocator.swift and its tests only. Preserve existing settings priority; avoid accidental PATH fallback before packaged binaries. Build and verify executables locally.
2. Fish: scripts/desktop.fish and synthetic scripts/desktop-launch-smoke.py. No sourcing shell configs, no real HOME or connection. Explicit --axon only. Fake executable tests failure and environment inheritance without launching a GUI.
3. Readiness: internal/runtime/readiness*.go, cmd/callosum/read.go, main.go help and tests. CLI presentation only. Direct behavior tests and safe typed read.
4. Settings: apps/desktop SettingsView.swift plus new Swift files for readiness adapter/model/tests. Avoid other AppModel edits. Offline status and refresh, no credential storage. Check stale results. Use the specified wire contract.
5. Keyboard: apps/desktop conversation and scenes only, AppModel as needed, Swift tests. Check existing shortcuts first; address gaps for new conversation, composer focus and draft protection without redesign.
6. Proof: scripts/desktop-package-smoke.py. Verify layout and run real CLI and review helper with synthetic HOME, no GUI, no credentials. Exercise offline readiness, existing desktop-e2e.py using packaged binaries. Integration runs green.
7. Guide: apps/desktop/README.md only. Short Fish-first launch, troubleshooting, limitations and a practical manual acceptance checklist for #9 and #19. No claims of visual verification.

Integration owns root docs, merges, fresh package build and smoke. Synthetic tests only, warnings as errors; centralized Go and Swift checks and lint. No edits to user settings or real data.
