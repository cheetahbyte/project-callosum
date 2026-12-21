# Mermaid in desktop answers

**Status: Accepted** — #19. The requested Diagram / Code switch extends the desktop Markdown view at `f775b83`.

Render closed Mermaid fences locally by default. Keep the original text selectable in Code and copyable in either view. Stream incomplete fences as code. Keep code visible if rendering fails. Switching sources must discard stale results. The stored answer does not change. Code with a known language is colored locally; copying always returns the original.

Plain code alone cannot preview diagrams. Use [BeautifulMermaid 1.0.4](https://github.com/lukilabs/beautiful-mermaid-swift/tree/1.0.4) in the desktop UI rather than shipping a web view or sending transcript data to an external renderer. Support is limited to the library’s diagram types.

Check a flowchart in light and dark appearance, switch to Code, copy and compare with the original. Test incomplete, unsupported and non-Mermaid fences without inference.

Verified in a desktop preview with the supplied architecture flowchart in light and dark mode and switched to selectable source. Markdown tests cover original line endings, incomplete fences, local rendering and invalid syntax.
