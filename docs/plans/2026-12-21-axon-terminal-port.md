# Axon terminal port continuation

Scope: Go terminal only, following [interactive terminal](../specs/0020-terminal.md) and the [parity inventory](../research/axon-terminal-parity.md). Keep `../axon` read-only. Retain the Callosum runtime contracts, one-shot and piped output, and Ctrl-C/draft behavior tracked by #17.

| Slice | Owner | Proof |
| --- | --- | --- |
| Frame and transcript rendering | Worker: `render.go` and new frame/render files | Focused renderer and streaming regressions |
| Composer | Worker: `lineedit` | Focused editing and viewport tests |
| Transcript search | Worker: new search-only files | Focused matching, navigation, safe display tests |
| Model and resume picker data | Worker: new transport adapter and picker files | Structured provider/store tests; no diagnostic parsing |
| Session integration | Lead: `editor.go`, `session.go`, interactive entry point and integration tests | Focused editor/PTY tests; preserve existing behavior |

Search and pickers are transient editor views; they must never dispatch a turn or lose the draft. Actual data continues to come from the runtime. Integration consumes composer, search and picker APIs once the independent slices are ready.
