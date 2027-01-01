# Interface

## Screen layout

Axon opens on the terminal's alternate screen and restores your terminal on exit. Before the first message, the input box is centered below a static signal and the build label. You can type while Axon connects.

The transcript fills the space above the input box, hint row and status line. During a run, a working indicator and any delegated runs appear above the input box. Menus and waiting messages share the input box's border.

The hint row shows the model and thinking level on the left, and `Callosum` with the keys that apply on the right.

## Transcript

- Your messages start with a dim `❯` and can have a shaded background.
- New replies start with `⏺`. In loaded history, answers have no marker, and short narration before tool calls is dim and starts with `·`.
- Finished tool calls collapse into one dim row, such as `▸ 4 reads · 2 searches · 3.1s`. Press Ctrl+O to show every call and the full run summary; press it again to return. See [Tool calls on screen](tools.md#tool-calls-on-screen).
- Scrolling back stops the view from following new output. Sending a message returns to the newest output.

The transcript holds up to 5,000 rendered lines or 4 MiB. Axon loads older output from Callosum as you scroll. Notices and run summaries aren't replayed. Resizing doesn't re-render old Markdown, so tables and shaded blocks can wrap unevenly.

## Status line

The status line is the last row. It shows `cwd` and `git` at the left and the other segments at the right. Set the segments and their order with [`statusLine`](configuration.md#settings-reference).

| Segment | Shows |
|---|---|
| `cwd` | The directory, with your home directory as `~`. |
| `git` | The branch, then changed files as `+staged ~modified ?untracked`, for example `main +3 ~2 ?1`. If `gh` finds an open pull request for the branch, its number follows as a link. |
| `context` | The input of the last model request against the model's window, for example `1%`, with token counts when there is room. Read when a conversation opens and after each run. Hidden when the host reports no request. |
| `cost` | `est` and the sum of the positive cost estimates that Soma reported in this terminal. This can exclude unpriced requests and delegated runs. It is not a bill. `cost n/a` means no price was reported. |
| `elapsed` | The time of the current run. |
| `subagents` | The number of delegated runs that are working. |
| `background` | Nothing today: Callosum reports no background commands to Axon. |
| `cache` | `session cache` and the share of input tokens read from the cache, for runs completed while this terminal watched. Not in the default list. |
| `mcp` | The number of MCP servers offered to the last run, for example `mcp 3`. It doesn't mean they are connected. Hidden until a run was watched from its start. Not in the default list. |
| `model`, `thinking` | The model and thinking level. Not in the default list, because the hint row shows them. |

Git information refreshes when a session opens, after each run and when the terminal window gains focus, in terminals that report focus.

## Keyboard shortcuts

Press `?` at an empty prompt for an overview. Any key closes it.

| Key | Action |
|---|---|
| Enter | Sends the message. During a run, sends it as a [correction](callosum.md#input-during-a-run). |
| Alt+Enter | During a run, holds the message as a follow-up. Otherwise sends it. |
| Alt+Up | Takes unsent follow-ups back into the input box. |
| Shift+Enter, Ctrl+J, or `\` then Enter | Inserts a newline. |
| Ctrl+E | At an empty prompt, detaches. With a draft, moves to the end of the line. |
| Ctrl+G | Opens the message in [your editor](#edit-in-your-editor). |
| Up, Down | Move through the lines of a message, then through earlier messages. |
| Ctrl+A | Moves to the start of the line. |
| Ctrl+K, Ctrl+U | Delete to the end or start of the line. |
| Ctrl+W | Deletes the previous word. |
| Alt+B, Alt+F | Move by word. |
| Ctrl+P | Cycles through available models in `/scoped` order. Select at least two to cycle. In a menu, moves the selection. |
| Shift+Tab | Switches to the next thinking level the model supports. |
| Ctrl+V | Attaches the [image](#images) on the clipboard. |
| `@` at the start of a word | Completes [files](#file-references). |
| `/` at the start of the message | Opens the [command](commands.md#slash-commands) menu. |
| Ctrl+F | [Searches](#search) the transcript. |
| Ctrl+O | Switches between the quiet and the detailed transcript. |

The model and thinking level can't change during a run.

On macOS, Alt+Enter requires your terminal to send Option as Meta. Shift+Enter requires the terminal to send `ESC [ 13 ; 2 u`; use Ctrl+J if it sends plain Enter instead.

### Edit in your editor

Ctrl+G opens the text of the input box in the editor that `VISUAL` names, or `EDITOR` when `VISUAL` isn't set.

- **Save and quit** to put the text into the input box. Nothing is sent until you press Enter.
- **Quit with an error**, for example `:cq` in Vim, to keep the text as it was.
- Attached images stay attached. Only the text goes to the editor.
- The variable runs through `/bin/sh`, so arguments work. A graphical editor needs its wait flag, as in `export VISUAL="code --wait"`.
- A run keeps going while you edit. Its output shows when you return.

### Stopping and leaving

| Key | Action |
|---|---|
| Esc or Ctrl+C during a run | Cancels the run. Follow-ups return to the input box. |
| Ctrl+C at a prompt | Clears the text. Press it twice at an empty prompt to quit. |
| Ctrl+D at an empty prompt | Quits. |
| Ctrl+E at an empty prompt | Detaches. |

Leaving doesn't stop a run. See [slash commands](commands.md#slash-commands).

### Completion menu

| Key | Action |
|---|---|
| Up, Down, Ctrl+P, Ctrl+N | Move the selection. |
| Tab | Puts the entry into the prompt. |
| Enter | Runs a command that needs no arguments. For skills and files, does the same as Tab. |
| Esc | Closes the menu and leaves the text as typed. |

### Scrolling

| Key | Action |
|---|---|
| PgUp, PgDn | Scroll by a page less one line. |
| Shift+Up, Shift+Down, Ctrl+Up, Ctrl+Down | Scroll by one line. |
| Home, End at an empty prompt | Jump to the top or bottom. |
| Ctrl+Home, Ctrl+End | Do the same with text in the prompt, in terminals that send them. |
| Mouse wheel | Scrolls three lines per notch. |

### Text selection

Drag with the left mouse button to select text anywhere on screen. Double-click selects a word, and triple-click a line. Dragging along the top row or below the transcript scrolls. A click in the input box moves the cursor there.

When you release the button, Axon copies the text and shows `copied N lines` in the hint row. It uses the terminal's OSC 52 and, when found on `PATH`, `pbcopy`, `wl-copy` or `xclip`. Text that Axon wrapped is copied as one line, and markers such as `▸` are left out. Esc clears the highlight.

To use the terminal's own selection, set `"mouse": false`. This turns off wheel scrolling and clicks too.

## Search

Press Ctrl+F and type to search the loaded transcript, not the whole saved conversation. Search matches literal text on one line. An uppercase letter makes it case-sensitive.

| Key | Action |
|---|---|
| Enter, Down, Ctrl+N | Go to the next match. |
| Shift+Enter, Up, Ctrl+P | Go to the previous match. |
| Esc or Ctrl+C | Close search at the current match. |

## File references

Type `@` at the start of a word to complete a file path relative to the directory. With `fd` on `PATH`, completion respects `.gitignore` and lists up to 20,000 files. Without it, Axon walks at most 20,000 entries itself, skips only `.git`, and doesn't read `.gitignore`.

The message contains the path, not the file's contents. Paths with spaces are quoted.

## Images

Attach PNG, JPEG, GIF or WebP images in one of these ways:

- Press Ctrl+V to paste from the clipboard. On Linux, install `wl-paste` or `xclip`.
- Drag files into the terminal or paste paths starting with `/` or `~/`. Axon also accepts `file://` URLs.

The input box shows markers such as `[Image #1]`. Delete a marker to remove its image. Prompt history recalls text only. See [limits and storage](callosum.md#images).

## Markdown, code, and links

Axon renders Markdown headings, lists, quotes and tables. A paragraph can wait until its end so that emphasis can span lines. Fenced code uses syntax highlighting for common languages.

### Mermaid diagrams

Axon draws Mermaid flowcharts, sequence diagrams and entity relationship diagrams as text when the fence closes. It shows the source if drawing fails, takes longer than one second or is too wide. State diagrams aren't supported.

### Pictures in replies

When a paragraph is only a Markdown image of a local PNG, JPEG or GIF file, Axon draws it, up to the transcript width and 20 rows. This needs a terminal with the kitty graphics protocol and Unicode placeholders, such as kitty, Ghostty, WezTerm or Rex, and doesn't work inside tmux. Otherwise Axon shows `[image: alt]`.

### Opening links

Axon underlines links in replies and emits terminal hyperlinks. Click an `http`, `https` or `mailto` link to open it. Axon doesn't open `file` links.

## Theme and colors

With `theme` set to `auto`, Axon asks the terminal for its background and follows light and dark changes in terminals that report them. Without an answer, message blocks stay unshaded. Set `light` or `dark` to choose. Set `accent` to another color, and `icons` to `nerd` for a branch icon with Nerd Font version 3 or later.

## Terminal integration

Axon reports `idle`, `working`, `done` or `error` with the Program Status Protocol (OSC 7501), with a one-line preview. It clears the status on exit.

A terminal that supports the Program Resume Protocol (OSC 7577) also gets the command that resumes the conversation. `/quit` and the other ways to quit clear it. `/detach` and Ctrl+E keep it.
