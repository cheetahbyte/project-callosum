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
def _scan(name, visit):
    if name == "local":
        for tool in _catalog.values():
            if visit(tool):
                return
        return
    if "mcp_list" not in _catalog:
        return
    args = {}
    if "server" in _catalog["mcp_list"]["input_schema"]["properties"]:
        args["server"] = name
    elif name != "mcp":
        return
    while True:
        page = tools.mcp_list(**args)
        if "error" in page:
            fail(page["error"])
        for tool in page.get("tools", []):
            if visit(dict(tool, namespace=name)):
                return
        if page.get("next_offset") == None:
            if page.get("incomplete"):
                print("Incomplete tool discovery for %s: %s" % (name, page.get("message", "")))
            return
        args["offset"] = page["next_offset"]

def describe_namespace(name):
    found = []
    _scan(name, found.append)
    return found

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
    found = []
    def visit(tool):
        if tool["name"] == name:
            found.append(tool)
        return len(found) > 0
    for ns in _namespaces():
        _scan(ns, visit)
        if found:
            return found[0]
    return None

def search_tools(query, limit=10, namespace=None):
    if limit <= 0:
        return []
    matches = []
    def visit(tool):
        if query.lower() in (tool["name"] + " " + tool.get("description", "")).lower():
            matches.append(tool)
        return len(matches) >= limit
    for ns in ([namespace] if namespace != None else ["local"] + _namespaces()):
        _scan(ns, visit)
        if len(matches) >= limit:
            break
    return matches
`
