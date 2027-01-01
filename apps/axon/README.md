# Axon TUI

Axon TUI is the terminal interface for [Callosum](../../README.md). The command is `axon`. Callosum runs the agent, its tools and its saved conversations; Axon shows them and takes your input.

There is no other engine. If the Callosum host can't start, Axon explains why and exits.

## Install

[Install with Homebrew](../../docs/homebrew.md) to get Axon TUI and Callosum together.

To build from a checkout, use Go 1.27 or later. From the repository root:

```sh
go build -o ./callosum ./cmd/callosum
(cd apps/axon && go build -o ../../axon-dev ./cmd/axon)
```

Put `callosum` on your `PATH`. Axon finds it there and nowhere else. Axon runs on macOS and Linux.

Optional programs: [fd](https://github.com/sharkdp/fd) for `@` file completion that respects `.gitignore`, and the GitHub CLI (`gh`) to show pull requests in the status line.

## First run

1. Connect Callosum to your Soma server. Replace the URL with yours:

   ```sh
   callosum soma connect https://soma.example
   ```

2. Start Axon in a project you trust:

   ```sh
   axon
   ```

The agent can run commands and change files as your user, without asking first.

Use `axon -c` to continue the latest conversation in the directory. Quitting leaves accepted work running on the host and prints a resume command.

For a prompt without the interface, use [`callosum`](../../docs/cli.md#headless-commands).

## Documentation

- [Interface](docs/interface.md): layout, keys, files, images and rendering.
- [Commands](docs/commands.md): command line and slash commands.
- [Sessions on Callosum](docs/callosum.md): hosts, input during a run, saved results and known gaps.
- [Configuration](docs/configuration.md): settings and files.
- [Tools](docs/tools.md): web search and fetch, tool calls and run summaries on screen.
- [MCP servers and skills](docs/extending.md): configuration, sign-in and probes.
- [Design](docs/designs/axon.md): how the client is built.
- [Import provenance](IMPORT.md): where this code came from.

## Coming from native Axon

Axon no longer contains its own agent engine. It doesn't read, migrate or change old session logs. To open them, or to use `axon ask`, `axon rpc` and the other [removed commands](docs/commands.md#removed-commands), keep a legacy Axon binary.

## Development checks

Run `./scripts/check.sh` from `apps/axon` to check formatting, vet, build and run the unit tests.

`./scripts/check.sh --affected` selects packages changed against `HEAD` and the packages that depend on them. Anything it can't map falls back to the full check. In this repository Git reports tracked changes relative to the repository root, so a modified tracked file currently causes that fallback.

Run `go run ./scripts/welcome-preview` to see the start screen without a session.

Use `t.Parallel()` for isolated unit tests. Synchronize on observable events instead of fixed sleeps.

## License

[GNU Affero General Public License, version 3 only](../../LICENSE) (`AGPL-3.0-only`). Third-party materials retain their own licenses.
