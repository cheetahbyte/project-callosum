# Axon TUI

Axon TUI is the terminal client of Callosum. This glossary defines its own terms. Callosum's are in the [project glossary](../../GLOSSARY.md).

## Language

**Axon TUI**:
The product. Its executable is `axon`.
_Avoid_: Axon agent, Axon engine

**Native engine**:
The agent engine that earlier Axon versions contained. It is not part of this tree.
_Avoid_: Local mode

**Direct fetch**:
Retrieval of readable page content without executing the page's JavaScript.
_Avoid_: Static browser

**Rendered fetch**:
One-shot retrieval of readable page content after the page's JavaScript executes. A rendered fetch is not an interactive browsing session.
_Avoid_: Browser automation, browser session
