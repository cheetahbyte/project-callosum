# Callosum website

A coming soon page, prerendered as static files. The two halves of the logo aren't connected yet: press and hold the panel, or hold Space on it, to join them. They also join after a few seconds. Then a week with one assistant plays out; edit them in `src/components/Teaser.tsx` and keep them true to the specifications.

## Develop

Needs [Bun](https://bun.sh). From the repository root:

```sh
mise run website:dev     # http://localhost:4317
mise run website:build   # static files in apps/website/dist/client
mise run website:test    # browser tests against the production build
```

The tests need Playwright's browsers once: `bunx playwright install chromium webkit` in this directory.

## Deploy

`mise run website:deploy` tests the production build and, only if that passes, publishes it to Cloudflare Workers as static files. It goes live immediately and is public. Sign in once with `bunx wrangler login`. The Worker's name and settings are in `wrangler.jsonc`; caching is in `public/_headers`.

## The full site

[`later/`](later/README.md) holds the full site with its interactive demos. It is not built, tested or published.
