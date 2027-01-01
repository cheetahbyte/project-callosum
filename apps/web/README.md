# Callosum web

Run `bun install --frozen-lockfile` and `bun run dev` in this directory.

`bun run dev` shows a mock with sample data and simulated replies. It does not connect to a host, and a reload resets it. Open the MiniPC menu in the sidebar to preview the offline state.

## Real conversations

`bun run dev:live` shows the conversations of a running host. It can only read. From the repository root, with `SOCKET` set to the host's absolute socket path:

```sh
(umask 077; openssl rand -hex 32 > ~/.callosum/web-token)
go run ./cmd/callosum web --socket "$SOCKET" --token-file ~/.callosum/web-token
```

Then, in this directory:

```sh
CALLOSUM_WEB_TOKEN_FILE=~/.callosum/web-token bun run dev:live
```

The development server adds the token, so the page never sees it. While it runs, any program on this computer can read your conversations through it.

`bun run test` checks the page against `src/live/samples`, which the Go tests in `internal/web` write. After changing a response, run `go test ./internal/web -run ReadRoutes -update` from the repository root.

## Checks

`bun run check` checks TypeScript. `bun run build` produces the React SPA in `dist/`.

Components use shadcn/ui on Base UI ([decision](../../docs/adr/0028-web-interface-styling.md)). Add components with `bunx shadcn@latest add <name>` and icons with `bunx --bun lunicons-cli add <name>`. Replace any `lucide-react` import with `@/components/icons`.
