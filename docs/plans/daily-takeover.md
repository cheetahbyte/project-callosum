# Daily use, from 999d2b1

- Streaming owner: existing .worktrees/stream desktop views and tests, verify Swift delivery, scroll, interrupt and reconnect against 0076. Integrate first.
- Session owner: .worktrees/options, 0081, CLI and Go project session launch, placement and controls. Audit CLI first. Test parallel isolated checkouts and refusal directly and through CLI.
- Question owner: .worktrees/questions, 0082, Go question lifecycle, inference tool, delivery and desktop choices. Test routed answers, failures and reload. Keep additions separate from session launch logic; coordinate any shared registration edits at integration.
- Each owner records spec and decision before new behavior, adds focused tests and runs relevant race checks. Lead owns index, combined desktop and Go checks before main. No dependency between questions and new launch options: route using existing originating chat.
