# Ask the user during a turn

Status: Proposed for integration.

An interactive assistant can ask for a decision without guessing or requiring an unrelated follow-up. The desktop lists the waiting question with the asking assistant and its originating chat. Pick one option, or write your own answer. A recommendation has a reason and is never preselected. Optional plain-text previews can be compared side by side before choosing.

Project work started from an assistant or dedicated project chat sends its questions back through that originating chat's route, not whichever chat happens to be selected. The answer returns directly to the waiting tool call; it does not start another run or count as a new chat message.

The runtime stores the question before showing it and commits one exact response before delivering it. Reopening the client against the same running owner rediscovers waiting questions. Interrupting or timing out the run closes the question. A dead owner is not replayed; its questions cannot be answered. No remote image fetch, hosted transport, automatic defaults, or crash-resume of a model turn in this slice.

## Acceptance

- A scripted assistant starts project work; an independently opened client sees the question with the original chat ID and the option recommendation and previews. An invalid reply does not consume it; the valid answer reaches the requesting model turn.
- Competing clients cannot both answer. A cancelled or abandoned turn cannot accept an answer, and a client reload does not start inference.
- In desktop, compare previews, send a choice or custom text, and see an actionable error if another client answered first.

## Reproduce locally

Run `go test -race ./internal/runtime -run 'TestQuestion'` for the scripted question lifecycle and `swift test --package-path apps/desktop-old --filter UserQuestion` for the desktop command contract. For a manual check, start a local assistant chat and have it ask for a decision between two designs with previews. Open **Questions** from the window toolbar, compare the variants, and submit a custom answer. For CLI-only testing, opt in with `assistant chat --questions` or `project chat --questions`, then use `question list` and pipe `{"option_id":"…"}` or `{"custom":"…"}` to `question answer ID` from a second terminal.
