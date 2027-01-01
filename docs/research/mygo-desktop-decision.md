# Should Callosum keep MyGo on the Mac?

**Keep the Go runtime and MyGo shell. Retain the native renderer for the next workflow milestone, with a specific test for replacing it.** The most consequential failures occur before the renderer gets any data. There is also one measurable editor limitation. We can work around it without a fork.

Proposed decision · 2026-12-29 · Callosum `55b6e53` · [MyGo v1.0.0-beta.18](../../go.mod#L11) · Go 1.27.5, darwin/arm64. See the [app-level experiments](../../experiments/desktop-workflows/README.md) and [implementation plan](../plans/2026-12-29-codex-workflows.md).

## Which problems would a different renderer fix?

| User experience | Evidence | Action |
| --- | --- | --- |
| A running task disappears from Today | [Recents](../../apps/desktop/destination.go#L440) merges hosts. [Today](../../apps/desktop/today.go#L20) reads the local runtime only. | Make the same work discoverable through all connected clients. Preserve each run's owner and surface partial results. |
| A remote edit cannot be inspected | [Review](../../apps/desktop/app.go#L994) returns before loading a diff. [Terminal](../../apps/desktop/tabs.go#L154) declines a remote workspace before creating the terminal. | Deliver the right checkout's diff first. For a terminal, MyGo already accepts a [bidirectional stream with resize](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/plugins/terminal/terminal.go#L97-L108). The runtime must provide authorized shell I/O, lifecycle and recovery. Keep refusals until it can. |
| Coming back loses focus or reading position | [New chat](../../apps/desktop/app.go#L352) explicitly focuses the composer. [Navigation](../../apps/desktop/app.go#L367) replaces the view. [The list](../../apps/desktop/thread.go#L160) starts at its end, as [specified by MyGo](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/ui/list.go#L1081-L1090). | Save the visible turn and offset per conversation. Restore the intended focus owner. Let explicit links to runs and waiting questions take precedence. |
| Feedback should target a changed line | The app [renders a partial unified patch](../../apps/desktop/review.go#L162). The pinned [diff editor](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/docs/ui/diff-viewer.md#editing-and-review) offers selections, annotations and gutter buttons. They differ on deleted lines. | Use line selection plus a keyboard-accessible comment action. Verify the side and revision before sending feedback. |

The [interaction measurements](../../experiments/desktop-workflows/README.md#cost-of-a-headless-interaction) include 500 saved turns. Median per-trial p95 for a stream update stayed below a millisecond in the test renderer. Rechecking 2,000 unchanged turns costs substantially more in [Callosum's matching loop](../../apps/desktop/app.go#L521). This separates one application cost from the widget measurements. It cannot establish native key-to-screen latency.

## A real editor constraint

The [reproduction](../../experiments/desktop-workflows/testdata/diff_test.go) loads two replacements at lines 3 and 130 with Callosum's wrapping and fit settings. It hovers line 130, activates the offered button, selects the same row by line number and edits an inline comment across a resize. Ten runs of each case gave the following results.

| View and line | Gutter button targeted intended side | Line number targeted intended side and draft survived resize |
| --- | ---: | ---: |
| Unified deletion | 0/10 | 10/10 |
| Unified addition | 10/10 | 10/10 |
| Split deletion | 10/10 | 10/10 |
| Split addition | 10/10 | 10/10 |

Hovering the unified deletion offered a button on the replacement line. MyGo [mounts the old-side button only in split view](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/ui/editor/diffmount.go#L545-L552). [Line selection recognizes deletions](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/ui/editor/diffside.go#L420-L427). The test records the button result and asserts the selection path. It stops before sending a comment.

Both controls returned zero-based patch index 1. [The patch buffers omit unchanged gaps](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/ui/editor/patch.go#L333-L351). Map each side through the hunk headers and bind feedback to checkout, revision, path, side and real file line. If the file changed or a range crosses omitted lines, request reselection. Never guess the target.

Nine focused upstream tests also passed, covering IME composition, accessibility editing, growing lists, selection during Markdown streaming, diff annotations and terminal connections. Run from the repository root. Search the full output file printed by `trs` for `FLOW diff` to see the button limitation.

```sh
trs go test -mod=readonly -count=10 -v experiments/desktop-workflows/testdata/diff_test.go
trs go test -mod=readonly -count=1 -v github.com/egoist/mygo/ui github.com/egoist/mygo/ui/editor github.com/egoist/mygo/ui/markdown github.com/egoist/mygo/plugins/terminal -run '^Test(TextAreaIME|AccessibilityEditsPartOfLongText|ListFollowEndRowsGrow|DiffAnnotationKeyKeepsFocusedInputAcrossLineMove|PatchGutterFitsLineNumbers|SelectionSurvivesStreaming|StreamMatchesView|MirrorResize|ShellIntegrationConnRestoresMouse)$'
```

These are headless tests. The app uses a [custom text field configuration](../../apps/desktop/composer.go#L81) and [streaming Markdown](../../apps/desktop/thread.go#L223). MyGo supplies [input methods](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/docs/ui/input.md#input-methods-clipboard-and-urls) and an [accessibility tree](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/docs/ui/accessibility.md). Actual candidate windows, VoiceOver order, frame timing and long-session memory remain unverified.

## Cost of changing course

A source count at `55b6e53` found 49 of 63 desktop Go files importing MyGo directly, excluding tests and the six preview files. Of those 63, 32 contain `ui.Signal[`. Among 50 test files, 46 reference `.open(`, `.paired(` or `ui.NewTester`. These counts indicate how much code to inspect for a migration. The [view state](../../apps/desktop/app.go#L107) and [test fixture](../../apps/desktop/app_test.go#L178) explain the coupling. Keep the [owner connection](../../apps/desktop/link.go#L36) and [Go runtime contract](../engineering.md#runtime-ownership) reusable in every option.

| Candidate | What it buys | What it costs and when to choose it |
| --- | --- | --- |
| Native MyGo | Existing desktop journey tests, editor, terminal, menu bar, [Keychain and notifications](../../apps/desktop/main.go#L35). | The [beta toolkit](../specs/0011-clients.md#mygo-desktop-0087) draws its own controls. Retest pinned upgrades for input, accessibility and patch mapping. Prefer this while the workflow passes without private patches. |
| MyGo with a React/TypeScript window | [MyGo supports both window types](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/docs/README.md) and [generated bindings](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/docs/bindings.md). A WKWebView can test browser text editing and selection while keeping the shell. | First challenger. Build one complete thread window against a narrow Go service. Restrict bindings to packaged content, retain credentials in Go and account for editor, terminal, clipboard and test integration. Reuse [existing web tooling](../../apps/website/package.json#L5) without adding JS to ordinary Go checks. |
| Electron | A consistent Chromium renderer, web components and [separate renderer processes](https://www.electronjs.org/docs/latest/tutorial/process-model). | Rebuild shell integration, updater, process supervision and IPC. Measure all child processes. Consider only if the web prototype wins and WebKit itself blocks a required workflow. |
| SwiftUI and AppKit | Direct Mac text and system control integration via [NSViewRepresentable](https://developer.apple.com/documentation/swiftui/nsviewrepresentable). | For a single input blocker try an [AppKit text view](https://developer.apple.com/documentation/appkit/nstextview) first through [MyGo's NSView support](https://github.com/egoist/mygo/blob/v1.0.0-beta.18/native/native.go#L73-L80), as the app already embeds a [switch](../../apps/desktop/switch_darwin.go#L46). A full return to the [removed Swift client](../specs/0011-clients.md#mygo-desktop-0087) requires rebuilding the Go boundary and current behaviors. |
| Browser client | Deploy a UI independently for hosted work, useful for [issue 20](https://github.com/cheetahbyte/project-callosum/issues/20). | Needs its own authenticated connection and explicit local integration strategy. A browser page alone does not install a runtime or update a Computer. |

**Distribution is a separate choice.** [The current release script](../../scripts/release-mygo-desktop.sh#L27) couples publishing to one [update feed](../../apps/desktop/mygo.json#L19). Keep [local development](../../apps/desktop/README.md#L12) independent, automate signed, notarized builds for opt-in testers and isolate the stable feed. [Apple's automated check](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution) also applies to [distributing Electron on macOS](https://www.electronjs.org/docs/latest/tutorial/code-signing). Changing the renderer alone would leave this workflow intact.

## When to switch

These targets are provisional. First retest the corrected native workflow. If a failure persists in a minimal widget example, compare one isolated alternative using the same scripted run, Mac, window dimensions, display scale and release build settings.

1. Stream the same Markdown into a 500-turn thread. Type while it grows, read earlier content, switch between two cached threads, comment on a deletion, resize and reconnect. Alternate candidates across three trials each, with at least 100 keystrokes and 100 switches per trial. Record event-to-visible-frame latency using the same timestamped input and display recording. Report per-trial p95, dropped inputs, idle CPU, peak memory across processes, time to first editable draft and change-to-relaunch time.
2. Target p95 at most 50 ms for keystroke to visible text and 150 ms for warm switch to usable draft. Require zero lost drafts, wrong lines, duplicated sends or wrong workspaces. Test Japanese IME confirmation without submission, keyboard-only navigation, VoiceOver announcement and clipboard behavior on a real Mac.
3. Recommend migration only if a renderer-specific correctness blocker survives a focused fix or a latency target fails in at least two trials, and the alternative passes all three trials. Record implementation effort and review resource regressions before adoption. Keep the native window selectable during evaluation. Roll back by disabling the experimental window, preserving the same runtime, stored data, credentials and update channel.
