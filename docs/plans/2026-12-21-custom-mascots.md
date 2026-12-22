# Custom mascots, spec 0062

- Go runtime/storage/CLI worker owns internal/history, internal/runtime/assistant_avatar.go, internal/runtime/assistantread.go, cmd/callosum and focused storage, CLI and direct runtime tests. `assistant avatar -- ID JSON` and legacy forms. Custom read shape `custom`, fields as spec. Export internal/runtime.ValidateAvatarJSON(string) error for headless preflight; put reusable logic in internal/avatar if necessary to avoid import cycles.
- Native worker owns scripts/build-bot-mascot.sh and its reproducible renderer patch. Bridge new functions through the existing pinned Swift package. Validate and test real rendering.
- Lead owns Swift desktop, inference tool wiring, guidance, integrated tests, docs and full checks. Use disposable fixtures, verify preview before Apply and read back with CLI. Do not commit unrelated changes.
