# Daily terminal plan

Spec: [0020](../specs/0020-terminal.md). Worktree `.worktrees/axon-daily`, branch `callosum/axon-daily`. Goal: `callosum` with no arguments on a terminal is the interactive session, with no second binary, and input typed during a run is used instead of discarded.

## Slices and ownership

| Slice | Owner paths | Depends on |
| --- | --- | --- |
| A. Line editor | `internal/terminal/lineedit/` (new, no other imports from this module) | nothing |
| B. One binary | `cmd/callosum/`, removal of `cmd/callosum-tui/`, the banner and error prefix strings in `internal/terminal/`, README usage | nothing |
| C. Live input | `internal/terminal/` except `lineedit/`, pseudo-terminal tests in `cmd/callosum/` | A and B |
| D. Spec, proof, checks | `docs/`, README | C |

A and B run in parallel. C starts after both are integrated.

## B. One binary

- `callosum` starts the session when there are no positional arguments and either `--interactive` is given or stdin and stdout are both terminals. Allowed flags then: at most one tool flag, `--max-requests N`, `--max-calls N`, `--timeout D`, `--resume ID`, `--interactive`. Any other flag is a usage error (status 2).
- Unchanged for scripts: with no arguments and stdin or stdout not a terminal, `callosum` prints usage and exits 0; `callosum --read-only` there stays a usage error. `--help` always prints usage. `--interactive` with stdin not a terminal reads one prompt per line until EOF.
- Turns run the current executable (`os.Executable()`); there is no lookup, `--callosum` or `CALLOSUM_BIN`.
- Default access is no tools. The banner and prompt always name the access.
- Tests use the real binary built once per test package, never the re-executed test binary, so the session's turns need no test seam.

## A. Line editor contract

```go
package lineedit

// Editor is a line editor without I/O: feed it the bytes a terminal in
// raw mode sends and it returns what the user asked for.
type Editor struct{ /* ... */ }

func New() *Editor

type Kind int

const (
	Submit    Kind = iota // Enter: Text is the message; the buffer is now empty
	Interrupt             // Ctrl-C (0x03); the buffer is unchanged
	EOF                   // Ctrl-D on an empty buffer
	Truncated             // input beyond Limit was dropped; reported, never silent
)

type Event struct {
	Kind Kind
	Text string
}

// Limit is the largest buffer in bytes.
const Limit = 256 << 10

func (e *Editor) Feed(input []byte) []Event // sequences and characters may be split across calls
func (e *Editor) Text() string
func (e *Editor) Set(text string)  // replace the buffer, cursor at the end
func (e *Editor) Clear()
func (e *Editor) Remember(text string) // add to history; blank and consecutive duplicates are ignored
// View renders the buffer in one row of at most width cells, scrolled
// horizontally to keep the cursor visible, and returns the cursor's cell.
func (e *Editor) View(width int) (row string, cursor int)
```

Behavior:

- **Submit.** CR or LF submits the buffer as typed, except: a `\` directly before the cursor at the end of the buffer is replaced by a newline instead (continuation); a blank buffer submits nothing and stays empty. Ctrl-J is LF only when it is not how the terminal sends Enter, which cannot be told apart, so Ctrl-J submits too; Alt+Enter (`ESC CR`) and Shift+Enter (`ESC [ 13 ; 2 u`) insert a newline.
- **Paste.** Between `ESC [ 200 ~` and `ESC [ 201 ~` everything is inserted as text: CR LF and CR become a newline, tabs stay, other control characters and escape sequences are dropped, nothing submits. An unterminated paste keeps pasting. Without bracketed paste, a CR or LF that is followed by more input in the same `Feed` call is pasted text too: it inserts a newline and does not submit. Only a line end that is the last byte of a `Feed` call submits.
- **Editing.** Left, Right, Home, End, Ctrl-A, Ctrl-E, Ctrl-B, Ctrl-F; word moves with Alt-B, Alt-F, Ctrl-Left, Ctrl-Right, Alt-Left, Alt-Right; Backspace (0x7f and 0x08), Delete (`ESC [ 3 ~`), Ctrl-D on a non-empty buffer deletes forward; Ctrl-K, Ctrl-U (within the current line), Ctrl-W. Moves and deletions work on whole characters (runes), never part of one.
- **History.** Up and Down (and Ctrl-P, Ctrl-N) first move between the lines of a multi-line buffer, then through remembered messages. The unsent draft is kept while browsing and comes back below the newest entry. Editing a recalled entry edits a copy.
- **Never garbage.** Unrecognized escape sequences and control characters are dropped whole, also when split across calls. A lone `ESC` does nothing. Invalid UTF-8 is dropped; a character split across calls is kept whole.
- **View.** Newlines show as `⏎`, tabs as one space. Wide characters take two cells and combining marks none.
