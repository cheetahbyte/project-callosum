# Select context without rewriting work history

An execution can summarize, select and recall material for future requests without changing the records of what happened. Keeping those records linked lets us trace a change to its instruction even after the agent has excluded the original evidence from context. Retention and explicit deletion are separate policies; permanent storage of every payload is not required.

A branch can reuse a historical workspace state but cannot undo external actions. We adopt DeltaDB’s idea of connected history without requiring a single event store or distributed CRDTs. Revisit replication only if independent writers must edit replicas concurrently.
