# Bloodbox fit for Callosum

**Recommendation: prototype as an opt-in disposable Linux provider for [#16], not as a replacement for paired Computers or a production isolation boundary.** Static review of the upstream [pinned revision], focused on the Rust implementation (the [upstream recommendation] for deployment). No upstream code was built or run.

## What the code supports

- **Execution and lifecycle.** The [HTTP routes] cover create/get/delete, shell exec, file read/write/list, background processes, terminal, and pause/resume/fork/snapshot. [Exec] returns stdout/stderr, exit code, and timeout/truncation flags; the [guest agent] runs `/bin/sh -c` with closed stdin. The [Firecracker backend] configures a guest disk, vCPU, memory and a vsock agent. It requires [Linux/KVM]; not a native macOS backend. Docker is explicitly for trusted code, not an isolation fallback ([server startup]).
- **Authority and networking.** One bearer key gates the whole management API, not individual sandboxes ([HTTP routes], [security policy]). The server binds to loopback; remote access needs a separate protected transport ([server startup], [deployment guide]). New sandboxes default to internet access unless configured otherwise ([create]); set `internet: false` explicitly for the proof. Upstream says no human security review has been done. Do not put personal credentials, sensitive data or mutually untrusted tenants on the prototype.
- **Recovery is not exactly-once.** [Create] generates a server-side ID and takes no idempotency key. [Create] and [delete] can finish after the client disconnects; [cleanup] reconciles records and VMs at startup and periodically. A lost create reply can therefore leave a live VM whose ID Callosum never received. Don't retry blindly or retire by name. Exec timeout is guest-side; don't equate dropping the HTTP request with stopping the command ([guest agent]).

## Smallest useful Callosum proof

[The existing Docker proof](../specs/0007-hosting-and-connectivity.md#c-disposable--managed-container-proof-16) already defines the lifecycle bar: run a fixed task, inspect by verified ID after reconnect, and retire only that environment. [Paired Computers](../specs/0008-computers-and-workspaces.md#paired-computers-0077) have a separate protocol, workspace selection, and operation attribution; Bloodbox's API and [MCP wrapper] do not provide those semantics.

If pursued, use a small Go HTTP adapter owned by the headless runtime, with the key kept out of guests and model-facing tools. On a dedicated disposable Linux/KVM host, use a trusted image, disable guest internet, and omit repo mounts, secrets, previews and snapshots. Provision two VMs, run the fixed marker task, reconnect and inspect the first by recorded provider instance and exact ID, then retire it and verify the second is untouched. Drop the create reply and verify Callosum reports an uncertain outcome without replay or automatic deletion; leave unresolved IDs for operator reconciliation and provider expiry. Keep arbitrary agent execution out of scope until cancellation, workspace transfer and isolation are separately verified.

[#16]: https://github.com/cheetahbyte/project-callosum/issues/16
[pinned revision]: https://github.com/tonychang04/bloodbox/tree/cce03df3bc5455a9139b6724f4747fe2320fb193
[upstream recommendation]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/README.md#L99-L115
[HTTP routes]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/api.rs#L96-L162
[Exec]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/sandboxes.rs#L518-L550
[guest agent]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/agent/src/exec.rs#L18-L86
[Firecracker backend]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/firecracker.rs#L897-L911
[Linux/KVM]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/docs/DEPLOY.md#L7-L13
[server startup]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/main.rs#L58-L92
[security policy]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/SECURITY.md#L1-L22
[deployment guide]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/docs/DEPLOY.md#L100-L108
[create]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/sandboxes.rs#L284-L350
[delete]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/sandboxes.rs#L395-L421
[cleanup]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/rust/server/src/clean_up.rs#L12-L61
[MCP wrapper]: https://github.com/tonychang04/bloodbox/blob/cce03df3bc5455a9139b6724f4747fe2320fb193/sdk/python/bloodbox/mcp.py#L32-L62
