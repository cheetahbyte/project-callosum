# Callosum web

Run `bun install --frozen-lockfile` and `bun run dev` in this directory.

`bun run dev` shows a mock with sample data and simulated replies. It does not connect to a host, and a reload resets it. Open the MiniPC menu in the sidebar to preview the offline state.

The Callosum favicon is blue on both dev servers and untinted in production. For an amber preview build, run `ENV_STYLES_ENV=preview bun run build`.

## Real conversations

`bun run dev:live` shows the conversations of every project in your data directory. You can send messages, and they start real work. To use it, see [the web interface](../../docs/web-api.md). To work on it, run `go run ./cmd/callosum web` from the repository root and `bun run dev:live` here. Set `CALLOSUM_WEB_URL` if the server uses another address.

`bun run test` checks the page against `src/live/samples`, which the Go tests in `internal/web` write. After changing a response, run `go test ./internal/web -run ReadRoutes -update` from the repository root.

## Checks

`bun run check` checks TypeScript. `bun run build` produces the React SPA in `dist/`.

Components use shadcn/ui on Base UI ([decision](../../docs/adr/0028-web-interface-styling.md)). Add components with `bunx shadcn@latest add <name>` and icons with `bunx --bun lunicons-cli add <name>`. Replace any `lucide-react` import with `@/components/icons`.
