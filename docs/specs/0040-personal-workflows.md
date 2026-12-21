# 0040 — Personal workflows across clients

Proposed integration gates for M5–M9. An explicit owner stays alive; no hidden daemon, auto-publish or replay. Agents remain trusted (ADR 0011); remote credentials authenticate a client, not a tool policy.

A. A returning user can follow future assistant results without polling manually. Watch the current checkout, emit each new terminal work ID once per connection, suppress preexisting work. No prompt or memory content. A quiet interval must not launch inference.

B. Ask one assistant about its active work and continue an identified responsibility's exact conversation. Never guess between ambiguous targets or silently steer an unrelated run. Search previously saved assistant work by scoped attribution without copying raw history into model context. No implicit memory writes.

C. Pair an explicitly started computer, inspect it from an actual execution and see the operation trace. A separately managed disposable environment has its own identity and lifetime, survives a client disconnect and can be retired only by verified identity. Do not equate checkouts with computers.

D. An authenticated browser and messaging client can observe and continue a hosted conversation. Use stable IDs and exact revision pins, no automatic retry after uncertain dispatch. Revoke clients individually; reconnect without starting another run. Never log secrets, never expose an unauthenticated network listener. Keep deployment explicit and local-first.

These are independently testable increments, not claims that all of personal memory, computer control or omnichannel access is complete.

## C-disposable — managed container proof (#16)

The headless Go runtime is opt-in via `Options.Disposable`. Construct the provider
with `computer.NewDockerDisposable`: supply an absolute Docker CLI path, a
stable owner scope unique on the selected Docker engine, and the full ID of a
trusted, preloaded Linux image containing `/bin/echo` and declaring no volumes.
The operator controls the CLI, Docker context and engine. Owner labels prevent
accidental cross-owner operations; they do not protect against a Docker
administrator or another caller with access to the engine.

`ProvisionDisposable` creates a container and runs one fixed task that emits
`callosum-disposable-ok`. It does not pull an image, grant privilege, mount host
data, publish ports, or accept a workspace or arbitrary command. The container
remains on the engine after the task exits. A new runtime using the same engine
and owner can `InspectDisposable` by full ID, without running the task again.
`RetireDisposable` rechecks identity and ownership and removes only that inactive
container, without forcing a stop or touching volumes, images, or other containers.

An uncertain dispatch is never retried or automatically cleaned up. Provision
returns the ID on later failure only if creation was verified; inspect that ID
to resolve its current state. If there is no verified ID, reconcile separately
as the engine operator rather than blindly provisioning again. There is no client
command, agent tool, workspace mapping, or storage migration.

Proof: `go test ./internal/runtime -run ^TestDisposable` exercises the runtime
against a synthetic subprocess engine that stores only test data in temporary
directories. It covers reconnection, exact-ID and owner checks, unsafe image
refusal, explicit retirement, and no retry after uncertain results. Live Docker
interoperability is not part of this proof.
