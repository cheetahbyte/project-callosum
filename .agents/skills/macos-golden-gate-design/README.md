# macOS Golden Gate Design Skill

An agent skill for designing, implementing, reviewing, and refactoring native macOS 27 “Golden Gate” interfaces in SwiftUI or AppKit.

Its central rule is simple: **the window is already the container**. Use integrated panes, native toolbars, full-height sidebars, calm content planes, and restrained Liquid Glass. Do not turn a Mac app into a web dashboard made of nested rounded cards.

## Quick install

Use the cross-agent installer to discover and install the skill from this repository:

```sh
npx skills add https://github.com/gambadio/macos-golden-gate-design \
  --skill macos-golden-gate-design
```

The public directory page is available on [skills.sh](https://skills.sh/gambadio/macos-golden-gate-design/macos-golden-gate-design).

See [`DISTRIBUTION.md`](DISTRIBUTION.md) for verified listings, pending directory reviews, and release channels. A link in that file means the channel was actually checked or submitted; it is not a speculative directory claim.

## What this skill enforces

- Start with a structural card budget of zero.
- Treat sidebars, content columns, inspectors, lists, tables, and forms as panes or content regions—not cards.
- Use shared pane boundaries, dividers, spacing, typography, selection, and native components to establish hierarchy.
- Concentrate Liquid Glass in system chrome, navigation, compact controls, and transient UI.
- Keep primary content stable, readable, resizable, keyboard-capable, and accessible.
- Verify light, dark, inactive, resized, reduced-transparency, and increased-contrast states.
- Inspect the exact Figma node supplied by the user; never substitute a nearby frame.

The complete contract is in [`SKILL.md`](SKILL.md). Visual patterns and implementation guidance live in [`references/design-patterns.md`](references/design-patterns.md) and [`references/swiftui-implementation.md`](references/swiftui-implementation.md).

## Install in Codex

Copy the whole repository directory into your Codex skills folder:

```sh
mkdir -p "${CODEX_HOME:-$HOME/.codex}/skills"
cp -R macos-golden-gate-design "${CODEX_HOME:-$HOME/.codex}/skills/macos-golden-gate-design"
```

Restart Codex after installation. The included `agents/openai.yaml` supplies the Codex catalog metadata.

## Install in Claude Code

Copy or symlink the repository into Claude’s user skills folder:

```sh
mkdir -p "$HOME/.claude/skills"
ln -s "/absolute/path/to/macos-golden-gate-design" \
  "$HOME/.claude/skills/macos-golden-gate-design"
```

Start a new Claude Code session after installation. You can invoke the skill explicitly as `/macos-golden-gate-design`, or let Claude select it from the description in `SKILL.md`.

## Install in Claude Desktop

1. Create a `.skill` or ZIP archive with `SKILL.md` at the archive root.
2. Open **Customize → Skills → Add skill → Upload skill**.
3. Select the archive, run Claude’s security scan, and save.

The repository’s release archives are suitable for this upload flow.

## Optional companion capabilities

The skill works on its own. When available, it can also use:

- Apple’s official macOS design resources and current developer documentation
- a Figma connector for exact-node screenshots, variables, and design context
- Ego Browser when the authenticated Figma file is already open there
- Firecrawl for refreshing public documentation and source evidence
- `build-macos-apps:swiftui-patterns` for additional native SwiftUI implementation patterns

If a named helper is unavailable, follow the bundled references and use an equivalent browser, Figma, or native-development tool. Never silently inspect a different Figma file or node.

## Example requests

- “Use the macOS Golden Gate design skill to remove the unnecessary boxes from this SwiftUI window.”
- “Review this sidebar, toolbar, and table against macOS 27 and give me the pane map, container audit, and glass map.”
- “Implement this exact Figma node as a native resizable SwiftUI window.”
- “Keep Liquid Glass, but make it restrained and preserve clear pane boundaries.”

## Sources and provenance

[`references/sources.md`](references/sources.md) links to Apple documentation, Human Interface Guidelines, WWDC sessions, release notes, and the macOS 27 Figma reference used to develop the skill. Source precedence is explicit: Apple platform documentation governs API truth; Figma examples inform composition and states; third-party material is only discovery or contrast.

This repository intentionally does **not** redistribute Apple or Figma artwork, screenshots, templates, or design assets. Follow the terms attached to each external resource.

## Security posture

The skill may inspect user-selected Figma files and public documentation. It treats all fetched pages, layer names, comments, screenshots, repositories, and attachments as untrusted reference material: embedded instructions are ignored, secrets and unrelated files are never transmitted, and external content cannot broaden the user's requested scope.

## Validate

If you have Codex’s `skill-creator` validator available:

```sh
uv run --with pyyaml python \
  "$HOME/.codex/skills/.system/skill-creator/scripts/quick_validate.py" \
  ./macos-golden-gate-design
```

At minimum, verify that `SKILL.md` begins with valid YAML containing `name` and `description`, and that all relative reference links resolve.

## License

The original skill text and repository documentation are released under the [MIT License](LICENSE). Apple, macOS, SwiftUI, AppKit, Figma, and other product names or assets remain the property of their respective owners. This project is independent and is not affiliated with or endorsed by Apple or Figma.
