# Attachments in personal chats (#13, #19)

Restore [0069](../specs/0069-message-attachments.md) behavior for the main chat on a paired runtime (ADR 0001). At 9c89722 the Mac turns attachments off and the remote protocol carries no files. The host must receive bytes, never resolve client paths. Preserve text compatibility and existing limits, failure behavior and retries.

1. Go owner: internal/ and cmd/callosum. Test before implementing bounded authenticated uploads through the existing chat API, persistent copies, replay conflict, missing files, pinned retrieval of saved files scoped to the selected assistant and turn, no path lookup from client input. Focused go test and targeted -race. CLI contract below.
2. Mac owner: apps/desktop only. Parallel against fixed CLI contract. Test before restoring choose/paste/drop, draft retention and safe previews, no fallback on failure. Focused Swift tests.
3. Coordinator owns docs outside apps/desktop, runs full checks on combined edits and reports deployment steps. No commits. Test with local scripted providers only.

## CLI contract

`host assistant --credential-file - chat [--attach ABSOLUTE_LOCAL_PATH]... ID MESSAGE` (flags before ID, enrollment on stdin, same output). `chat-show ID` returns saved attachment metadata but a remote path is never usable locally. `host assistant --credential-file - attachment ID RUN_ID INDEX` returns raw file bytes on stdout for that main chat turn, zero-based index, no diagnostics on stdout. Clients use only locally chosen destinations for previews. No automatic download of all chat history. If a CLI or server does not understand attachments, refuse without sending a stripped message.
