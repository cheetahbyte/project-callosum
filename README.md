# Project Callosum

A local-first Go runtime for coding agents and persistent assistants. This repository contains the headless CLI, hosted APIs and Computer services.

## Quick start

Build with Go 1.27 or newer. To install the CLI in `~/.local/bin`, use `mise run cli:install` or `./scripts/install-cli.sh`.

```sh
go build ./cmd/callosum
./callosum soma connect https://soma.example
./callosum host serve
```

With the host running, use another shell in the same checkout.

```sh
./callosum 'Summarize the repo layout'
./callosum read conversations
./callosum resume ID 'Explain the runtime entry point'
```

Replace `ID` with a saved conversation ID. Running `./callosum` without arguments prints usage. Use `--ephemeral` for a standalone prompt.

## Key defaults

- **Data:** Chats and work history are stored in SQLite under `CALLOSUM_HOME` (default `~/.callosum`). Pass `--ephemeral` to skip saving history.
- **Trust:** Agents run with your OS user's access and no permission prompts ([ADR 0011](docs/adr/0011-trusted-agents.md)). Only run Callosum where you trust the model with that access.
- **Models:** Soma is the primary provider. Configure via `callosum soma connect`, `SOMA_URL`/`SOMA_TOKEN`, or `$CALLOSUM_HOME/config.toml`.

## License

Callosum, including the runtime, CLI, web application and [Axon](apps/axon/), is licensed under the [GNU Affero General Public License, version 3 only](LICENSE) (`AGPL-3.0-only`), with these exceptions:

- The public Go SDK (`client/`) and its supporting packages (`internal/hosted/transport/` and `internal/hosted/wire/`) are licensed under the [Apache License 2.0](client/LICENSE) (`Apache-2.0`). This does not extend to the host or runtime.
- Third-party materials retain their own licenses. See [NOTICE](NOTICE) for LunIcons usage and Pi and pi-subagents attribution.

## Documentation

- [CLI and workflows](docs/cli.md) · [Architecture](docs/architecture.md) · [Specifications](docs/specs/README.md) · [Decisions (ADRs)](docs/adr/)
- [Engineering guide](docs/engineering.md) · [Roadmap](docs/roadmap.md) · [Glossary](GLOSSARY.md)
- [Computers](docs/computers.md) · [Background services](docs/background-services.md) · [Managed hosting](docs/managed-hosting.md)
- [Go client](docs/go-client.md) · [Loopback JSON API](docs/web-api.md)
