# Lunicons in public and open-source projects

**A licensed open-source app can ship the Lunicons it actually uses. The icons do not become open source, and the app cannot redistribute them as an icon library.** The [Terms of Service][terms] control; the [license page][license] summarizes them.

| Distribution | What the terms allow |
| --- | --- |
| **Public application source** | A license holder may check the used SVGs or icon components into a public repo whose source is under an open-source license. Add a root notice in `LICENSE`, `NOTICE`, or `README` naming Lunicons, identifying the files or folder, and stating that the project's license does not cover them. A public repo alone is not enough: the exception requires an open-source license. [Terms][terms] |
| **Bundled application** | The same exception covers published packages and builds of the open-source app, not just its repo. Recipients can use the icons as part of the project or a fork, including commercial self-hosting, without buying a license. Lunicons grants that permission directly; reuse elsewhere needs a separate license. The terms also allow use in commercial apps and finished client work, but do not grant general permission to hand out raw files outside the open-source exception. [Terms][terms] |
| **Library or asset redistribution** | Do not ship the whole pack, sublicense the icons, or offer them for others to use in their own work as an icon set, library, font, or package. An app package containing icons it uses is different from a package supplying those icons to consumers. [Terms][terms] |

**MCP is a delivery method, not a license.** The [official docs][docs] say 135 icons are available without a key; that is free access, not an open-source redistribution grant. The published open-source exception requires a license. Keep `LUNICONS_KEY` out of source and releases; use the [vendor's sample notice][license] for the actual icon paths.

[terms]: https://lunicons.app/terms
[license]: https://lunicons.app/license
[docs]: https://lunicons.app/docs#cli
