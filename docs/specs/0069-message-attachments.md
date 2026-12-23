# 0069 — Attach files and images to a message

**Status:** Accepted for implementation at the user's request · **Milestone:** M8 · #19

A user can send files with a message, so an agent can look at a screenshot or read a document outside its checkout. Evidence: the pinned Soma client (`d96eef20e169`) carries `image` blocks whose content it uploads by hash (`Request.LoadBlob`), and its upstreams turn them into image input.

- **Runtime.** `Request.Attachments` holds absolute paths of up to 10 regular files, each non-empty and at most 20 MB. The runtime reads them before accepting the turn and copies them to `attachments/<sha256>/<name>` in the data directory (0700/0600). It records name, type, size and hash with the run (migration 0030). A saved conversation never depends on the original.
- **Model.** PNG, JPEG, GIF and WebP up to 5 MB are sent as images, recognized by content, not name. Every file is also named after the prompt with its stored path, for the agent's shell tool, and labeled as material rather than instructions. File contents are not put into the prompt. Later turns send the same images and names again. Each image counts as 6 KiB toward the context limit ([0011](0011-context-management.md)).
- **Refusals.** A missing, unreadable, empty, oversized or irregular file refuses the whole message before anything is saved or sent, naming the file but not its directory. So do attachments on an ephemeral run, a side question, a follow-up during a live run, an assignment or a hosted project agent turn. Resending a request ID with other files is a conflict.
- **Clients.** `--attach FILE` (repeatable) on a prompt, `resume`, `handoff`, `assistant chat` and `project chat`; `attachments` in a host bridge `start`. Only the local socket accepts host file paths. For a paired assistant's main chat, `host assistant --credential-file - chat --attach FILE ID MESSAGE` reads the file on the client and uploads its bytes. The paired client requests a saved copy by assistant, run and attachment index, never by a host path. Both ends must support uploads; do not retry an unsupported message as text only. `read conversation` lists `attachments: [{name, mime, size, path, image}]` per turn.
- **Desktop.** Every composer, including the menu bar's, takes files from its paperclip button, by dropping them on the composer or chat, and by pasting files or a copied image. They wait above the field, can be removed, and stay with their draft. A refused message returns with its files. Sent images appear in the transcript, other files as tiles; clicking previews them. A message still needs text. Steering stays text only.

Limits: the model must accept images; Callosum does not check, and an upstream that refuses shows as a failed reply. Turns of a project chat that run without tools (its checkout is busy) can see images but not open other files. Attachments are not deleted with anything yet, and a turn refused after the copy leaves unlisted content behind. Dropping from the Finder onto the menu bar panel does not work, because clicking elsewhere closes it.

## Proof

- [Paired upload tests](../../internal/hosted/uploads_test.go) cover disconnect, retries, revocation and integrity. `TestHostAssistantSendsAndReturnsAttachments` in the [CLI tests](../../cmd/callosum/hosted_assistant_test.go) sends two files to a loopback TLS host with a scripted provider, deletes the originals and fetches both saved copies by run ID and index.

- `go test ./internal/inference ./internal/runtime ./internal/hosted ./cmd/callosum -run 'Attach|Resend|Remote|Bridge'` covers upload by hash, sending, copies outliving the originals, replay on a later turn, refusals that save and send nothing, request conflicts, remote refusal, and the command and host paths. Providers are scripted; no live model was used.
- `swift test --package-path apps/desktop-old` covers sending, per-composer files, return after a refusal, pasted files and images, limits, and showing the kept copy.
- The running desktop app was checked with a scripted helper: transcript previews, the pending row, and the file chooser leaving the menu bar panel open.
