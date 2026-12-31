# Commands translate requests without taking ownership of work

The CLI parses inputs and renders results; the runtime owns validation of work, admission, deduplication, execution, and recovery. Scheduled automation follows that split without loading model configuration; see [deterministic automation](0004-deterministic-automation.md).

## Host and client lifetimes

A saved chat client submits once and observes. Disconnecting does not cancel the run; an explicit interrupt requests cancellation even if admission is still in flight. The desktop bridge is narrower: it performs one operation, and only its explicit cancel operation cancels work. Observation never starts a host. If the host is absent at the start of observation, report it immediately; if an established observation drops, briefly wait for the host to return. Retrying an uncertain bridge mutation requires the original request and request ID. See [background chats](0019-background-chats.md).

Where the desktop explicitly ensures a private runtime, the existing socket lock decides which launch wins, and the client waits for a successful handshake before submitting. The host must outlive the launching command without inheriting its streams: retaining the bridge output pipe would keep the caller waiting for EOF. A managed service must not compete with a foreground host for the same socket, or claim it can take over that host’s runs. Keep a package manager’s executable symlink in the service definition so future launches follow upgrades.

## Machine output is a contract

The bridge reads one JSON request from stdin and emits versioned NDJSON on stdout, including usage failures; stderr is outside the contract. Exit 0 means the operation succeeded; exit 1 accompanies an error line. CLI syntax errors use the static grammar rather than raw parser diagnostics, which can include private arguments.
