# Assistant settings and removal

- Runtime: Go history, runtime and CLI own removal semantics, safety checks and direct tests. Preserve history.
- Desktop client: CallosumKit and AssistantsModel use `assistant remove -- NAME`, report failures, and reload after success. Test selection and error handling.
- Desktop views: Settings lists assistant names. Show one profile at a time and confirm the named removal before sending it. Verify with a disposable data directory.
- Integration: run Swift tests and combined Go checks; no live inference required.
