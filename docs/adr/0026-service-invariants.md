# Service invariants

## Background jobs belong to the runtime that starts them

A background job is an explicit user command, not model work or a detached worker. The starting manager owns its process group, observer, and settlement. Other managers sharing the data directory can inspect it and request a stop, but only the owner signals it. Closing the owner stops and reaps its jobs; if the owner dies before settlement, the process-group guard kills the group and the result is unknown. Never infer an exit status, resume, or retry: the effects may already have happened.

Jobs hold the workspace writer slot from acceptance through settlement. Another writer in that workspace is refused immediately rather than queued; work elsewhere can continue. Jobs use the runtime OS user's authority ([ADR 0011](0011-trusted-agents.md)), not a sandbox. They run literal arguments in the workspace with no shell or interactive input, and inherit the process environment except `SOMA_TOKEN`. Stopping a job does not undo its effects.

History keeps job metadata, not command lines or output. The managed files under `home/jobs/ID` hold both in plaintext until removed. Keep the first log segment and the two newest to bound storage without losing the beginning or end; report gaps explicitly.

## Remote authentication ends at command acceptance

The remote package authenticates requests and serializes command acceptance with credential revocation; it does not own work or streams. A live credential grants the runtime OS user's authority, not a permission tier. Revocation ends the credential's open requests and refuses new acceptance, but does not stop work already accepted. Hosts must keep that work independent of the request context. Receipt keys are scoped to the authenticated actor without rewriting local history. Credential names are not reused, so historical actors stay unambiguous.

A client trusts a certificate pin obtained out of band, not the first server it contacts. Plaintext is limited to loopback; a remote client sends its bearer token only after the pinned TLS handshake succeeds. Direct pairing discloses a token once and stores only a verifier. An invitation instead carries a short-lived, single-use secret so the receiving device gets its own credential over pinned TLS. Pending invitations live only in the issuing process.

## Managed hosts delegate supervision to systemd

Each personal runtime has its own Linux system account, private directory, root-readable credentials file, stable port, and service ([ADR 0013](0013-managed-hosting.md)). Provisioning runs only on administrator request and does not read conversations. It reserves identity before creating resources so a later invocation can resume an interrupted attempt without adopting unrelated accounts, directories, or files. Removing a Computer hub service definition leaves its identity and pairings intact for reinstall.
