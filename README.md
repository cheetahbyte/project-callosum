# Project Callosum

A local-first runtime for coding agents and persistent assistants, built in Go with a Mac app, iPhone companion and CLI.

## Quick start

**Mac app:** `mise run dev` builds and opens it; `mise run desktop:install` installs `/Applications/Callosum.app`. Requires Go 1.27+, Rust (rustup) and Xcode with the macOS 27 SDK. Connect Soma in **Settings → Account**. See [apps/desktop](apps/desktop/README.md).

**CLI:** `mise run cli:install` (or `./scripts/install-cli.sh`) installs `~/.local/bin/callosum` on macOS or Linux. Or build locally:

```sh
go build ./cmd/callosum
./callosum soma connect https://soma.example
./callosum 'Summarize the repo layout'
```

Run `./callosum` with no prompt on a terminal for an interactive session, `./callosum resume` to continue saved chats, and `./callosum --help` for all commands.

**Website:** `mise run website:dev` ([apps/website](apps/website/README.md)).

## Key defaults

- **Data:** Chats and work history are stored in SQLite under `CALLOSUM_HOME` (default `~/.callosum`). Pass `--ephemeral` to skip saving history.
- **Trust:** Agents run with your OS user's access and no permission prompts ([ADR 0011](docs/adr/0011-trusted-agents.md)). Only run Callosum where you trust the model with that access.
- **Models:** Soma is the primary provider. Configure via `callosum soma connect`, `SOMA_URL`/`SOMA_TOKEN`, or `$CALLOSUM_HOME/config.toml`.

## Documentation

- [CLI and workflows](docs/cli.md) · [Architecture](docs/architecture.md) · [Specifications](docs/specs/README.md) · [Decisions (ADRs)](docs/adr/)
- [Engineering guide](docs/engineering.md) · [Roadmap](docs/roadmap.md) · [Glossary](GLOSSARY.md) · [Experiments](experiments/README.md)
- [Computers](docs/computers.md) · [Background services](docs/background-services.md) · [Managed hosting](docs/managed-hosting.md)
- [Mac app](apps/desktop/README.md) · [iPhone app](apps/ios/README.md) · [Website](apps/website/README.md)
