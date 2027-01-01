# Axon MCP servers on Callosum

**Verdict:** not compatible yet. All eight servers configured in Axon can be expressed as Callosum definitions, but none works from `axon --callosum` today: Callosum does not read Axon's configuration, and the adapter sends no server names. Registering them by hand would still leave two without their stored sign-in and two with most of their tools undiscoverable.

Checked on 2027-01-01: Callosum `7ac2b11` ([#65](https://github.com/cheetahbyte/project-callosum/pull/65)) and `../axon` `145ffcb`, whose uncommitted changes do not touch MCP. An untracked `apps/axon/` appeared in Callosum during the audit and was not assessed. Related issue: [#7](https://github.com/cheetahbyte/project-callosum/issues/7).

**Method.** Source, the structure of the local configuration, and Axon's cached tool lists. No server was started or contacted, so nothing here says a server is healthy now. URLs, commands, arguments, headers and tokens are deliberately left out. Axon source links need the sibling checkout.

## The eight servers

`executor` is in both configuration files, identically, so nine entries make eight servers. No entry uses `env`, `${NAME}`, `enabled`, `toolExposure` or `hidden`. One sets `exposure: deferred`, which Axon reads as `codemode`.

| Server | Transport | Sign-in | Cached tools | Callosum `mcp_list` would show | Specific blocker |
| --- | --- | --- | ---: | ---: | --- |
| `agentation` | stdio | none configured | 9 | 9 | |
| `browse` | stdio | none configured | 3 | 3 | Images and state, if it relies on them |
| `computer` | stdio | none configured | 63 | **15** | 48 tools omitted; same image and state risk |
| `lunicons` | stdio | none configured | 4 | 4 | |
| `executor` | HTTPS | stored OAuth, refreshable | 6 | 6 | No OAuth |
| `railway` | HTTPS | stored OAuth, refreshable | 149 | **27** | No OAuth; 122 tools omitted |
| `sheet` | loopback HTTP | none stored | 19 | 19 | Its local service must be running |
| `soma-grafana` | HTTPS | `Authorization` header | 20 | 20 | |

Counts come from caches up to 24 days old, passed through Callosum's own listing code. In the same offline check, every raw entry was refused by Callosum's validator and every translated entry was accepted. The four stdio programs exist and resolve; that does not prove they start.

## Gaps

### 1. Configuration never arrives

- Axon merges `~/.agents/mcp.json` with its own `mcp.json`, which wins by name ([config.go](../../../axon/internal/mcp/config.go#L63)).
- Callosum takes one strict object per server: `name`, `command` as an array, no unknown fields ([definition.go](../../internal/mcp/definition.go#L86)). It pins each registered file by hash ([integrations.go](../../internal/runtime/integrations.go#L194)).
- Since #65 the SDK has `StartRequest.MCPServers`, `MCPServers` and `CheckMCPServer` ([terminal.go](../../client/terminal.go#L267)). Axon's adapter does not set the field ([terminal_callosum.go](../../../axon/cmd/axon/terminal_callosum.go#L250)), and its pinned Callosum module predates it ([go.mod](../../../axon/go.mod#L7)).

### 2. OAuth is missing

Axon stores credentials by server name and URL, and refreshes them before expiry and once after a 401. It holds a file lock across the refresh so a rotating token is not spent twice ([refresh.go](../../../axon/internal/mcp/refresh.go#L58)). Callosum sends only fixed headers and reports 401 and 403 alike as needing a sign-in or valid token ([http.go](../../internal/mcp/http.go#L96)).

Do not copy an access token into `headers`. It expires, and each replacement changes the pinned hash.

### 3. Discovery hides tools

One `mcp_list` result has a 40 KiB budget for names, descriptions and schemas. It stops at the first tool that does not fit and offers no next page ([client.go](../../internal/mcp/client.go#L140)). `offset` pages only server names ([server_set.go](../../internal/mcp/server_set.go#L55)). Code Mode's `search_tools` and `describe_tool` read the same cut list ([discovery.go](../../internal/codemode/discovery.go#L35)), so they do not help. An omitted tool can still be called by a model that already knows its name and arguments.

`CheckMCPServer` uses that list too ([integrations.go](../../internal/runtime/integrations.go#L205)). It would report 27 `railway` tools with no sign that 122 are missing.

### 4. Exposure differs

| | Axon | Callosum |
| --- | --- | --- |
| Names | `mcp__server__tool` in scripts ([names.go](../../../axon/internal/mcp/names.go#L36)) | `mcp_list` and `mcp_call(server, tool, arguments)`, directly or in Code Mode ([mcp.go](../../internal/inference/mcp.go#L45)) |
| Hidden tools | `exposure`, `toolExposure` | No equivalent, by design: the server decides |
| Subagents | Share connections if their definition lists `codemode` | Get no MCP ([tree.go](../../internal/runtime/tree.go#L187)) |

The two fixed tools are enough for these eight, since none hides a tool. Axon scripts that use mapped names will not run unchanged.

### 5. Runtime behavior differs

| | Axon | Callosum |
| --- | --- | --- |
| Lifetime | Session ([server.go](../../../axon/internal/mcp/server.go#L109)) | Closed after each turn ([durable.go](../../internal/runtime/durable.go#L68)) |
| Images | Passed to the model ([tool.go](../../../axon/internal/mcp/tool.go#L144)) | Replaced by "content omitted" ([client.go](../../internal/mcp/client.go#L209)) |
| stdio environment | Inherits Axon's; starts in the session directory ([stdio.go](../../../axon/internal/mcp/stdio.go#L37)) | Only `PATH` and named variables, so no `HOME`; empty temporary directory ([stdio.go](../../internal/mcp/stdio.go#L24)) |
| Time limits | 60 s to connect, 60 s to list, 5 min per call | 10 s to start and list, 30 s per call; at most 60 s and 120 s |
| Lost reply | Server stays usable | Effect recorded as unknown, no replay, server stopped for the turn |
| Bad registration | Entry skipped with a warning | A changed or missing definition refuses the whole turn ([mcp.go](../../internal/runtime/mcp.go#L48)) |

Keep Callosum's handling of lost replies; it is safer. Whether `browse` or `computer` loses state between turns, or any server needs `HOME`, needs a live test.

### 6. There is no live health

Axon reports real session state: connected, login required, header rejected, timed out, failed or off, with a tool count ([hosted_mcp.go](../../../axon/internal/rpc/hosted_mcp.go#L74)). Callosum lists registered names without state. `CheckMCPServer` opens a separate connection, lists tools and closes it: a real probe of that moment, not the state of a running turn. Its failures are text, not typed states. The Callosum adapter also lacks Axon's [`mcpControls`](../../../axon/cmd/axon/terminal_session.go#L161), so `/mcp` is unavailable there.

## Smallest safe path

Keep the registry, the two model tools and the no-replay rule. Each step belongs in the Callosum runtime unless noted.

1. **Make discovery complete.** Let `mcp_list(server, offset)` page tools and return `next_offset`. Make Code Mode discovery follow the pages. Make the check return every name, and say so if the 256-tool or 10-page limit cut the list.
   *Proof:* a fake server with 149 large schemas; the last tool is found by search, described and called.
2. **Use Axon's sign-in by reference.** Add an optional definition field naming the credential file. Match both server name and URL. Read the token per request, and refresh using Axon's lock file, re-read and atomic replace. Retry once after a 401 only. Never put tokens in the registry, history, events or errors. Sign-in stays `axon mcp login NAME`.
   *Proof:* a fake token endpoint; expiry, rotation, two concurrent refreshers, a wrong URL and a refused refresh.
3. **Import explicitly.** Add a runtime action that takes the named `mcp.json` files in precedence order, shows server names and problems, then registers through the existing [private-copy path](../../internal/runtime/assistant_manage.go#L115). Refuse `hidden`, `toolExposure`, disabled entries and `${NAME}` instead of dropping their meaning; none is used today. Re-import replaces a changed entry only on request. Nothing is read at startup or from a workspace.
   *Proof:* fixtures shaped like the eight entries, overrides, name conflicts, and no values in output.
4. **Report typed health.** Extend the check with a status (`ok`, `login_required`, `header_rejected`, `timed_out`, `failed`), tool count and check time. Show an unchecked server as "registered", never "connected".
   *Proof:* one fake server per status, through the public client.
5. **Connect Axon.** Update its Callosum module, send the chosen registered names with each start, and back `/mcp` with the list and check. Offer "check", not "reconnect". Leave out a server with a bad registration and warn, so it does not block the prompt.
   *Proof:* an adapter test in which a later turn and a resumed conversation still call a fake server.
6. **Close the `browse` and `computer` gaps.** Pass bounded images through the existing [screenshot path](../../internal/inference/screenshots.go#L22). Then test both live, with permission. Add conversation-lifetime connections or `HOME` only if that test shows a need.

Steps 1, 3 and 5 should cover `agentation`, `lunicons`, `sheet` and `soma-grafana`. Step 2 adds `executor` and `railway`. `computer` and `browse` also depend on step 6.

**Decision:** Reuse local Axon configuration and credentials by reference under the [accepted scope](../specs/0003-tools-and-integrations.md#axon-mcp-compatibility--accepted-scope).

## Before calling it done

With permission for live connections, check each server from `axon --callosum`: status, full tool count, one harmless read-only call, a second turn, and a resumed conversation. For the two OAuth servers, also confirm that native Axon still works after Callosum refreshes a token.

## Also noticed

- The local Axon `mcp.json` is readable by other users on this machine (mode 0644) and holds the `soma-grafana` `Authorization` value literally. Consider mode 0600, and an environment reference for native Axon. Step 3 would then need to support `${NAME}`.
- [cli.md](../cli.md#mcp-servers) says MCP is unavailable in Code Mode, but the code and an earlier section of that page say it is available.
