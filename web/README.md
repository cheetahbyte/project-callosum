# Callosum web

Run `bun install --frozen-lockfile` and `bun run dev` in this directory.

This is a mock with sample data and simulated replies. It does not connect to a host, and a reload resets it. Open the MiniPC menu in the sidebar to preview the offline state.

`bun run check` checks TypeScript. `bun run build` produces the React SPA in `dist/`.

Components use shadcn/ui on Base UI ([decision](../docs/adr/0028-web-interface-styling.md)). Add components with `bunx shadcn@latest add <name>` and icons with `bunx --bun lunicons-cli add <name>`. Replace any `lucide-react` import with `@/components/icons`.
