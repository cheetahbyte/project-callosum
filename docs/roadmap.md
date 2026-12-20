# Roadmap

Each milestone ends in a demonstration. Order can change as we use Callosum. Keep Axon, Crumble and Cortex operational independently; no compatibility or cutover deadline.

| Milestone | Demonstration |
| --- | --- |
| M0 · Foundation | Build and test a standalone command offline. Trace the first proposed behavior to source research and acceptance checks. |
| M1 · Intelligence | Give the CLI a failing test in a disposable checkout. Watch the agent inspect, edit and retest it. Interrupt a separate run and inspect the outcome and reported usage. |
| M2 · Continuity | Reopen a conversation and recover interrupted work without blindly replaying side effects. |
| M3 · Agency | Answer a side question during active work, redirect that work and delegate a check. Run scheduled commands without invoking a model unless needed. |
| M4 · Connectivity | Observe one hosted execution from two clients and reconnect without duplicating work. |
| M5 · Computers | Provision an isolated computer, perform authorized remote actions and handle a disconnect. |
| M6 · Everyday use | Use the terminal for routine Callosum development. Start using earlier slices as soon as practical. |
| M7 · Persistent assistants | Assign an ongoing responsibility, leave, and inspect results and decisions on return. |
| M8 · ADE | Review an agent’s work and continue in the exact checkout from the native desktop. |
| M9 · Access | Use web and messaging clients with a self-hosted runtime. |

## First M1 slice

Stream one Soma response through the command, including an observable failure and cancellation path. Prove it against a controlled endpoint before an opt-in live smoke test. No tools, database, daemon or TUI required yet. Then add the tool loop and local actions. Observability applies to every slice, not just the final demo.

[Specification workflow](specs/README.md) · [Engineering guide](engineering.md)
