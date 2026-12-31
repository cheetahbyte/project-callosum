# Preserve history without holding database transactions across work

Accept the conversation, run and user message atomically before inference, and commit settlement before releasing ownership. Use an OS advisory lock to exclude concurrent owners across processes without keeping a SQLite transaction open or guessing when a PID has expired. On platforms without supported locks, refuse durable turns rather than risk concurrent owners.

Reconstruct from stored facts without writing. Recovery appends a disposition instead of rewriting outcomes or operations, so later readers can distinguish what the owner recorded from what recovery inferred. Keep work metadata separate from retained transcript payloads: inspecting what a run did should not reveal prompts, tool arguments, commands or results. See [connected work history](0005-connected-work-history.md).

Serialize steering acceptance with model-request recording, operation intent and finalization. Record delivery and its request together; refuse new operation intents and defer finalization while steering is pending so a reply based on the old objective cannot complete the revised work. Derive a queued message’s held state from the run it waits on rather than persisting a second state that can disagree with the run’s outcome.

Keep required legacy grant columns and foreign-key rows without reintroducing grants ([trusted agents](0011-trusted-agents.md)). New run rows use an empty granter to distinguish storage placeholders from old grants; new job rows record that the runtime’s default allowed the work.
