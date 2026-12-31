package codemode

import (
	"encoding/json"

	"go.starlark.net/starlark"
)

func installDiscovery(thread *starlark.Thread, tools []Tool, env starlark.StringDict) error {
	names := make(starlark.Tuple, len(tools))
	catalog := starlark.NewDict(len(tools))
	for i, t := range tools {
		names[i] = starlark.String(t.Name)
		data, err := json.Marshal(map[string]any{"name": t.Name, "namespace": "local", "description": t.Description, "input_schema": t.Schema})
		if err != nil {
			return err
		}
		if err := catalog.SetKey(names[i], decodeResult(thread, string(data))); err != nil {
			return err
		}
	}
	catalog.Freeze()
	env["ALL_TOOLS"] = names
	globals, err := starlark.ExecFileOptions(fileOptions, thread, "discovery.star", discovery, starlark.StringDict{"_catalog": catalog, "tools": env["tools"]})
	if err != nil {
		return err
	}
	for _, name := range []string{"describe_tool", "describe_namespace", "search_tools"} {
		env[name] = globals[name]
	}
	return nil
}

const discovery = `
def describe_namespace(name):
    if name == "local":
        return _catalog.values()
    if "mcp_list" not in _catalog:
        return []
    if "server" in _catalog["mcp_list"]["input_schema"]["properties"]:
        report = tools.mcp_list(server=name)
    elif name == "mcp":
        report = tools.mcp_list()
    else:
        return []
    if "error" in report:
        fail(report["error"])
    return [dict(t, namespace=name) for t in report.get("tools", [])]

def _namespaces():
    if "mcp_list" not in _catalog:
        return []
    if "server" not in _catalog["mcp_list"]["input_schema"]["properties"]:
        return ["mcp"]
    names = []
    offset = 0
    while True:
        page = tools.mcp_list(offset=offset)
        if "error" in page:
            fail(page["error"])
        names.extend(page.get("servers", []))
        offset = page.get("next_offset")
        if offset == None:
            return names

def describe_tool(name):
    if name in _catalog:
        return _catalog[name]
    for ns in _namespaces():
        for tool in describe_namespace(ns):
            if tool["name"] == name:
                return tool
    return None

def search_tools(query, limit=10, namespace=None):
    if limit <= 0:
        return []
    matches = []
    for ns in ([namespace] if namespace != None else ["local"] + _namespaces()):
        for t in describe_namespace(ns):
            if query.lower() in (t["name"] + " " + t.get("description", "")).lower():
                matches.append(t)
                if len(matches) >= limit:
                    return matches
    return matches
`
