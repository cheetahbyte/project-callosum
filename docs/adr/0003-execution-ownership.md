# Exactly one runtime owns each active execution

Several clients can direct an execution and several computers can perform its actions, but exactly one runtime decides its lifecycle. This gives conflicting instructions a single place to be resolved without coordinating ownership across runtimes.

Disconnecting a client does not cancel work while the runtime remains alive. Quitting an application that embeds the only running runtime ends that runtime; continued execution requires a living owner. A lost connection alone proves neither termination nor permission to take over.
