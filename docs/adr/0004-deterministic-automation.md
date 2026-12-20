# Run specified actions without reinterpreting them

An agent can arrange an automation without becoming its executor. When a schedule or webhook triggers a specified action, the runtime applies the relevant permissions and performs that action directly. Calling a model each time would make a fixed instruction depend on model availability and interpretation.

For example, “run the tests nightly and investigate failures” needs no model on a passing night. The investigation, when necessary, is agentic work. Deterministic dispatch does not imply that an external command always produces the same result or is safe to retry.
