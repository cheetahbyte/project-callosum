# 0098 — Return files in a saved reply

**Status:** Accepted at the user's request · M8 · #19 · [message attachments](0069-message-attachments.md) · [paired Computers](0077-paired-computers.md) · [destinations](0097-chat-destination.md)

At `e1f76ff` [saved attachments](../../internal/history/attachments.go) are prompt inputs, not reply files. A path in an answer on a Mac mini cannot be opened on a laptop. [Preselection](../../internal/inference/remote.go) also omits desktop control. The user chose explicit `attach_file`, persistent replies, native preview/save/copy and desktop control on the selected Computer.

## Behavior

An agent in a saved chat calls `attach_file` with a workspace-relative path. In automatic mode an explicit computer ID and workspace together select a paired source. In pinned mode only the selected source is usable. Retrieve a bounded regular file, not a path for the client to dereference. The owning runtime stores the bytes and links them to the producing run, separately from prompt inputs. Use the existing limits of 10 files and 20 MiB per file. Return only a receipt to the model. Never parse answer text to attach files or push raw file bytes into logs or later model context. Ephemeral and text-only turns cannot publish files.

The Mac app displays images and file tiles with the reply, including after reload. Click to enlarge an image, explicitly save a copy or copy it. A paired client reads through the authenticated owner by conversation, run and position, not arbitrary paths. Reject missing, corrupt and wrong-scope files. A disconnected Computer never falls back to local files. Cancel a read without publishing a partial result. Do not retry unconfirmed remote actions.

An explicitly selected Computer can also use its advertised desktop, without switching targets. Keep the existing desktop lock, release and screenshot evidence semantics. A screenshot from desktop control can be explicitly attached from this run's saved evidence, not automatically shared. No cross-run evidence lookup. No new sandbox, public file service or automatic sharing of screenshots.

## Tool and transport

- `attach_file({"path":"demo-1635.png"})` reads the run’s workspace. For a named remote source in automatic mode, add `computer` and `workspace` together. The connector advertises `fs.file` and sends chunks of up to 512 KiB. Check the original file’s length and digest before saving. Unsupported peers return a refusal, not a local lookup.
- `attach_file({"screenshot":"OPERATION_ID"})` reads evidence saved by `computer_desktop` during this same run. A screenshot is not automatically included in the answer.
- `read conversation ID` includes an `outputs` array on turns with reply files. `GET /v1/threads/{id}/runs/{run}/files/{index}` serves an intact copy by zero-based position to clients authorized for that thread.

## Checks

- Use a scripted provider to attach a PNG and a document and read their exact contents after removing the originals and reopening the runtime. Reject traversal, empty/large and foreign files. Check ephemeral and cancellation paths.
- Use two paired Computers with distinct contents. Fetch only the selected workspace's binary, exercise desktop control and verify no fallback on disconnect. Test an authenticated paired client and wrong identifiers.
- In the Mac app check arrival, reopening, image expansion, save/copy and missing content without a live model. Keep existing input attachments intact.

## Verification

- [Scripted agent turns](../../internal/runtime/attach_file_test.go) cover receipts, Computer selection, desktop ownership, screenshot scope, refusal and cancellation. [Storage tests](../../internal/runtime/reply_files_internal_test.go) cover reopening and integrity.
- [CLI and real loopback Computer](../../cmd/callosum/reply_file_test.go) verify a multi-frame PNG after the host stops and the guest workspace is removed. [Paired-client tests](../../internal/hosted/reply_files_test.go) exercise owner restart, missing bytes and revoked access.
- [Desktop tests](../../apps/desktop/reply_file_test.go) cover previews and file actions. Try `mise run preview:files` for a disposable conversation with a chart, report and measurements.
