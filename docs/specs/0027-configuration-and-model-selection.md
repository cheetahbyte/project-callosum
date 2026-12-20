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

Highest first: the request (a flag, a session command or an embedding caller's `Request.Model`), environment, project file, user file, built-in default. Each setting resolves on its own. The environment is a default like the files: the client passes its `SOMA_*` values to the runtime as defaults, and they are never written to a settings file or the history.

| Setting | Request | Environment | Project file | User file | Built-in |
| --- | --- | --- | --- | --- | --- |
| endpoint | – | `SOMA_URL` | never | `endpoint` | none (required) |
| upstream | – | `SOMA_UPSTREAM` | never | `upstream` | none (required) |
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

- `source` is `request`, `env`, `project`, `user` or `default`. File `status` is `loaded`, `absent` or, without a usable data directory or workspace, `unavailable` with the path `none`.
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
- With `default` no catalog request is made, so a run without an effort contacts Soma exactly as before.

### A saved conversation keeps its model

A conversation stays bound to its workspace, endpoint, upstream and model ([0009](0009-context-resume.md)), so its saved text is never sent elsewhere implicitly. For `resume ID "msg"` (including a follow-up), `ask` and `handoff`:

- A model that the environment or a configuration file chose, or that nothing chose, yields to the conversation's own model (`model_source=conversation`). Defaults pick the model of new conversations; changing them never strands or redirects an old one.
- For resume and ask, a model the request names (`--model`) must equal the conversation's. Otherwise the run is refused with exit 1 and `nothing was sent`, naming both models and, for `resume`, the handoff below.
- **Explicit switch:** `callosum --model M handoff ID "prompt"` starts the new conversation on model `M`. Only a model the request names does this; `SOMA_MODEL` and files do not. stderr shows `model_switch from="OLD"` after `handoff_of=`. The new conversation is bound to `M`; the source stays bound to its model and unchanged. The request holds the handoff record of [0025](0025-context-headroom-and-handoff.md): prompts, steering, the safe tool record and the latest answer, never tool arguments, results or file contents.
- Endpoint and upstream cannot change, for `resume` or `handoff`. To use another one, start a new conversation.
- Effort is not part of the binding: any run may use another effort.

### Interactive session

The session takes `--model` and `--effort` and changes them with commands. It decides nothing: it passes its choice with each turn and shows what the runtime reports.

- `/model` and `/effort` show the lines of `callosum config` for the session's choice, and say when the current conversation keeps its own model.
- `/model NAME` on a new conversation makes the next prompt start on `NAME`. With a current conversation, the next prompt starts a new conversation on `NAME` from a handoff record of the current one, which keeps its model; `/resume ID` returns to it. `/handoff PROMPT` can send that next prompt explicitly; without a pending `/model NAME`, it keeps the source model. `/new` or `/cd` before the prompt drops the pending handoff.
- `/effort LEVEL` sets the effort of later turns. A choice the runtime refuses (an unknown effort, a refused file) changes nothing and gives the line back. Both commands wait until nothing is in flight.

### Runtime

`internal/runtime` owns the contract. `Options.Environment` supplies the client's environment defaults; `Request.Model` carries what the request itself chooses, and every blank field is resolved. `Runtime.Settings` is the redacted view. `Run` emits `EventSettings`, refuses with `RefusedEffort` or `RefusedModel` before anything is recorded or sent, and reports `Accepted.SwitchedFrom` for a handoff that switched. It builds on `internal/config` (`Load`, `Effective.KeepModel`, `Require`), `inference.CheckEffort` and `history.Store.BoundModel` with `Options.HandoffModel`. `cmd/callosum` parses flags, passes the process environment as defaults and formats lines; `internal/terminal` collects the session's choice.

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
- [x] **Saved conversations.** After the project default or `SOMA_MODEL` changes, `resume` and `handoff` still use the conversation's model. `--model` naming another model is refused with zero requests. `--model M handoff` sends the handoff record to `M`, reports the switch, binds the new conversation to `M` and leaves the source continuing on its own model.
- [x] **Runtime.** The same precedence, file refusals, saved-model rule, required settings, effort refusal and redaction pass on `internal/runtime` without a command, a terminal or a child process.
- [x] **Session.** `/model`, `/model NAME` and `/effort LEVEL` reach the provider through the session's transport, including the handoff of a current conversation.

## Non-goals

- Model lists or a catalog browser, login, and per-agent or per-role models.
- Workspace switching (`/cd`) and a `--workspace` flag; skills.
- Timeouts, context limits or retention in files. Writing a settings file from a client.
- Storing the effort in history, switching the model inside a conversation, and changing endpoint or upstream of saved history.
- Caching the catalog. Each run with an effort makes one catalog request.

## Decisions

Resolved by the user's direction: real `--model` and `--effort`, TOML defaults with the engineering guide's precedence, redacted inspection with sources, no project-controlled credentials, endpoint or privilege, the same target on resume, switching only explicitly through a new conversation, no silently ignored effort, and policy in a reusable runtime rather than the command. Choices the direction left open:

1. **Project keys are an allow-list of two.** Upstream is excluded with endpoint because it selects the provider that receives the data. An unknown key refuses the file rather than being skipped, so a typo or an attempted elevation is visible.
2. **Project file location** is `.callosum/config.toml` in the working directory only, matching how history and guidance identify a workspace.
3. **Fail closed on effort.** Soma accepts any level and adapts it, so the only way not to ignore an effort silently is to check the catalog first. An unlisted model is refused rather than assumed to support every level; `--effort default` is the way out.
4. **Defaults yield to a saved conversation; a request does not.** A file or environment default is a standing preference for new work, so applying it to an old conversation would either strand it or redirect it. A model named for this request that differs is a conflict the user must resolve. The first version also held `SOMA_MODEL` against the conversation; the user's direction made the environment a default.
5. **Only a requested model on a handoff switches.** An environment variable may be left over from another task; the flag or `/model NAME` is the user's act on the request that sends the record. This narrows decision 4 of [0025](0025-context-headroom-and-handoff.md), which refused every model change.
6. **No catalog cache**, so that ephemeral runs and `config` write nothing.
7. **TOML parser:** `github.com/BurntSushi/toml` v1.6.0, an established library, rather than a hand-written parser.

Proof: [precedence, file refusals, saved-model rule, required settings and redaction](../../internal/config/config_test.go); [effort on every request and the catalog check](../../internal/inference/effort_test.go); [handoff model switch in the store](../../internal/history/handoff_test.go) (`TestHandoffSwitchesModelOnlyWhenAllowed`); [the runtime contract without a client](../../internal/runtime/settings_test.go); [the session commands](../../internal/terminal/settings_test.go); [command and session behavior against a loopback provider](../../cmd/callosum/settings_test.go).
