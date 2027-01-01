# Axon

Axon is licensed under the [GNU Affero General Public License, version 3 only](../../LICENSE) (`AGPL-3.0-only`). Third-party materials retain their own licenses.

`axon` is a terminal coding agent written in Go. It is one small binary that stays quiet while it waits for you: no timers, no polling, and no cache-warming requests. It connects to a Soma server for model access.

## Install

You need Go 1.27 or later and read access to the repository. Because the repository is private, tell Go to fetch it directly over SSH:

```sh
go env -w GOPRIVATE=github.com/cheetahbyte/axon
git config --global url."git@github.com:".insteadOf "https://github.com/"
go install -ldflags="-s -w" github.com/cheetahbyte/axon/cmd/axon@latest
```

The binary goes to `$(go env GOPATH)/bin` unless `GOBIN` is set; put that directory on your `PATH`. Run `axon update` to install the latest commit later.

In a checkout, build with `go build -ldflags="-s -w" -o axon ./cmd/axon`. To check the code, run `./scripts/check.sh`.

For the `grep` and `find` tools, install [ripgrep](https://github.com/BurntSushi/ripgrep) and [fd](https://github.com/sharkdp/fd), or [fsearch](docs/tools.md#search-with-fsearch).

## First run

Replace `SOMA_URL` with the URL of your Soma server:

```sh
axon login SOMA_URL
```

Sign in in your browser or enter a token when prompted. Then choose a model from the server's list. Run `axon` in your project directory. To run one prompt without the interface, use `axon ask "summarize this repository"`.

Axon discovers providers and models from Soma. You don't need a local `models.json`. See [Providers and models](docs/configuration.md#providers-and-models) for scripted login and model discovery.

## Documentation

- [Interface](docs/interface.md): screen layout, keyboard shortcuts, files, and images.
- [Commands](docs/commands.md): slash commands, command-line options, `axon rpc`, `axon guest`, and `axon attach`.
- [Tools](docs/tools.md): built-in tools, indexed search, output limits, and resource budgets.
- [Configuration](docs/configuration.md): settings, Soma login, stored files, and context management.
- [Extend Axon](docs/extending.md): MCP, codemode, hooks, skills, prompt templates, subagents, checks, and scope controls.

## Development checks

Run `./scripts/check.sh` to check formatting, run vet, build, and run unit tests. Go commands use their normal caches. The end-to-end suite and its test-only binary hooks have been removed.

For iteration, run `./scripts/check.sh --affected`. It examines staged, unstaged, and untracked changes against `HEAD`, including deleted and renamed paths. It prints the selected packages or the reason for a full-suite fallback. Already committed changes aren't included; a clean tree selects nothing.

Documentation-only changes to `README.md`, `CHANGELOG.md`, and Markdown under `docs/` skip Go checks. Go changes select their packages and reverse dependencies, including test imports. Dependency, check-runner, embedded-prompt, and other non-Go changes run the full check. Uncertain package discovery also falls back to the full check.

Keep using `./scripts/check.sh` or `./scripts/check.sh --full` before commits and in CI. The automatic completion gate remains unchanged and still runs the full check.

Use `t.Parallel()` for isolated unit tests. Synchronize on observable events instead of fixed sleeps.

## Evaluate skills

Run `go run ./scripts/skillbench` to validate the example without calling a model. [Skillbench](scripts/skillbench/README.md) measures skill reads, false triggers, and answer quality with and without a skill. You can compare a proposed description without editing the skill.

## Benchmark historical changes

[HistoryBench](scripts/historybench/README.md) compares models on 25 historical tasks across Go, Swift, Rust, and web development. Run `go run ./scripts/historybench` to list the tasks. Read the isolation requirements before running live models.

## Benchmark agent repairs

To compare models on the same repairs, see [model comparisons](scripts/agentbench/README.md).

Run `go run ./scripts/agentbench` from the repository root to verify 20 seeded bugs without calling a model. The runner needs Git history through `126da1d`, `tar`, and the Go dependencies for that revision. It checks that each clean package passes and each bug fails a unit test.

To measure a live model, replace `PROVIDER/MODEL` with a configured model ID. This sends private source to your provider and can incur charges. Agents and generated Go code run with your permissions. Temporary directories aren't a sandbox.

```sh
go build -o ./axon ./cmd/axon
go run ./scripts/agentbench -task head -label axon-baseline -- \
  "$PWD/axon" ask --json --model PROVIDER/MODEL > baseline.jsonl
```

Remove `-task head` to run all tasks. Each invocation gets a fresh source copy and a prompt on stdin. The command must exit successfully within five minutes (override with `-timeout`). The runner copies only the requested file back into a clean tree and reruns the package tests. It exits nonzero if any repair fails.

For another harness, replace the command after `--` with an executable on `PATH` or an absolute path. Keep the model and effort fixed. Compare pass counts first, then `wall_ms` on tasks both solved. Timing includes agent startup and excludes setup and grading. Each JSON line includes the task, label, status, and time. Commands that emit `axon ask --json` fields also report usage, requests, tool calls, reads, and session ID when available. These are single-file repairs with visible tests, not a measure of feature development.
