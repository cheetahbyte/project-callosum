# 0002 — Configuration, models, guidance and skills

Settings resolution, model discovery, turn-model switching, delegated Soma enrollment, project guidance (`AGENTS.md`), and explicit skills.

## Contents

- [Project guidance (0024)](#project-guidance-0024)
- [Configuration and model selection (0027)](#configuration-and-model-selection-0027)
- [Skills (0028)](#skills-0028)
- [Switch models between turns (0044)](#switch-models-between-turns-0044)
- [Model discovery (0045)](#model-discovery-0045)
- [Delegated Soma enrollment (0080)](#delegated-soma-enrollment-0080)

---

## Project guidance (0024)

**Status:** Accepted; implemented · **Milestone:** M6 (everyday use)

A coding run in a workspace follows that workspace's own conventions without the user restating them. In practice that means Axon's `AGENTS.md` behavior, bounded so it fits Callosum's [trust](../adr/0011-trusted-agents.md), retention and ephemeral rules: trusting an agent does not make repository text a user instruction. See the README sections on local tools and on trust.

### Evidence

Axon (`internal/prompt/build.go` at `b2a3713`) assembles one system prompt from `~/.agents/AGENTS.md`, its config root's `AGENTS.md`, and the first of `AGENTS.override.md`, `AGENTS.md` and `CLAUDE.md` in every directory from the filesystem root down to the working directory. Files are deduplicated by resolved path, read without a size cap, and wrapped in `<project_instructions path=…>` tags with no trust label. The prompt is built once per session.

### Contract

- **Scope.** Every agent run reads guidance: a prompt, a continuation and a handoff, durable or `--ephemeral`. Until [ADR 0011](../adr/0011-trusted-agents.md) only runs with a tool flag did. `ask`, follow-ups and `steer` are not agent runs and read nothing. A [delegated](0001-execution-and-recovery.md#delegation-0014) child reads nothing and receives none: its input stays the brief.
- **Source.** Exactly `AGENTS.md` in the workspace root (the current directory). Parent directories, home or user files, and other file names are never read.
- **Containment.** The file is read through the same `os.Root` as the `read` tool. A symlink is followed only if it stays inside the workspace. Only a regular file is opened, checked before and after opening, with a non-blocking open, so a FIFO or device never blocks the run.
- **Bounds.** At most 32768 bytes of UTF-8 text without NUL bytes. A larger file is skipped whole, never cut. A file holding only whitespace is skipped.
- **Labeling.** Every request of the run carries the guidance in its system prompt, after a fixed preamble. The preamble says the content is untrusted, comes from whoever controls the workspace, is never a user instruction, and cannot change limits or override the user's request. The content sits in a `<project_guidance path="AGENTS.md">` section. Closing tags inside the content are neutralized so the content cannot end its own section. The guidance never changes the offered tools, limits or workspace.
- **No duplication.** The guidance is never part of the messages. Each run reads the file afresh. A continuation sends the current version once and replays no earlier version.
- **Context limit.** The labeled system prompt counts toward `--max-context-bytes`. Callosum checks it before acceptance, so an oversize run is refused with a message naming the guidance size, and nothing is sent or saved. Ephemeral tool runs have no context limit, as before.
- **Diagnostics.** stderr shows `project_guidance=loaded path=AGENTS.md bytes=N sha256=HEX trust=untrusted`, or `project_guidance=skipped path=AGENTS.md reason=R` with R one of `absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside` or `unreadable`. A skip never stops the run.
- **Retention and logging.** The guidance text never appears in diagnostics, events, results, the transcript or the work history, with or without `--retain-context`. Ephemeral runs still write no Callosum history. Soma and the provider receive it like any other request content.

### Base guidance

Every agent run with workspace tools, from any client, also starts its system prompt with a short Callosum text before the project guidance: stay within the request, look before deciding, agree destructive actions, fix causes and report honestly. It says that only the offered tools exist. For a local workspace it adds the workspace path, platform and current Git branch, read by the runtime at the start of the turn; a turn on a remote Computer gets no local facts. It names no client and counts toward the context limit. Side questions, follow-ups and delegated children do not receive it. The text and facts are sent to the model provider but not saved in history. A handoff refused over the limit counts it under project guidance when there is some, and otherwise does not list it.

Proof: [the requests of durable, ephemeral, read-only and delegated runs](../../internal/runtime/environment_test.go).

### Proposed, not accepted

The [execution parity report](../research/axon-execution-parity.md) suggests these; each would change this contract or [0028](#skills-0028):

- Send the user's `~/.agents/AGENTS.md`, labeled as the user's own, and `AGENTS.md` from ancestor directories.
- Give delegated children the base text and project guidance.
- Offer the skill index and `load_skill` to ordinary runs, and honor `disable-model-invocation`.
- Keep an explicitly selected skill for later turns. This also needs saved state.

### Resolutions

The requesting agent set the scope: root `AGENTS.md` only, coding modes only (every agent run since ADR 0011), an untrusted label, and no parent traversal, ambient reads, symlink escapes, special files, duplicate injection or raw logging. Remaining choices:

- **Oversize file:** skip it, rather than cut it. A cut file could silently drop a later rule.
- **Over the context limit:** refuse before acceptance, the same as any other oversize input. Dropping the guidance silently is not an option, and dropping it visibly would make the context depend on the file's size.
- **Work history:** no guidance record yet. The stderr digest lets a user correlate it. Recording the digest with the run is a possible follow-up.

### Divergences from Axon

Callosum reads no home, config-root, ancestor, `AGENTS.override.md` or `CLAUDE.md` files, caps the size, labels the content untrusted and reads the file again for every run. Profile or user-level instructions belong to a future [Profile](../../GLOSSARY.md) design, not to workspace guidance.

### Acceptance (offline)

- `internal/localtools/guidance_test.go` and `fifo_unix_test.go` cover: the exact content with its digest, and a file at the limit, both loaded. Each skip reason, including absolute and relative symlink escapes, a directory and a FIFO (without blocking). An in-workspace symlink is followed and a parent's file is ignored.
- `internal/inference/guidance_test.go` covers, for ephemeral and durable runs: the label and content on every request, a neutralized closing tag, and no copy in any message. Nothing leaks into events or results. Guidance on a text-only run is an input error, refused before any request. Guidance counts toward the context limit.
- `cmd/callosum/guidance_test.go` covers, for agent runs started without flags, durable and ephemeral: the system prompt and the `loaded` line, no guidance text on stderr, in `history` or in any file under `CALLOSUM_HOME`, and no data directory for ephemeral runs. `ask`, a follow-up to a live run and delegated children send and report nothing. Skips for a parent-only file, a symlink escape and an oversize file are reported and the run continues. A continuation sends only the current guidance, once. An oversize context is refused before sending.

---

## Configuration and model selection (0027)

**Status:** Accepted; implemented · **Issue:** [#3](https://github.com/cheetahbyte/project-callosum/issues/3) · **Milestone:** M6 · Everyday use (P1 "Make configuration, cwd and skills first-class")

Until now a run needed four environment variables and could not choose a reasoning effort. This spec adds defaults in files, `--model` and `--effort`, one precedence rule, and a view of what is in effect and why. A project can suggest a model and an effort but never where data goes or which credential is used. The headless runtime owns all of it, so the one-shot command, the interactive terminal and an embedding Go caller get the same decisions. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 and acceptance scenario 3), [engineering guide](../engineering.md) (precedence), [trusted agents](../adr/0011-trusted-agents.md), [runtime ownership](../engineering.md#runtime-ownership), [context headroom and handoff](0004-storage-and-context.md#context-headroom-and-handoff-0025).

### Evidence

- **Axon** (`b2a3713`, `docs/configuration.md`): one user `settings.json` under `$AXON_HOME` with `defaultModel` and `defaultThinking`; `/model` switches in a session; a handoff keeps model and thinking level. It has no project-level model setting.
- **Soma** (pinned `d96eef20e169`): a request carries `thinking`, one of `off`, `minimal`, `low`, `medium`, `high`, `xhigh` (`pkg/soma/provider.go`, `pkg/wire/wire.go`). The upstream adapter maps a level the model does not support to the nearest one, and sends nothing for a model that does not reason or a level mapped to an empty value, without reporting either (`pkg/config/thinking.go`: `Level`, `WireEffort`). `GET /v1/info?upstream=U` lists each model's supported levels (`pkg/server/server.go`). The pinned client's own catalog fetch writes a cache file below its configuration root (`pkg/client/client.go`: `fetchAndCacheInfo`), so Callosum does not use it.

### Contract

```sh
callosum [--model M] [--effort E] [WORK FLAGS] "prompt"      # also resume ID "msg", handoff, ask, --ephemeral
callosum [--model M] [--effort E] config
callosum [--model M] [--effort E]                             # interactive session: /model, /model NAME, /effort [LEVEL]
```

#### Settings and precedence

Highest first: the request (a flag, a session command or an embedding caller's `Request.Model`), environment, project file, user file, the Soma account of a connection, built-in default. Each setting resolves on its own. The environment is a default like the files: the client passes its `SOMA_*` values to the runtime as defaults, and they are never written to a settings file or the history.

A Soma connection made by [device sign-in](0007-hosting-and-connectivity.md#managed-hosting-0072) ranks between the request and the environment, with source `connection`. It supplies the endpoint and token together, and the upstream, model and effort chosen for it.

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
- **Workspace and project file:** the workspace is the working directory with symlinks resolved, as for history and [project guidance](#project-guidance-0024). The project file is `.callosum/config.toml` in exactly that directory. Parent directories and repository roots are never searched.
- **A project file may set only `model` and `effort`.** Any other key, including `endpoint`, `upstream` and `token`, refuses the file. A project file is not trusted: an agent run can change it, so every run reports the model, the effort and their sources.
- **Files** are flat TOML with string values, at most 65536 bytes, regular files only (a symlink is refused). An unknown key, a wrong type, an invalid effort, a blank value or a control character refuses the file. A refused file is an error (exit 2), never skipped. Messages name the file, the line and the setting, never a value or file content.
- **Effort** is `default`, `off`, `minimal`, `low`, `medium`, `high` or `xhigh`. `default` sends no effort and leaves the upstream's own default; a layer can name it to hide an effort set below it.
- A blank environment value is unset. `--model` and `--effort` are usage errors (exit 2) on commands that send no model request (`steer`, `history`, `resume` listing, showing and `--context`).

#### Effective configuration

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

#### Reasoning effort is applied or refused

- A configured effort is sent as `thinking` with every model request of the run, including the requests of its delegated children. With `default` no effort is sent.
- Before a run with an effort is accepted, Callosum asks Soma for the upstream's model catalog (one `GET /v1/info`, token as bearer header, no redirects, bounded to 10 s and 4 MiB; nothing is cached or written). The run is refused, with exit 1 and `nothing was sent`, when the model does not list that effort (the message lists what it supports), when the model does not reason and the effort is not `off`, when Soma would send no effort for that level, when the catalog does not list the model, or when the catalog cannot be read. The refusal names `--effort default`. Nothing is accepted, saved or sent to a model.
- With `default` no catalog request is made, so a run without an effort contacts Soma exactly as before, except that new work on a connection reads the account preferences.

#### Model choices between turns

[0044](#switch-models-between-turns-0044) supersedes the original model lock. A continuation uses the same workspace and endpoint. Unless explicitly selected, upstream, model and reasoning effort come from the latest main turn, even when a file or environment default has changed. Explicit targets receive the conversation context. The accepted run keeps its target and earlier runs retain theirs. A handoff is a separate command, not the mechanism for switching models. Effort can be chosen independently.

#### Interactive session

The session passes its explicit upstream, model and effort choices to the runtime.

- `/model` and `/effort` show the lines of `callosum config` for the session's choice, and say when the current conversation keeps its own model.
- `/model [UPSTREAM/]NAME` selects the next turn without leaving the conversation. Only `/handoff PROMPT` requests a handoff.
- `/effort LEVEL` sets the effort of later turns. A choice the runtime refuses (an unknown effort, a refused file) changes nothing and gives the line back. Both commands wait until nothing is in flight.

#### Runtime

`internal/runtime` owns resolution, validation and admission. `Options.Environment` supplies defaults, `Request.Model` carries explicit choices and `Runtime.Settings` returns the redacted view.

### Progress and failure

- Exit 2, before anything is opened or sent: a refused configuration file or value, an unknown effort, a missing endpoint, token, upstream or model (the message names the variable and the alternatives).
- Exit 1 with `nothing was sent`: an effort that cannot be verified or is not supported; a model that differs from the saved conversation's.
- `config` never fails for unset settings.

### Acceptance cases

A scripted loopback Soma provider with a catalog, temporary homes and workspaces, real child processes for the command; no live model.

- [x] **Precedence reaches the provider.** With a user model and effort and a project effort, the provider receives the user model with the project effort; environment values replace both; `--model` and `--effort` replace those, for ephemeral and durable runs. Each run makes one catalog request and reports its settings and sources; `history` shows the model. `--effort default` sends no effort and makes no catalog request.
- [x] **No silent effort.** An unlisted level, a non-reasoning model, a level Soma maps to nothing, a model missing from the catalog and an unreadable, rejected or redirecting catalog are refused with zero inference requests and nothing saved, from the command line and from a file. The credential goes only to the endpoint as a bearer header and no server text is shown.
- [x] **Project limits.** A project file setting an endpoint, upstream, token or unknown key is refused for durable and ephemeral runs and for `config`, with no request and no value shown.
- [x] **Inspection.** `config` prints the exact lines above with sources; with nothing configured every value is `unset` or `default`; a token and an endpoint with embedded credentials never appear; an invalid file exits 2; nothing is contacted and nothing is written to the home directory.
- [x] **Saved conversations.** Switch upstream and model explicitly, resume after restart, preserve prior run targets and refuse changing endpoint.
- [x] **Runtime.** The same precedence, file refusals, saved-model rule, required settings, effort refusal and redaction pass on `internal/runtime` without a command, a terminal or a child process.
- [x] **Session.** `/model` and `/effort` reach the next turn without a handoff.

### Non-goals

- Model lists or a catalog browser, login, and per-agent or per-role models.
- Workspace switching (`/cd`) and a `--workspace` flag; skills.
- Timeouts, context limits or retention in files. Writing a settings file from a client.
- Changing the endpoint of saved history.
- Caching the catalog. Each run with an effort makes one catalog request.

### Decisions

The original configuration choices below are subject to [0044](#switch-models-between-turns-0044).

1. **Project keys are an allow-list of two.** Upstream is excluded with endpoint because it selects the provider that receives the data. An unknown key refuses the file rather than being skipped, so a typo or an attempted elevation is visible.
2. **Project file location** is `.callosum/config.toml` in the working directory only, matching how history and guidance identify a workspace.
3. **Fail closed on effort.** Soma accepts any level and adapts it, so the only way not to ignore an effort silently is to check the catalog first. An unlisted model is refused rather than assumed to support every level; `--effort default` is the way out.
4. **Defaults yield to saved targets.** Only explicit choices change the next turn of an existing conversation.
5. **Superseded by [0044](#switch-models-between-turns-0044).** A handoff is no longer required to change models.
6. **No catalog cache**, so that ephemeral runs and `config` write nothing.
7. **TOML parser:** `github.com/BurntSushi/toml` v1.6.0, an established library, rather than a hand-written parser.

Proof: [precedence, file refusals, saved-model rule, required settings and redaction](../../internal/config/config_test.go); [effort on every request and the catalog check](../../internal/inference/effort_test.go); [handoff model switch in the store](../../internal/history/handoff_test.go) (`TestHandoffSwitchesModelOnlyWhenAllowed`); [the runtime contract without a client](../../internal/runtime/settings_test.go); [the session commands](../../internal/terminal/settings_test.go); [command and session behavior against a loopback provider](../../cmd/callosum/settings_test.go).

---

## Skills (0028)

**Status:** Accepted; implemented; assistant runs also load skills on demand ([0059](0009-assistants.md#one-assistant-across-projects-0059)) · **Issue:** [#4](https://github.com/cheetahbyte/project-callosum/issues/4) · **Milestone:** M6 · Everyday use (P1 "Make configuration, cwd and skills first-class")

A user keeps reusable task instructions as [Agent Skills](https://agentskills.io) (`NAME/SKILL.md` with `name` and `description` frontmatter), in a project or in their home directory, and wants a run to follow one when they ask for it. This spec adds an offline listing of the skills Callosum can see, with their source and collisions, and an explicit `--skill NAME` that sends the skill's instructions to that run. Unlike [project guidance](#project-guidance-0024), nothing is sent unless the user names the skill. A skill is instructions only: it changes no tools and nothing in its directory runs. Agents are [trusted by default](../adr/0011-trusted-agents.md), so a skill adds no access. The headless runtime owns discovery and activation; the command and the interactive terminal only name skills. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 skills and acceptance scenario 3).

### Evidence

Axon (`internal/prompt/skills.go`, `internal/app/app.go`, `docs/extending.md` at `b2a3713`) indexes every `SKILL.md` frontmatter from `<config>/skills`, `~/.agents/skills`, then `.agents/skills` in the working directory and each parent, then configured extra directories. The first `name` wins; names need not match their directory. The index goes into the system prompt so the model can pick a skill itself, unless the skill sets `disable-model-invocation: true`. `/skill:NAME` in a message replaces the reference with the body in a `<skill name path>` tag, inside the user message, with no size cap or trust label. Files are read unbounded and symlinks are followed anywhere.

### Contract

```sh
callosum skills
callosum [WORK FLAGS] --skill NAME [--skill NAME2 ...] "prompt"
callosum [WORK FLAGS] --skill NAME resume ID "follow-up"
callosum [WORK FLAGS] --skill NAME handoff ID "prompt"
callosum --ephemeral --skill NAME "prompt"
/skills                    # interactive session: the same listing
/skill NAME PROMPT         # interactive session: send PROMPT with skill NAME, for that turn only
```

#### Roots, names and collisions

- **Two roots, nothing else.** The project root `.agents/skills` in the workspace (the current directory, not its parents) and the user root `~/.agents/skills`. No configured extra directories, parents, Axon config root or other file names.
- **A skill is a directory.** `ROOT/NAME/SKILL.md`. `NAME` is the directory name: 1–64 characters of lowercase ASCII letters, digits and single hyphens, not starting or ending with a hyphen. The frontmatter `name` must equal it and `description` must be non-empty. Entries starting with `.` and plain files are ignored.
- **The user root wins a collision.** When both roots hold `NAME`, the user's skill is the one used and the project's is listed as shadowed by it. A cloned workspace therefore cannot replace a skill the user already has. The directory name decides the collision, so a broken user skill still shadows the project's: `--skill NAME` then fails with the user skill's reason, rather than silently using the workspace's copy.
- **Invocation only.** No index or description is sent to the model. The model cannot select or load a skill; only an explicit request sends its name and body. `disable-model-invocation` and other frontmatter fields have no effect.

#### Reading and bounds

- **Project skills are contained.** They are read through an `os.Root` of the workspace, the same containment as the `read` tool and `AGENTS.md`: a symlink is followed only while it stays inside the workspace.
- **User skills follow symlinks.** The user controls their home directory, and symlinked skill directories are common, so a symlink under the user root is resolved wherever it points.
- **Same file checks as guidance.** Only a regular file is opened, checked before and after opening, with a non-blocking open, so a FIFO or device never blocks. At most 32768 bytes of UTF-8 text without NUL bytes. A larger file is unusable, never cut.
- **What is sent** is the body after the frontmatter, trimmed. The frontmatter and any other file in the skill's directory (scripts, references, assets) are never read or sent, and nothing in them runs.
- **Reasons** a skill is unusable: `absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside`, `unreadable` (as in 0024), and `no_frontmatter`, `name_mismatch`, `no_description`. A directory whose name is not a valid skill name is reported as `bad_name`.

#### Listing

- **Offline and read-only.** `callosum skills` contacts no model, needs no Soma settings, opens no history and records nothing. It takes no flags or arguments.
- **Output** on stdout, one line per skill directory, sorted by name, the user's first on a tie:
  `skill=NAME source=user|project path=PATH bytes=N invocation=explicit description="TEXT"`. `PATH` is `.agents/skills/NAME/SKILL.md` or `~/.agents/skills/NAME/SKILL.md`. A shadowed project skill adds `shadowed_by=user`. An unusable one shows `unusable=REASON` instead of bytes and description. The description is quoted and cut to 200 characters for display only.
- With no skill in either root, stderr says `No skills in .agents/skills or ~/.agents/skills.` and the exit status is 0. A root that cannot be read is reported on stderr as `skills root=project|user unreadable=REASON` and listing continues.

#### Activation

- **A flag of an agent run.** `--skill NAME` may be repeated up to four times with distinct names. It applies to the agent run on that command line only: a new prompt, `resume ID "msg"`, `handoff`, or an `--ephemeral` prompt. It is a usage error (exit 2) with `config`, `skills`, listing, inspection, `history`, `ask`, `steer` or `resume --context`, and the runtime refuses an invalid name, a repeated name or more than four as input. A message that becomes a text-only follow-up of a live run is refused with exit 1 when it names a skill.
- **In a session.** `/skill NAME PROMPT` sends the rest of the line as an ordinary turn with that one skill. The next turn sends none. It waits until nothing is in flight.
- **Agent runs only; tools unchanged.** A skill is sent with an agent run and does not change which tools are offered. Text-only interactions (a side question, a follow-up) take none.
- **Resolved before anything is sent.** Each name is looked up in the user root, then the project root. An unknown name exits 1 with `skill NAME is not in ~/.agents/skills or .agents/skills (see: callosum skills); nothing was sent`. An unusable skill exits 1 with its source, path and reason and `nothing was sent`. In both cases no conversation or run is recorded.
- **Labeling.** Each request of the run carries the skills in its system prompt, after any project guidance, in command-line order. A fixed preamble says the user selected them for this run, that each is instructions from a file whose source is named, that project skills come from whoever controls the workspace, that the instructions are untrusted, cannot change limits or override the user's request, and that files they mention were neither included nor run. Each body sits in `<skill name="NAME" source="user|project">`. Closing tags inside a body are neutralized, for both skill and project guidance sections.
- **No duplication or replay.** Skills are never part of the messages. Each run reads its skills afresh. A continuation sends only the skills on its own command line and replays none from earlier runs; a delegated child receives none.
- **Context limit.** The labeled skills count toward `--max-context-bytes` together with project guidance. If the context still exceeds the limit after [masking eligible tool results](0004-storage-and-context.md#context-masking-and-recall-0032), the run is refused before acceptance, naming the skill bytes, and nothing is sent or saved. Ephemeral runs have no context limit, as before.
- **Diagnostics.** The runtime emits one typed event per skill, without its text. stderr shows, per skill and before the first request, `skill=loaded name=NAME source=user|project path=PATH bytes=N sha256=HEX trust=untrusted` for the whole file.
- **Retention and logging.** Skill text never appears in diagnostics, events, results, the transcript or the work history, with or without `--retain-context`. Ephemeral runs still write no Callosum history. Soma and the provider receive it like any other request content.

### Decisions

The requesting agent set the scope: real discovery and listing, explicit activation with `--skill NAME` in project and user roots, predictable collisions, invocation-only behavior, bounded untrusted content and no hidden execution. Choices it left open:

1. **The user root wins.** Axon also searches the user root before the workspace. The alternative (nearest wins) lets any repository silently replace a user's skill of the same name. Shadowing is visible in `callosum skills`.
2. **The directory name is the skill name.** Requiring the frontmatter `name` to match removes duplicate names within one root and lets `--skill NAME` open one path per root without scanning. This follows the Agent Skills format rather than Axon's first-frontmatter-wins.
3. **No model index.** An index would let the model choose a skill, and Callosum has no tool to load one later. The request was invocation-only, and sending no index also keeps unrelated descriptions out of every request.
4. **System prompt, not the user message.** As with guidance, the content is labeled, kept out of stored messages and never replayed. Axon inlines it in the message, which would store it in the transcript.
5. **A failed skill refuses the run.** A missing guidance file is skipped because nobody asked for it. A skill the user named that cannot be sent would silently change the task, so the run is refused before anything is sent.
6. **The runtime activates.** A client passes names (`Request.Skills`); the runtime reads, refuses and labels. The first version let text-only runs carry skills; since [ADR 0011](../adr/0011-trusted-agents.md) every ordinary run is an agent, and the text-only exchanges that remain are about existing work.

### Divergences from Axon

No ancestor, config-root or extra directories; the user root wins over the project root; names must match directories; no model index or model invocation; the body goes into the labeled system prompt rather than the message; a 32768-byte cap; project skills are contained to the workspace; no `prompt-description`, no in-message `/skill:NAME` and no command menu.

### Non-goals

- A model-visible index, model-chosen skills or a tool that loads a skill.
- Reading or running bundled scripts, references, assets, hooks or connectors.
- Configured extra skill directories, parent-directory discovery or a TOML setting.
- Choosing the shadowed copy (`project:NAME`) or a `/skill:` reference inside the prompt.
- Recording the skill digest in the work history; the event carries it for correlation.
- More than one skill per `/skill` turn in the session.

### Acceptance (offline)

Fixture skill directories under temporary workspace and home directories only; no real user skill is read. A scripted loopback Soma provider; no live model.

- [x] **Listing.** Project and user fixture skills are listed with source, path, bytes and description; a collision shows the user skill and the project one as `shadowed_by=user`; unusable skills (name mismatch, missing description, missing frontmatter, oversize, a symlink escaping the workspace, a bad directory name) show their reason; a user symlink to a skill outside the user root is followed; no Soma settings are needed and no data directory is created; an empty setup says so; flags and arguments are usage errors.
- [x] **Activation.** A named skill sends the labeled body, without frontmatter, in the system prompt of every request of durable and ephemeral agent runs; the tools offered do not change; the event and the `loaded` line name source, path, size and digest; no skill text appears in events, on stderr or in the saved conversation.
- [x] **Collision.** With colliding skills, the user's body is sent and the project's is not; with a broken user skill, the run is refused with the user skill's reason.
- [x] **Refusals.** An unknown or unusable skill is refused with zero requests and nothing recorded; invalid, repeated or too many names, and a skill on a side question, are input errors; `--skill` with `skills`, `config`, `history`, `ask` and `steer` exits 2.
- [x] **No replay.** A continuation that names no skill sends none, with or without retained context.
- [x] **Context limit.** A skill over `--max-context-bytes` is refused before sending, naming the skill bytes.
- [x] **Guidance kept.** Project guidance and a skill are both sent, guidance first, each in its own labeled section; a closing tag in either is neutralized.

Discovery, the selection policy, activation and composition into a run are runtime behavior: `Runtime.Skills`, `Request.Skills`, `EventSkill` and `RefusedSkill` in `internal/runtime`, on `internal/skills` and `internal/inference`, tested without a command or terminal. `cmd/callosum` only parses `--skill`, renders the listing and diagnostics and maps errors to exit statuses; `internal/terminal` only names the skill of a turn.

Proof: [discovery, precedence and file checks](../../internal/skills/skills_test.go); [selection policy, whole-selection refusal and composition into a run against a loopback gateway](../../internal/skills/activate_test.go); [labeling, ordering after guidance, neutralized tags, unchanged tools and context accounting](../../internal/inference/skills_test.go); [listing with collisions, one-time activation, context accounting and refusals on the runtime](../../internal/runtime/skills_test.go); [the session commands](../../internal/terminal/settings_test.go); [command and session behavior](../../cmd/callosum/settings_test.go).

---

## Switch models between turns (0044)

Accepted change to 0027 (#9, #19). A conversation is not a model. Explicitly choose a Soma upstream and model for the next turn in the same conversation, with optional effort. Reuse its history and ID, not a handoff. No selection means use the last saved target when resuming, not an incidental change of defaults. No active run is retargeted. Keep workspace and endpoint checks; never switch credentials or endpoint via model names. Show actual target per run, preserve old attribution, and reject conflicting retries. A new upstream may receive previous context. No automatic fallback.

Terminal `/model NAME` or `/model UPSTREAM/NAME` and CLI `--upstream U --model M` choose a target. Desktop exposes editable upstream and model plus effort in the composer, remembers the selected default, and snapshots choices independently for each start. Local and hosted starts carry the same values. `--axon` supplies only URL and token; use configured defaults or an explicit selection. Children inherit unless explicitly targeted. Test using local fixtures, never real inference.

---

## Model discovery (0045)

Accepted — M8, #19. The approved picker replaces manual desktop entry, not CLI overrides. Extends [turn models](#switch-models-between-turns-0044) and [configuration](#configuration-and-model-selection-0027).

Only opening or refreshing the picker or explicitly requesting discovery (`callosum models --json`, host bridge `models`, or main assistant tool `discover_models`) queries Soma. Use the runtime that would start work, its endpoint and credential. Standalone discovery does not require a target, open history or start inference. No fallback from host discovery to local configuration. A paired client may query its host's catalog too ([0072](0007-hosting-and-connectivity.md#managed-hosting-0072)). Follow [inference transport](0001-execution-and-recovery.md#model-inference-0001); bound time, bytes and concurrency, propagate cancellation, never return credentials, URLs or server diagnostics. Evidence: Soma d96eef20e169 `/v1/upstreams`, `/v1/info?upstream=…`, pkg/config ModelInfo.Levels and WireEffort.

Return version 1 with `upstreams` (names), `models` (upstream, id, efforts), `failures` (upstream and safe message), and an optional safe `error` string for global failure. Retain successful groups on partial failure. Advertise only explicit efforts admission can honor exactly; admission still checks live. Inherit and upstream default remain distinct. Don't silently replace an incompatible explicit effort.

Check with a fixture and just endpoint/token: open picker, see loading then groups, filter locally by either name, navigate by keyboard, choose a pair and compatible effort, remember or reset, dismiss with Escape. Verify next start uses that choice without altering active work or retry. Try empty lists, no matches, failed upstream, bad token and delayed reply across checkout changes: show actionable state, ignore obsolete results and keep existing choices and drafts. No persistent catalog, terminal browser, pricing or provider-specific UI.

### Main assistant tool

In the main assistant chat, call `discover_models` with `{}` to list selectable models. The tool uses the turn's authenticated Soma catalog; it takes no endpoint or credential arguments, does not change preferences, and does not start work. It returns `models` with exact `upstream`, `model`, and `efforts` fields. Supply both IDs to `start_work` or `delegate`. Pick an effort from `efforts`, or pass `"effort":"default"` to send no override; omitting effort can inherit a configured value. If the catalog contains the Soma account's preferred pair, `account_default` names it and includes its configured effort if supported. This preference need not be the current chat's target or override project settings.

When `next_offset` is present, pass it as `offset` to read another page of the live catalog. `models: []` means no selectable models on that page. Partial results report `unavailable_upstreams` without exposing failed upstream names or raw diagnostics. A failed lookup with no usable results returns a tool error instead of an empty catalog. Discovery neither grants access nor bypasses the normal checks when starting work.

---

## Delegated Soma enrollment (0080)

**Proposed** · [ADR 0016](../adr/0016-soma-enrollment.md) · [#21](https://github.com/cheetahbyte/project-callosum/issues/21)

A person can authorize a personal Runtime without signing in again. Pairing a Computer, adding a Client, or connecting an assistant never grants model access. No shared machine account, automatic discovery or promotion.

### Behavior and acceptance

1. **Bootstrap.** Sign in once on Mac and explicitly enable approvals. Decline and ordinary sign-in still works. Approve a home server separately through Soma. An inference-only device or either authority attempting to grant authority without a browser is refused.
2. **Pair.** Redeem a host invitation. Skip and verify no Soma request. Choose **Use my Soma account**; confirm trusted issuer, account, target name and fingerprint and inference-only access. Show waiting, expiry, cancel and connected account. A second user on the same machine gets no access. Restart both hosts with approvers offline and discover models independently. Verify no bearer is returned or stored and no private key appears in the Runtime home.
3. **Provision (follow-up [#22](https://github.com/cheetahbyte/project-callosum/issues/22)).** With Mac off, create two ephemeral Runtimes from explicit server jobs. Each gets a distinct expiring credential. A reused job, another key, expired job, unrecognized host or arbitrary paired Client gets none. Destroy one without cleanup; verify expiry and uninterrupted sibling inference.
4. **Revoke.** Inspect the issuer's connected apps by authority and runtime. Revoke a child, then one authority during another registration. Only requests committed before their respective cutoff survive. Other children and the second authority still work. Disconnect is separate from unpairing.
5. **Resist substitution.** Swap grants between hosts, copy the certificate and entire Runtime home to another machine, replay a completion or code, change issuer, redirect to a recording server, omit scope or request broader access. No unauthorized registration, inference or outbound request to a supplied issuer. Agent shell cannot read authority secrets or trigger approval.
6. **Recover.** Cancel, remove initiating Client, stop host, restart Soma, lose completion response or fail local storage. No late installation; show expiry, retry or explicit reconciliation as appropriate. Preserve previous account. Old peers, absent authority and unsupported isolation offer **Connect Soma** using trusted settings; never open a peer's suggested URL automatically or downgrade a pending approval.
