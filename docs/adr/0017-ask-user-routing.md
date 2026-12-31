# Route user questions by admitted run and originating chat

Expose an opt-in tool on local interactive chat runs and their existing project assignments. Store the requesting run, originating chat, payload and single answer together in history. Assignment launch forwards only the established source identity; it does not interpret questions or schedule a new turn. A separate local client reads and answers using the same store. Only the original waiting tool consumes the result.

An ordinary local run can opt in the same way; its own conversation is the originating chat ([0007](../specs/0007-hosting-and-connectivity.md#proposed--public-go-client)).

Alternatively, the tool could finish the turn and enqueue a later continuation. That would survive a dead owner, but needs resumable tool batches and exactly-once continuation admission (including model and writer configuration). A process-local callback alone is simpler but loses the pending question on client reload and cannot admit a response from another client. The store-backed rendezvous preserves existing turn semantics and cancellation; it does not promise to revive a dead turn. Answer acceptance records the user's selection, not an acknowledgment that inference continued.
