# 0028 — Skills

**Status:** Accepted; implemented; assistant runs also load skills on demand ([0059](0059-assistants-across-projects.md#skills)) · **Issue:** [#4](https://github.com/cheetahbyte/project-callosum/issues/4) · **Milestone:** M6 · Everyday use (P1 "Make configuration, cwd and skills first-class")

A user keeps reusable task instructions as [Agent Skills](https://agentskills.io) (`NAME/SKILL.md` with `name` and `description` frontmatter), in a project or in their home directory, and wants a run to follow one when they ask for it. This spec adds an offline listing of the skills Callosum can see, with their source and collisions, and an explicit `--skill NAME` that sends the skill's instructions to that run. Unlike [project guidance](0024-project-guidance.md), nothing is sent unless the user names the skill. A skill is instructions only: it changes no tools and nothing in its directory runs. Agents are [trusted by default](../adr/0011-trusted-agents.md), so a skill adds no access. The headless runtime owns discovery and activation; the command and the interactive terminal only name skills. Evidence: [daily parity research](../research/axon-daily-parity.md) (P1 skills and acceptance scenario 3).

## Evidence

Axon (`internal/prompt/skills.go`, `internal/app/app.go`, `docs/extending.md` at `b2a3713`) indexes every `SKILL.md` frontmatter from `<config>/skills`, `~/.agents/skills`, then `.agents/skills` in the working directory and each parent, then configured extra directories. The first `name` wins; names need not match their directory. The index goes into the system prompt so the model can pick a skill itself, unless the skill sets `disable-model-invocation: true`. `/skill:NAME` in a message replaces the reference with the body in a `<skill name path>` tag, inside the user message, with no size cap or trust label. Files are read unbounded and symlinks are followed anywhere.

## Contract

```sh
callosum skills
callosum [WORK FLAGS] --skill NAME [--skill NAME2 ...] "prompt"
callosum [WORK FLAGS] --skill NAME resume ID "follow-up"
callosum [WORK FLAGS] --skill NAME handoff ID "prompt"
callosum --ephemeral --skill NAME "prompt"
/skills                    # interactive session: the same listing
/skill NAME PROMPT         # interactive session: send PROMPT with skill NAME, for that turn only
```

### Roots, names and collisions

- **Two roots, nothing else.** The project root `.agents/skills` in the workspace (the current directory, not its parents) and the user root `~/.agents/skills`. No configured extra directories, parents, Axon config root or other file names.
- **A skill is a directory.** `ROOT/NAME/SKILL.md`. `NAME` is the directory name: 1–64 characters of lowercase ASCII letters, digits and single hyphens, not starting or ending with a hyphen. The frontmatter `name` must equal it and `description` must be non-empty. Entries starting with `.` and plain files are ignored.
- **The user root wins a collision.** When both roots hold `NAME`, the user's skill is the one used and the project's is listed as shadowed by it. A cloned workspace therefore cannot replace a skill the user already has. The directory name decides the collision, so a broken user skill still shadows the project's: `--skill NAME` then fails with the user skill's reason, rather than silently using the workspace's copy.
- **Invocation only.** No index or description is sent to the model. The model cannot select or load a skill; only an explicit request sends its name and body. `disable-model-invocation` and other frontmatter fields have no effect.

### Reading and bounds

- **Project skills are contained.** They are read through an `os.Root` of the workspace, the same containment as the `read` tool and `AGENTS.md`: a symlink is followed only while it stays inside the workspace.
- **User skills follow symlinks.** The user controls their home directory, and symlinked skill directories are common, so a symlink under the user root is resolved wherever it points.
- **Same file checks as guidance.** Only a regular file is opened, checked before and after opening, with a non-blocking open, so a FIFO or device never blocks. At most 32768 bytes of UTF-8 text without NUL bytes. A larger file is unusable, never cut.
- **What is sent** is the body after the frontmatter, trimmed. The frontmatter and any other file in the skill's directory (scripts, references, assets) are never read or sent, and nothing in them runs.
- **Reasons** a skill is unusable: `absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside`, `unreadable` (as in 0024), and `no_frontmatter`, `name_mismatch`, `no_description`. A directory whose name is not a valid skill name is reported as `bad_name`.

### Listing

- **Offline and read-only.** `callosum skills` contacts no model, needs no Soma settings, opens no history and records nothing. It takes no flags or arguments.
- **Output** on stdout, one line per skill directory, sorted by name, the user's first on a tie:
  `skill=NAME source=user|project path=PATH bytes=N invocation=explicit description="TEXT"`. `PATH` is `.agents/skills/NAME/SKILL.md` or `~/.agents/skills/NAME/SKILL.md`. A shadowed project skill adds `shadowed_by=user`. An unusable one shows `unusable=REASON` instead of bytes and description. The description is quoted and cut to 200 characters for display only.
- With no skill in either root, stderr says `No skills in .agents/skills or ~/.agents/skills.` and the exit status is 0. A root that cannot be read is reported on stderr as `skills root=project|user unreadable=REASON` and listing continues.

### Activation

- **A flag of an agent run.** `--skill NAME` may be repeated up to four times with distinct names. It applies to the agent run on that command line only: a new prompt, `resume ID "msg"`, `handoff`, or an `--ephemeral` prompt. It is a usage error (exit 2) with `config`, `skills`, listing, inspection, `history`, `ask`, `steer` or `resume --context`, and the runtime refuses an invalid name, a repeated name or more than four as input. A message that becomes a text-only follow-up of a live run is refused with exit 1 when it names a skill.
- **In a session.** `/skill NAME PROMPT` sends the rest of the line as an ordinary turn with that one skill. The next turn sends none. It waits until nothing is in flight.
- **Agent runs only; tools unchanged.** A skill is sent with an agent run and does not change which tools are offered. Text-only interactions (a side question, a follow-up) take none.
- **Resolved before anything is sent.** Each name is looked up in the user root, then the project root. An unknown name exits 1 with `skill NAME is not in ~/.agents/skills or .agents/skills (see: callosum skills); nothing was sent`. An unusable skill exits 1 with its source, path and reason and `nothing was sent`. In both cases no conversation or run is recorded.
- **Labeling.** Each request of the run carries the skills in its system prompt, after any project guidance, in command-line order. A fixed preamble says the user selected them for this run, that each is instructions from a file whose source is named, that project skills come from whoever controls the workspace, that the instructions are untrusted, cannot change limits or override the user's request, and that files they mention were neither included nor run. Each body sits in `<skill name="NAME" source="user|project">`. Closing tags inside a body are neutralized, for both skill and project guidance sections.
- **No duplication or replay.** Skills are never part of the messages. Each run reads its skills afresh. A continuation sends only the skills on its own command line and replays none from earlier runs; a delegated child receives none.
- **Context limit.** The labeled skills count toward `--max-context-bytes` together with project guidance. If the context still exceeds the limit after [masking eligible tool results](0032-context-masking-and-recall.md), the run is refused before acceptance, naming the skill bytes, and nothing is sent or saved. Ephemeral runs have no context limit, as before.
- **Diagnostics.** The runtime emits one typed event per skill, without its text. stderr shows, per skill and before the first request, `skill=loaded name=NAME source=user|project path=PATH bytes=N sha256=HEX trust=untrusted` for the whole file.
- **Retention and logging.** Skill text never appears in diagnostics, events, results, the transcript or the work history, with or without `--retain-context`. Ephemeral runs still write no Callosum history. Soma and the provider receive it like any other request content.

## Decisions

The requesting agent set the scope: real discovery and listing, explicit activation with `--skill NAME` in project and user roots, predictable collisions, invocation-only behavior, bounded untrusted content and no hidden execution. Choices it left open:

1. **The user root wins.** Axon also searches the user root before the workspace. The alternative (nearest wins) lets any repository silently replace a user's skill of the same name. Shadowing is visible in `callosum skills`.
2. **The directory name is the skill name.** Requiring the frontmatter `name` to match removes duplicate names within one root and lets `--skill NAME` open one path per root without scanning. This follows the Agent Skills format rather than Axon's first-frontmatter-wins.
3. **No model index.** An index would let the model choose a skill, and Callosum has no tool to load one later. The request was invocation-only, and sending no index also keeps unrelated descriptions out of every request.
4. **System prompt, not the user message.** As with guidance, the content is labeled, kept out of stored messages and never replayed. Axon inlines it in the message, which would store it in the transcript.
5. **A failed skill refuses the run.** A missing guidance file is skipped because nobody asked for it. A skill the user named that cannot be sent would silently change the task, so the run is refused before anything is sent.
6. **The runtime activates.** A client passes names (`Request.Skills`); the runtime reads, refuses and labels. The first version let text-only runs carry skills; since [ADR 0011](../adr/0011-trusted-agents.md) every ordinary run is an agent, and the text-only exchanges that remain are about existing work.

## Divergences from Axon

No ancestor, config-root or extra directories; the user root wins over the project root; names must match directories; no model index or model invocation; the body goes into the labeled system prompt rather than the message; a 32768-byte cap; project skills are contained to the workspace; no `prompt-description`, no in-message `/skill:NAME` and no command menu.

## Non-goals

- A model-visible index, model-chosen skills or a tool that loads a skill.
- Reading or running bundled scripts, references, assets, hooks or connectors.
- Configured extra skill directories, parent-directory discovery or a TOML setting.
- Choosing the shadowed copy (`project:NAME`) or a `/skill:` reference inside the prompt.
- Recording the skill digest in the work history; the event carries it for correlation.
- More than one skill per `/skill` turn in the session.

## Acceptance (offline)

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
