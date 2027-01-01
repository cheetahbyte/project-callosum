# Interface

## Screen layout

Axon opens on the terminal's alternate screen. It restores your terminal on exit and prints a resume command if the session has messages.

The transcript fills the space not used by the input box, hint row, and status line. During a run, the working indicator and any active subagents appear between the transcript and input box. Menus, questions, and pending messages share the input box's border.

Before the first message, Axon centers the input box below a static signal and the build label.

On startup, clean builds with a known commit and timestamp check for updates once in the background. If a newer build is available, the label shows **↑ Update available: axon update**. Run `axon update` in a shell to install it. Set `header` to `false` to hide the header and skip the check.

## Transcript

- Your messages start with a dim `❯` and can have a shaded background.
- Short narration before tool calls is dim and starts with `·`. Final answers start at column 0 of the transcript, without a marker. Longer text can use answer styling even when followed by tools.
- The transcript is quiet by default. Finished tool calls collapse into one dim activity row, such as `▸ 4 reads · 2 searches · 3.1s`. Edits keep their diffs, and failures stay unless a later call resolves them. Press Ctrl+O to show every call, every failure, and the full run summary; press it again to return. Click a row to inspect its result. See [Tool calls on screen](tools.md#tool-calls-on-screen).
- Reasoning summaries use dim italic text and start with `✻`. Set `showThinking` to `false` to hide them.
- Scrolling back stops the view from following new output. Sending a message returns to the newest output.

The transcript holds up to 5,000 rendered lines or 4 MiB. Axon loads older output from the session file as you scroll. Notices and run summaries aren't replayed. Replayed tool calls collapse the same way, without times. Resizing doesn't re-render old Markdown, so tables and shaded blocks can wrap unevenly.

## Status line

The status line is the last row. It shows `cwd` and `git` at the left and the other segments at the right, separated by a dim `·`. It starts and ends in the columns of the box and never wraps.

Set the order and the set of segments with `statusLine` in `settings.json`. The default is `cwd`, `git`, `context`, `background`, `subagents`, `cost`, `elapsed`.

| Segment | Shows |
|---|---|
| `cwd` | The working directory, with your home directory as `~`. |
| `model` | The model. Not in the default list, because the hint row shows it. |
| `thinking` | The thinking level. Not in the default list, because the hint row shows it. |
| `context` | The share of the context window in use, for example `1%`, and `5.0k tokens · 1% of 500k` when there is room after the other segments. Without a known window size, it shows the token count. |
| `git` | The branch, followed by the changed files as `+staged ~modified ?untracked`, for example `main +3 ~2 ?1`. Counts of zero are left out, and a clean tree shows only the branch. When the GitHub CLI (`gh`) finds an open pull request for the branch, its number follows the branch as a link to it, for example `feature-x #81 ~2`. The branch, the counts, and the pull request refresh after the first prompt, after each run, on `/new` and `/resume`, and when the terminal window gains focus, in terminals that report focus. |
| `cache` | The cache hit rate of the session, cached input tokens as a share of all input tokens, for example `cache 87%`. It appears once a request has been made, includes subagents, and is not in the default list. |
| `mcp` | The connected and the enabled MCP servers, for example `mcp 1/2`. It is empty when no server is enabled and is not in the default list. It changes when a server connects, fails to connect, or is reconnected, logged in, or turned off from the `/mcp` menu, never on a timer. |
| `background` | `N background` while background commands run. |
| `subagents` | `1 subagent` or `N subagents` while any run, from the moment one starts. |
| `cost` | The cost of the session in dollars, for example `$0.042`, including subagents and compaction summaries. |
| `elapsed` | The time of the current run, while a run is active. |

A red `checks failing` segment marks an exhausted [check gate](extending.md#attempts). A yellow `ro` marks [read-only mode](extending.md#read-only-mode). Both can appear even if you customize `statusLine`.

The hint row shows the model and thinking level. On the right, **Run on: Local** shows the current environment when shortcuts and notices aren’t visible. When the working directory differs from the session directory, the `cwd` segment also shows the session directory. The `git` segment and `@` completion follow the working directory.

## Keyboard shortcuts

Press `?` at an empty prompt for an overview. Any key closes it without taking another action.

| Key | Action |
|---|---|
| Enter | Sends the message. While a reply is running, the message steers it. See [Queued messages and steering](#queued-messages-and-steering). |
| Alt+Enter | While a reply is running, queues the message as a follow-up. Without a run, sends the message like Enter. |
| Shift+Enter, Ctrl+J, or `\` then Enter | Inserts a newline. |
| Ctrl+E | At an empty idle prompt, opens [Run on](#run-on). In an attached session, detaches. With a local draft, moves to the end of the line. |
| Ctrl+G | Opens the message in your editor. See [Edit in your editor](#edit-in-your-editor). |
| Up, Down | Move through the lines of a multi-line message, then through your earlier messages. |
| Ctrl+A | Move to the start of the line. |
| Ctrl+K, Ctrl+U | Delete to the end or start of the line. |
| Ctrl+W | Deletes the previous word. |
| Alt+B, Alt+F | Move by word. |
| Ctrl+P | Switches to the next model in `enabledModels`, wrapping, with the thinking level last used with it. With fewer than two enabled models, it says how to set them. In a menu or picker, it moves the selection instead. |
| Shift+Tab | Switches to the next thinking level the model supports, wrapping, and remembers it for the model. |
| Ctrl+V | Attaches the image on the clipboard to the message. See [Files and images](#images). |
| Backspace at the start of the text | Removes the last attached image. |
| `@` at the start of a word | Opens a menu of subagents and files. See [Files and images](#file-references). |
| `/` at the start of the message | Opens the command menu. See [Commands](commands.md#command-menu). |

### Edit in your editor

Press Ctrl+G to write a long message in your own editor. `axon` opens the text of the input box in the editor that `VISUAL` names, or `EDITOR` when `VISUAL` isn't set, and returns to the session when the editor exits.

- **Save and quit** to put the saved text into the input box. Nothing is sent: press Enter to send it.
- **Quit with an error**, for example `:cq` in Vim, to keep the text as it was.
- **Attached images** stay attached; only the text goes to the editor.
- **Commands with arguments** work, because the variable runs through `/bin/sh`. A graphical editor needs its wait flag, as in `export VISUAL="code --wait"`.
- **A running reply** keeps going while you edit. Its output shows when you return.

With neither variable set, `axon` shows a warning that says to set one.

On macOS, Alt+Enter requires your terminal to send Option as Meta. Shift+Enter requires the terminal to send `ESC [ 13 ; 2 u`; use Ctrl+J if it sends plain Enter instead.

### Stopping and quitting

| Key | Action |
|---|---|
| Esc or Ctrl+C during a reply | Cancels the reply. Queued messages are not sent; they return to the input box. |
| Ctrl+C at a prompt | Clears the text. Press it again at an empty prompt to quit. |
| Ctrl+D at an empty prompt | Quits. |

### Completion menu

| Key | Action |
|---|---|
| Up, Down, Ctrl+P, Ctrl+N | Move the selection. |
| Tab | Puts the selected entry into the prompt, with a trailing space when it takes arguments. |
| Enter | Does the same as Tab, and also runs an entry that takes no arguments or only optional ones, including `/tasks`, `/compact`, and `/handoff`. `/cd`, `/btw`, templates, and skills only complete, so that arguments can follow. For an `@` file menu, Enter inserts the path and does not send the message. For a `/cd` directory, Enter inserts the path, and a second Enter runs `/cd`. |
| Esc | Closes the menu and leaves the text as typed. Enter then sends it as written. |

### Scrolling

| Key | Action |
|---|---|
| PgUp, PgDn | Scroll the transcript by a page less one line. |
| Shift+Up, Shift+Down, Ctrl+Up, Ctrl+Down | Scroll the transcript by one line. |
| Home, End at an empty prompt | Jump to the top or the bottom of the transcript. |
| Ctrl+Home, Ctrl+End | Do the same even with text in the prompt, in terminals that send them. |
| Mouse wheel | Scrolls the transcript three lines per notch. |
| Click on a link | Opens an `http`, `https`, or `mailto` link. See [Rendering](#opening-links). |
| Click on a tool call's header | Opens its saved result in a panel. See [Tools](tools.md#header-and-result). |
| Ctrl+O | Switches the transcript between the quiet view and the detailed view, with every tool call, failure, and run summary. The choice lasts for the session. |

### Text selection

Drag with the left mouse button to select text anywhere on screen. Double-click selects a word, and triple-click selects a whole line. Dragging along the top row or below the transcript scrolls one row per mouse movement.

When you release the button, Axon copies the text to the clipboard and shows `copied N lines` in the hint row. It uses the terminal's OSC 52 and, when found on `PATH`, `pbcopy`, `wl-copy`, or `xclip`.

- Text that Axon wrapped to fit the window is copied as one line.
- Decoration such as the `·` narration marker, the `▸` tool marker, and the `└` gutter is left out.
- The highlight stays until you press a key, click, or resize the window. Esc clears it.
- Dragging inside the input box selects its visible text without editing it.
- Selecting only blank cells leaves the clipboard unchanged.

To use the terminal's own selection instead, set `"mouse": false`. This turns off wheel scrolling and link clicks too.

## Queued messages and steering

Enter steers after running tools finish and before the next model request. Alt+Enter queues a follow-up for when the reply ends. Steering takes priority over follow-ups. The **Pending messages** panel labels them **This turn** and **Next turn**.

Alt+Up restores queued messages to the input box. Cancelling the run with Esc or Ctrl+C also restores them. Queued input skips `UserPromptSubmit` hooks and shares the run summary with the original prompt.

In [`axon attach`](commands.md#axon-attach), you can attach images to an idle prompt. If you steer or queue a follow-up with images during a reply, Axon restores the draft without sending it.

## Side questions

Run [`/btw QUESTION`](commands.md#slash-commands) to ask a side question without changing the conversation. Replace `QUESTION` with your question. The **Aside** panel shows the question while you wait and displays the answer as Markdown.

Press Up or Down to scroll one line, or PgUp or PgDn to scroll a page. Press Esc to cancel a pending question or close the answer. Opening **Agents** or **Tasks** closes the panel and cancels any pending question. The answer isn't saved in the transcript.

## Search

Press Ctrl+F and type to search the loaded transcript, not the entire session file. Search matches a literal substring on one line. An uppercase letter makes the search case-sensitive.

| Key | Action |
|---|---|
| Enter, Down, Ctrl+N | Go to the next match. |
| Shift+Enter, Up, Ctrl+P | Go to the previous match. |
| Esc or Ctrl+C | Close search at the current match. |

## File references

Type `@` at the start of a word to complete a file path relative to the working directory. Completion uses [fsearch](tools.md#search-with-fsearch) if enabled, or `fd` if installed. With fsearch, a bare `@` prioritizes changed and recent files. The `fd` fallback respects `.gitignore` and scans up to 20,000 paths.

The message contains the path, not its contents. The model can open it with `read`. For paths with spaces, completion uses quotes. The menu also offers enabled [subagents](extending.md#subagents). Type `@agent-NAME` to mention one. Replace `NAME` with its name.

## Images

Attach PNG, JPEG, GIF, or WebP images in one of these ways:

- Press Ctrl+V to paste from the clipboard. On Linux, install `wl-paste` or `xclip`.
- Drag files into the terminal or paste paths starting with `/` or `~/`. Axon also accepts `file://` URLs.
- With `axon ask`, pass `--image PATH` for each image. Replace `PATH` with the image file's path.

You can send up to eight images per message. Axon doesn't resize images. The provider can impose its own limits. Prompts sent through `axon attach` must fit in the 64 MiB request frame.

The transcript shows inline markers such as `[Image #1]`, not the pictures. Delete a marker to remove its attachment. Prompt history recalls text only. Session logs store images in the session's `.blobs` directory for reuse on resume.

## Markdown, code, and links

Axon renders Markdown headings, lists, quotes, and tables. Paragraphs can wait until their end so emphasis can span lines. Fenced code uses syntax highlighting for common languages. Set `highlight` to `false` to disable it.

### Mermaid diagrams

Axon draws Mermaid flowcharts, sequence diagrams, and entity relationship diagrams as text when the fence closes. It shows the source if rendering fails, exceeds one second, or produces a diagram too wide for the transcript. State diagrams aren't supported. Set `mermaid` to `false` to always show source.

### Images

When a reply has a paragraph that is only a Markdown image of a local PNG, JPEG, or GIF file, Axon draws the picture in the transcript, up to the transcript width and 20 rows tall. This needs a terminal that supports the kitty graphics protocol with Unicode placeholders, such as kitty, Ghostty, WezTerm, or Rex. In other terminals, or when the file can't be read, Axon shows `[image: alt]`. Set `images` to `false` to always show the text.

### Opening links

Axon underlines links in replies and emits terminal hyperlinks unless `links` is `false`. With mouse reporting enabled, click an `http`, `https`, or `mailto` link to open it. Axon doesn't open `file` links itself. With `mouse` set to `false`, the terminal handles clicks and selection.

## Theme and colors

The default accent is `#A78BFA`. Set `accent` to another hexadecimal color in `settings.json`. Set `theme` to `light` or `dark` to control shading for your messages. The default, `auto`, asks the terminal for its background color and leaves blocks unshaded if it gets no reply. Set `icons` to `nerd` to show a branch icon with Nerd Font version 3 or later.

## Run on

Press Ctrl+E at an empty idle prompt to choose **Local**, a Glia sandbox, or **New sandbox**. Without `glia` on your `PATH`, only **Local** appears. Use the arrow keys to select an entry, Enter to confirm, or Esc to close the picker.

Creating a sandbox uploads your repository, including uncommitted changes and untracked files, and may incur charges. After you confirm, Esc hides progress without stopping creation. Reopen **Run on** to attach later.

Axon opens the sandbox's own session and shows **Run on: Remote** with its task ID. Press Ctrl+E to detach and return to your local session. The remote broker keeps running. Detaching doesn't copy changes back or stop the sandbox. Use `glia fetch` to retrieve changes or `glia stop` to fetch and destroy the sandbox.

## Subagent tree

Active agents appear in a display-only tree. **Lead** means the agent can delegate, even before it starts a worker. **Worker** means it can't delegate, even if you see it at the top level. Names and tasks stay together on the left. Indentation groups workers under their lead. The model follows the name in parentheses. Elapsed time and tokens follow the task. Open `/agents` to see current activity. Model labels such as `Astra 6.3` are for display only. Use the original ID (`gpt-6.3-astra`) in configuration. Each row excludes its workers' tokens. Axon hides details as space runs out. Workers nest under their lead, with a summary when the window can't fit every worker. Open [`/agents`](extending.md#the-agents-view) to inspect or stop a running agent.

## Terminal status

Interactive Axon reports `idle`, `working`, `blocked`, `done`, or `error` using the Program Status Protocol (OSC 7501). Reports carry `app=axon` and can include a one-line preview. Axon clears the status on exit. `axon ask` doesn't report terminal status.
