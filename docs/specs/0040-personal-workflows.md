# 0040 — Personal workflows across clients

Proposed integration gates for M5–M9. An explicit owner stays alive; no hidden daemon, auto-publish or replay. Agents remain trusted (ADR 0011); remote credentials authenticate a client, not a tool policy.

A. A returning user can follow future assistant results without polling manually. Watch the current checkout, emit each new terminal work ID once per connection, suppress preexisting work. No prompt or memory content. A quiet interval must not launch inference.

B. Ask one assistant about its active work and continue an identified responsibility's exact conversation. Never guess between ambiguous targets or silently steer an unrelated run. Search previously saved assistant work by scoped attribution without copying raw history into model context. No implicit memory writes.

C. Pair an explicitly started computer, inspect it from an actual execution and see the operation trace. A separately managed disposable environment has its own identity and lifetime, survives a client disconnect and can be retired only by verified identity. Do not equate checkouts with computers.

D. An authenticated browser and messaging client can observe and continue a hosted conversation. Use stable IDs and exact revision pins, no automatic retry after uncertain dispatch. Revoke clients individually; reconnect without starting another run. Never log secrets, never expose an unauthenticated network listener. Keep deployment explicit and local-first.

These are independently testable increments, not claims that all of personal memory, computer control or omnichannel access is complete.
