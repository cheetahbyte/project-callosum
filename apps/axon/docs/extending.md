# MCP servers and skills

Axon keeps the configuration and sign-ins of your MCP servers. The Callosum host reads them and runs the servers.

## MCP configuration

Axon and Callosum read `~/.agents/mcp.json` and `mcp.json` in the [config directory](configuration.md#config-directory). Servers are merged by name. An entry in the config directory replaces the whole shared entry, including with `"enabled": false`. A project's own `mcp.json` is never read.

```json
{
  "mcpServers": {
    "files": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "~/notes"] },
    "docs": { "url": "https://example.com/mcp" },
    "old": { "url": "https://example.com/old/mcp", "enabled": false }
  }
}
```

| Key | Meaning |
|---|---|
| `command`, `args`, `env` | Start a stdio server. |
| `url`, `headers` | Connect to a Streamable HTTP server. |
| `transport` | `stdio`, `http` or `streamable-http`. The legacy SSE transport is not supported. |
| `enabled` | `false` skips the server. |
| `exposure` | Leave it out. `codemode`, `direct`, `deferred` and `codemode-deferred` all mean the same here; `hidden` makes the server unavailable. |

### What Callosum accepts

Callosum reports an entry as unavailable when it can't keep its meaning:

- `${NAME}` in `env` or `headers`. Callosum can't read Axon's environment.
- `toolExposure`, `"exposure": "hidden"` or an unknown `exposure`.
- The SSE transport.
- A name that isn't 1 to 32 characters of `a-z`, `0-9`, `_` or `-`.

If a configuration file is invalid, writable by others or inside the workspace, no server is used. Correct it and send another prompt.

`axon mcp list` and `axon mcp login` are more lenient: they expand `${NAME}` and list such entries. Use `/mcp` to see what a session can use.

### How servers run

Axon sends the host the path of its config directory, never a credential. The host reads the configuration for each prompt, starts or contacts a server when the model first uses it, and stops it after the run.

A stdio server gets your login `PATH`, `HOME`, `USER`, `LOGNAME`, `LANG`, `TMPDIR` and its own `env`, and starts in an empty temporary directory, so use absolute or `~/` paths in `args`. A call may take two minutes. Images in results are left out. Delegated runs get no MCP servers.

An older `callosum` may lack this support. Axon then says to update it and restart its host.

## See the servers

### In a session

`/mcp` lists the enabled servers without starting or contacting any. Press `p` to probe the selected one: the host starts or contacts it, counts its tools and closes that connection. A result is from the time shown, not a live connection. A probe can refresh a sign-in. Esc closes the panel, stops a running probe and forgets the results.

### List servers

`axon mcp list` prints one line per enabled server, with these fields separated by tabs:

1. The server's name.
2. The transport, `stdio` or `http`.
3. The credential state: `credentials stored`, `no stored credentials`, `credentials unreadable` with the reason, `authorization header`, or `-` for a stdio server.
4. The server's exposure.

## Sign in to an HTTP server

Replace `docs` with the server's name:

```sh
axon mcp login docs
```

Axon finds the authorization server, registers a client, opens your browser and waits for the redirect on `127.0.0.1`. The tokens go to `mcp-auth.json`, readable only by you. Callosum uses them and refreshes them in place.

Sign-in requires dynamic client registration and PKCE with `S256`. A server with an `Authorization` header in `mcp.json` doesn't use OAuth.

## Skills

A skill is a directory with a `SKILL.md` file whose frontmatter has `name` and `description`. Type `/skill:NAME` at the start of a prompt or inside it. Completion lists the skills in `~/.agents/skills` and in `.agents/skills` of the current directory.

Callosum checks and loads up to four different skills for that run. See its [rules for skills](../../../docs/cli.md#headless-commands). A name inside a code span or fenced block stays literal, and so does one in a correction sent during a run.

Skills in parent directories, in Axon's config directory or in `paths.skills` are no longer found.
