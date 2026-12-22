# 0027 — Configuration, model and reasoning effort

**Status:** Accepted; implemented · **Issue:** [#3](https://github.com/cheetahbyte/project-callosum/issues/3) · **Milestone:** M6 · Everyday use (P1 "Make configuration, cwd and skills first-class")

Until now a run needed four environment variables and could not choose a reasoning effort. This spec adds defaults in files, `--model` and `--effort`, one precedence rule, and a view of what is in effect and why. A project can suggest a model and an effort but never where data goes or which credential is used. The headless runtime owns all of it, so the one-shot command, the interactive terminal and an embedding Go caller get the same decisions. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 and acceptance scenario 3), [engineering guide](../engineering.md) (precedence), [trusted agents](../adr/0011-trusted-agents.md), [runtime ownership](../engineering.md#runtime-ownership), [context headroom and handoff](0025-context-headroom-and-handoff.md).

## Evidence

- **Axon** (`b2a3713`, `docs/configuration.md`): one user `settings.json` under `$AXON_HOME` with `defaultModel` and `defaultThinking`; `/model` switches in a session; a handoff keeps model and thinking level. It has no project-level model setting.
- **Soma** (pinned `d96eef20e169`): a request carries `thinking`, one of `off`, `minimal`, `low`, `medium`, `high`, `xhigh` (`pkg/soma/provider.go`, `pkg/wire/wire.go`). The upstream adapter maps a level the model does not support to the nearest one, and sends nothing for a model that does not reason or a level mapped to an empty value, without reporting either (`pkg/config/thinking.go`: `Level`, `WireEffort`). `GET /v1/info?upstream=U` lists each model's supported levels (`pkg/server/server.go`). The pinned client's own catalog fetch writes a cache file below its configuration root (`pkg/client/client.go`: `fetchAndCacheInfo`), so Callosum does not use it.

## Contract

```sh
callosum [--model M] [--effort E] [WORK FLAGS] "prompt"      # also resume ID "msg", handoff, ask, --ephemeral
callosum [--model M] [--effort E] config
callosum [--model M] [--effort E]                             # interactive session: /model, /model NAME, /effort [LEVEL]
```

### Settings and precedence

Highest first: the request (a flag, a session command or an embedding caller's `Request.Model`), environment, project file, user file, the Soma account of a connection, built-in default. Each setting resolves on its own. The environment is a default like the files: the client passes its `SOMA_*` values to the runtime as defaults, and they are never written to a settings file or the history.

A Soma connection made by [device sign-in](0072-managed-hosting.md) ranks between the request and the environment, with source `connection`. It supplies the endpoint and token together, and the upstream, model and effort chosen for it.

The preferences of that connection's Soma account (`GET /v1/preferences`) rank just above the built-in default, with source `account`. The account's model applies only with its upstream, and its effort only with its model, unless it names no model. New work reads them, waiting at most three seconds, and otherwise uses the last known ones, kept in `soma-account.json`. Offline views such as `config` use that copy; an ephemeral run does not write it. Continuations, side questions and handoffs keep their saved target. A manually configured token does not use account preferences.

 The runtime keeps it in `soma.json` in its data directory, private to the OS user; it is not a settings file and is not edited by hand.

| Setting | Request | Environment | Project file | User file | Built-in |
| --- | --- | --- | --- | --- | --- |
| endpoint | – | `SOMA_URL` | never | `endpoint` | none (required) |
| upstream | `--upstream` | `SOMA_UPSTREAM` | never | `upstream` | none (required) |
| model | `--model` | `SOMA_MODEL` | `model` | `model` | none (required) |
| effort | `--effort` | `CALLOSUM_EFFORT` | `effort` | `effort` | `default` |
| token | never | `SOMA_TOKEN` | never | never | none (required) |

- **User file:** `$CALLOSUM_HOME/config.toml`, by default `~/.callosum/config.toml`. Without a known home directory there is none. A relative `CALLOSUM_HOME` is an error.
- **Workspace and project file:** the workspace is the working directory with symlinks resolved, as for history and [project guidance](0024-project-guidance.md). The project file is `.callosum/config.toml` in exactly that directory. Parent directories and repository roots are never searched.
- **A project file may set only `model` and `effort`.** Any other key, including `endpoint`, `upstream` and `token`, refuses the file. A project file is not trusted: an agent run can change it, so every run reports the model, the effort and their sources.
- **Files** are flat TOML with string values, at most 65536 bytes, regular files only (a symlink is refused). An unknown key, a wrong type, an invalid effort, a blank value or a control character refuses the file. A refused file is an error (exit 2), never skipped. Messages name the file, the line and the setting, never a value or file content.
- **Effort** is `default`, `off`, `minimal`, `low`, `medium`, `high` or `xhigh`. `default` sends no effort and leaves the upstream's own default; a layer can name it to hide an effort set below it.
- A blank environment value is unset. `--model` and `--effort` are usage errors (exit 2) on commands that send no model request (`steer`, `history`, `resume` listing, showing and `--context`).

### Effective configuration

`callosum config` prints, on stdout, exactly these lines in this order, contacts nothing, opens no history and writes nothing:

```text
workspace="/work/project"
user_config="/home/u/.callosum/config.toml" status=loaded
project_config="/work/project/.callosum/config.toml" status=absent
endpoint="https://soma.example" source=env
upstream="deepseek" source=user
model="deepseek-chat" source=project
effort=high source=request
token=set source=env
```

- `source` is `request`, `connection`, `env`, `project`, `user`, `account` or `default`. File `status` is `loaded`, `absent` or, without a usable data directory or workspace, `unavailable` with the path `none`.
- Values are Go-quoted strings; an unset one is the bare word `unset` with `source=default`. `effort` is always a bare word.
- The token is shown only as `set` or `unset`. An endpoint that does not parse, or carries user information, a query or a fragment, is shown as `endpoint=redacted`.
- It accepts `--model` and `--effort` to preview them, and no other flag. It does not apply the saved-conversation rule below, which depends on the conversation.
- Exit 0 even when required settings are unset; exit 2 with a message on stderr and no stdout for a refused file or value.

Every run reports its settings as a typed event before it is accepted; the one-shot command prints it on stderr as one line:

```text
settings endpoint_source=env upstream="deepseek" upstream_source=user model="deepseek-chat" model_source=project effort=high effort_source=request
```

Here `model_source` may also be `conversation` (below).

### Reasoning effort is applied or refused

- A configured effort is sent as `thinking` with every model request of the run, including the requests of its delegated children. With `default` no effort is sent.
- Before a run with an effort is accepted, Callosum asks Soma for the upstream's model catalog (one `GET /v1/info`, token as bearer header, no redirects, bounded to 10 s and 4 MiB; nothing is cached or written). The run is refused, with exit 1 and `nothing was sent`, when the model does not list that effort (the message lists what it supports), when the model does not reason and the effort is not `off`, when Soma would send no effort for that level, when the catalog does not list the model, or when the catalog cannot be read. The refusal names `--effort default`. Nothing is accepted, saved or sent to a model.
- With `default` no catalog request is made, so a run without an effort contacts Soma exactly as before, except that new work on a connection reads the account preferences.

### Model choices between turns

[0044](0044-turn-models.md) supersedes the original model lock. A continuation uses the same workspace and endpoint. Unless explicitly selected, upstream, model and reasoning effort come from the latest main turn, even when a file or environment default has changed. Explicit targets receive the conversation context. The accepted run keeps its target and earlier runs retain theirs. A handoff is a separate command, not the mechanism for switching models. Effort can be chosen independently.

### Interactive session

The session passes its explicit upstream, model and effort choices to the runtime.

- `/model` and `/effort` show the lines of `callosum config` for the session's choice, and say when the current conversation keeps its own model.
- `/model [UPSTREAM/]NAME` selects the next turn without leaving the conversation. Only `/handoff PROMPT` requests a handoff.
- `/effort LEVEL` sets the effort of later turns. A choice the runtime refuses (an unknown effort, a refused file) changes nothing and gives the line back. Both commands wait until nothing is in flight.

### Runtime

`internal/runtime` owns resolution, validation and admission. `Options.Environment` supplies defaults, `Request.Model` carries explicit choices and `Runtime.Settings` returns the redacted view.

## Progress and failure

- Exit 2, before anything is opened or sent: a refused configuration file or value, an unknown effort, a missing endpoint, token, upstream or model (the message names the variable and the alternatives).
- Exit 1 with `nothing was sent`: an effort that cannot be verified or is not supported; a model that differs from the saved conversation's.
- `config` never fails for unset settings.

## Acceptance cases

A scripted loopback Soma provider with a catalog, temporary homes and workspaces, real child processes for the command; no live model.

- [x] **Precedence reaches the provider.** With a user model and effort and a project effort, the provider receives the user model with the project effort; environment values replace both; `--model` and `--effort` replace those, for ephemeral and durable runs. Each run makes one catalog request and reports its settings and sources; `history` shows the model. `--effort default` sends no effort and makes no catalog request.
- [x] **No silent effort.** An unlisted level, a non-reasoning model, a level Soma maps to nothing, a model missing from the catalog and an unreadable, rejected or redirecting catalog are refused with zero inference requests and nothing saved, from the command line and from a file. The credential goes only to the endpoint as a bearer header and no server text is shown.
- [x] **Project limits.** A project file setting an endpoint, upstream, token or unknown key is refused for durable and ephemeral runs and for `config`, with no request and no value shown.
- [x] **Inspection.** `config` prints the exact lines above with sources; with nothing configured every value is `unset` or `default`; a token and an endpoint with embedded credentials never appear; an invalid file exits 2; nothing is contacted and nothing is written to the home directory.
- [x] **Saved conversations.** Switch upstream and model explicitly, resume after restart, preserve prior run targets and refuse changing endpoint.
- [x] **Runtime.** The same precedence, file refusals, saved-model rule, required settings, effort refusal and redaction pass on `internal/runtime` without a command, a terminal or a child process.
- [x] **Session.** `/model` and `/effort` reach the next turn without a handoff.

## Non-goals

- Model lists or a catalog browser, login, and per-agent or per-role models.
- Workspace switching (`/cd`) and a `--workspace` flag; skills.
- Timeouts, context limits or retention in files. Writing a settings file from a client.
- Changing the endpoint of saved history.
- Caching the catalog. Each run with an effort makes one catalog request.

## Decisions

The original configuration choices below are subject to [0044](0044-turn-models.md).

1. **Project keys are an allow-list of two.** Upstream is excluded with endpoint because it selects the provider that receives the data. An unknown key refuses the file rather than being skipped, so a typo or an attempted elevation is visible.
2. **Project file location** is `.callosum/config.toml` in the working directory only, matching how history and guidance identify a workspace.
3. **Fail closed on effort.** Soma accepts any level and adapts it, so the only way not to ignore an effort silently is to check the catalog first. An unlisted model is refused rather than assumed to support every level; `--effort default` is the way out.
4. **Defaults yield to saved targets.** Only explicit choices change the next turn of an existing conversation.
5. **Superseded by [0044](0044-turn-models.md).** A handoff is no longer required to change models.
6. **No catalog cache**, so that ephemeral runs and `config` write nothing.
7. **TOML parser:** `github.com/BurntSushi/toml` v1.6.0, an established library, rather than a hand-written parser.

Proof: [precedence, file refusals, saved-model rule, required settings and redaction](../../internal/config/config_test.go); [effort on every request and the catalog check](../../internal/inference/effort_test.go); [handoff model switch in the store](../../internal/history/handoff_test.go) (`TestHandoffSwitchesModelOnlyWhenAllowed`); [the runtime contract without a client](../../internal/runtime/settings_test.go); [the session commands](../../internal/terminal/settings_test.go); [command and session behavior against a loopback provider](../../cmd/callosum/settings_test.go).
