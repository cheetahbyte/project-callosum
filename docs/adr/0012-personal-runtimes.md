# Keep each runtime personal

A runtime serves one person. One person may use several runtimes, each with its own assistants, conversations, projects, credentials and history. Pairing another client gives it access to the same person's work, not a separate user account.

[Agents run native commands](0011-trusted-agents.md). Filtering database rows by user would not separate their files or processes. A multi-user installation must separate execution authority as well as [stored state](0008-local-storage.md).
