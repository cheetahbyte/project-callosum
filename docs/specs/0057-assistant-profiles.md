# Assistant profiles

**Status: Accepted** · Crumble phase 2 #4, #18, #19. [Assistant files](0070-assistant-files.md) moved the instructions from SQLite to `SOUL.md` and added `description` and `revision` to the JSON; a save with an outdated revision is refused.

An assistant has one profile across its project chats: instructions and an ordered selection of up to four distinct user skills. It belongs to the stable assistant ID in `CALLOSUM_HOME`, not a project, checkout, or conversation. New and existing assistants start with empty settings. Unknown or archived IDs cannot read or save a profile.

## Edit without starting work

In desktop **Settings → Assistants → Profile**, edit instructions or toggle user skills. **Save Profile** replaces both fields; **Revert** restores the last loaded or saved values. A saved skill that is no longer available remains visible so it can be deselected. A failed save shows the error and keeps the draft.

`callosum assistant profile ID` reads the profile. `callosum assistant profile ID --set` reads exactly one JSON object from stdin, with both `instructions` (string) and `skills` (array of names), and replaces both fields atomically. Use `{"instructions":"","skills":[]}` to clear. On success both forms print JSON with `instructions`, `skills`, and `available` (usable user skill names). Read and save are offline and start no work. Invalid input exits 2 and leaves saved settings unchanged; other failures exit 1.

## Apply on the next project chat turn

For each new interactive [project chat](0050-project-agent-chat.md) turn, the runtime reads the routed assistant's profile and loads the current `~/.agents/skills/NAME/SKILL.md` files in selection order. Project copies never qualify, even as a fallback. Only names are saved; a missing or unusable selection refuses the turn before acceptance or model dispatch, with no partial activation. Remove the selection or fix the user skill and retry.

The runtime supplies the profile as turn-local system context, including in writer-busy chat without workspace tools. The current user request takes precedence over profile instructions; [skill text](0028-skills.md) and workspace guidance remain untrusted. The same rendered prompt counts toward the context limit at admission and dispatch. Skill activation reports metadata, not content.

## Limits and acceptance

A profile does not select or authorize an assistant, grant tools, alter limits, or flow into separate work sessions, ordinary runs, delegated work, or automatic follow-ups. Changes affect future turns only; the runtime does not insert profile or skill text into the saved conversation or replay old versions. The current text is sent to the configured model provider on applicable turns.

Use local SQLite, CLI fixtures, and scripted inference to verify persistence and clearing, invalid replacement without data loss, next-turn reload, busy chat, refusal before dispatch, and unchanged transcript and tool access. See the [implementation plan](../plans/2026-12-21-assistant-profiles.md).
