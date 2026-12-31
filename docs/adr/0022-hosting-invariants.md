# Keep hosted work independent of client connections

The host owns accepted work: runs derive their lifetime from the host and their run deadline, not from an HTTP request. A complete job submission can finish admission after its client disconnects. Clients resolve uncertain starts by resending the same request ID, not by starting new work; paired credentials have separate request-ID scopes.

Observers pull from bounded in-memory replay windows rather than blocking execution. A snapshot replaces client state when replay is unavailable; durable hosts reconstruct snapshots from work history after restart without replaying events or contacting a model. Recovery records the outcome of abandoned work rather than rerunning it, and leaves work that is still live in another process to its owner.

The private Unix socket uses filesystem authorization and alone exposes credential administration, local path inputs, and background job submission. Paired clients authenticate on an opt-in network listener; a path on one machine is not a file reference on another. Revocation is ordered against command acceptance: it ends the client's access without undoing accepted runs. Soma sign-in and integration tests are revocable attempts; waiting on external services stays outside the admission lock so a slow service cannot hold up revocation.
