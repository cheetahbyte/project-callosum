# Reply files · 0098

Shared tree on main. The runtime owns saved copies. Reuse 0069 storage and limits; do not make chat clients fetch remote paths. All leads test the public seam first, run focused checks and report limitations. No commits or external account access.

- Storage lead: internal/history, migrations 0039, internal/attachment, sqlc, internal/runtime/clientread.go, new runtime/reply_files.go for list/read/save; runtime.TurnItem.Outputs []AttachmentItem (path omitted). (*Runtime).ReadReplyFile(ctx, conversationID,runID string,index int)([]byte,error) and (*Runtime).saveReplyFile(ctx,store *history.Store,runID string,item attachment.Item) error.
- Transport lead: internal/hosted incl client. (*client.Client).ReplyFile(ctx, conversationID,runID string,index int)([]byte,error) via authorized thread access, using runtime.ReadReplyFile. No path-based download.
- Computer lead: internal/computer, new internal/runtime/computer_file.go, expose fetchComputerFile(ctx context.Context, dataDir, computerID, workspace, path string)(attachment.Item,error), bounded verified binary from exact paired workspace. Native agents only.
- Tool lead: internal/inference, internal/runtime except above, cmd/callosum. Connect attach_file to storage and local/Computer fetch, screenshots from this run and pinned desktop. Coordinate by agreed signatures. Include direct runtime tests and fix affected tool expectations.
- Desktop lead: apps/desktop only. Render Outputs separately, read via runtime or client method. Focused UI tests, native demo if feasible. Coordinator owns mise.toml, docs, combined verification and end-to-end checks.
