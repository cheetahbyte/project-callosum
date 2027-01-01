# Can another runtime implement Callosum 0.1 from the contract alone?

**Result.** Yes for the tested stdio workflows. An independent C++26 runtime passed the existing probe and nine withheld scenarios on the first attempt. That result supports the core interaction model. It does not establish conformance for every method, transport or failure mode.

## Experiment

A fresh GPT-6.2 Sol agent received a separate directory containing the [0.1 specification](../protocol/README.md), OpenRPC catalog, JSON Schema, public examples, versioned fixtures and the GCC compiler profile. It received no implementation files, prior conversation or executable test drivers. The agent was instructed to work only from these inputs and installed tools. The isolation was by instructions and directory layout on a shared machine, without an OS sandbox.

The task was to produce a real stdio implementation with a deterministic offline provider, durable state, modern C++ and enforced language contracts. The agent chose its storage and dependencies. The parent prepared the [external checks](../protocol/conformance/interop.py) separately and froze them before testing. No observed test failures were fed back to obtain the first result.

## Evidence

| Check | First independent Release build |
| --- | --- |
| [Existing probe](../protocol/conformance/probe.py) | Passed discovery, pipelined duplicate admission, changed-input conflict, revisions, paused queue editing, cancellation and terminal delivery. The optional attachment path did not run. |
| [Nine withheld scenarios](../protocol/conformance/interop.py) | 9/9 passed, including a forced process stop after a durable acknowledgement, retry before checking a stale revision, a fork with an obsolete head and frozen pagination. |
| [Provider-specific scenarios](../protocol/conformance/sol_scenarios.py) | 5/5 passed. Covered progress and recovery from failure, answering a question after restart, snapshot isolation, refusal of unsupported parallel execution and absence of an ephemeral marker from retained files. These checks use the provider's own scripted prompts. |
| Internal contracts | GCC 16.2 compiled with `-std=c++26 -O3 -DNDEBUG -fcontracts -fcontract-evaluation-semantic=enforce`. An isolated copy rejected a completed-to-running transition with a precondition violation. Injecting an off-by-one return in its revision update triggered the postcondition. Both terminated with SIGABRT. The delivered code contains no injected fault. |

The initial executable's SHA-256 was `184776b0f2bea43be4d6e071786b8d6a89571808322d63112c1044a954c1a990`. This identifies the first local artifact, independent of later packaging or rebuilds.

The earlier [paused-queue prototype](../../src/runtime/README.md) passed the narrow probe but failed four of the nine broader scenarios. Correcting validation precedence brought it to six. Its three remaining gaps are standalone execution with history, branch forking and pagination. This comparison shows why passing a single happy path is insufficient.

## What to settle before relying on interoperability

The [independent implementer's notes](../../src/independent/FINDINGS.md) explain the choices in detail. Three additional observations below come from calls outside the pass counts. Treat them as review findings. The frozen standard was left intact.

| Case | Observed behavior | Recommendation |
| --- | --- | --- |
| Fork a branch, complete one run there, then preview deletion of the fork with the default `owned` scope | The plan includes the branch, queue, run and two items. The [ownership rules](../protocol/specification/history.md#lifetimes-and-deletion-boundaries) assign the branch its queue and the conversation its runs. | Specify the exact affected set in a fixture. Preserve the conversation-owned run and items. Define how clients resolve the deleted branch reference. Treat the wider cascade as an implementation divergence until resolved. |
| Read page one with a limit of one, reopen the same local runtime immediately and continue the listing | Sol returns `cursor_expired` within the advertised 60 seconds. Its frozen pages are connection-local. Event cursors have a different lifetime. | Specify whether closing the connection ends a frozen listing. If so, state that the reported lifetime is an upper bound and clients must restart the list. |
| Pause the same queue twice with fresh keys and current revisions | The second pause advances the revision from 4 to 5 without a state change. | Define whether a no-op changes a revision or emits an event. Clients currently have to tolerate both. |

Two unresolved cases deserve fault fixtures. When shared branch history outlives a run's retention deadline, define which item payloads remain readable. When several subscriptions share one slow connection, specify whether a reset may affect all of them.

## Reproduce

From the repository root, use a fresh Release build and a temporary directory. These tests require Python, uv, GCC 16, CMake and Jansson. The test tools create and stop only processes they launch. No provider credentials are needed.

```sh
work=$(mktemp -d)
CXX=g++-16 cmake -S src/independent -B "$work/build" -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=ON
cmake --build "$work/build" --parallel
ctest --test-dir "$work/build" --output-on-failure
suite=docs/protocol/conformance
server="$work/build/sol"
uv run --with-requirements "$suite/requirements.txt" python -B "$suite/probe.py" --stdio "$server" --state "$work/probe.json"
uv run --with-requirements "$suite/requirements.txt" python -B "$suite/interop.py" "$server" --state '{store}'
uv run --with-requirements "$suite/requirements.txt" python -B "$suite/sol_scenarios.py" "$server" --state '{store}'
```

## Interpretation

The protocol test and language contract tests answer separate questions. The first checks whether peers agree on observable behavior. The second catches broken internal assumptions. Malformed input must receive a protocol error before it can reach an internal precondition.

The [C++ contracts draft](https://eel.is/c++draft/basic.contract.eval) permits several evaluation semantics. We selected [GCC's enforcement option](https://gcc.gnu.org/onlinedocs/gcc/C_002b_002b-Dialect-Options.html) explicitly. This is a project build choice. It does not make contracts mandatory on every C++ function.

No live inference, external tools, network enrollment, multi-client concurrency across simultaneous connections, power loss or performance parity was tested. The forced termination case checks a process crash. A retained-file scan cannot prove the absence of all transient writes. This is an interoperability experiment, separate from a migration decision.
