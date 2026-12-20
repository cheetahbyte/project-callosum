# Share the run lifecycle, not the implementation

Deterministic work and agentic executions can invoke one another. Both need an owning runtime, permissions, progress, failure reporting and cancellation, so give them one explicit lifecycle rather than inferring state from transcripts or requiring an agent for every run.

A run waiting for input or a computer must be distinguishable from one actively working. Once cancellation is accepted, admit no new actions. Distinguish stopping from stopped and report unresolved external effects separately: stopping a run cannot undo an accepted deployment.

This extends [execution ownership](0003-execution-ownership.md) to all runs without mandating a workflow language or fixing the exact set of states.
