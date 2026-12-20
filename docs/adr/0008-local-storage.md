# Keep installation state in one SQLite database

Standalone and hosted deployments use the same embedded store to avoid a mandatory database server and cross-database transactions. Store current state directly alongside append-only historical records. Update them in one transaction where they must agree, rather than replaying history to reconstruct current state.

Use FTS5 for textual search. Keep references and metadata in SQLite for large attachments, images, artifacts and tool outputs stored in managed files. Use content addressing where deduplication pays off. Reconsider SQLite’s single-writer constraint only if measured contention warrants it.
