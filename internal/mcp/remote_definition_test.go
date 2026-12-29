package mcp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCommandForms(t *testing.T) {
	for command, ok := range map[string]bool{
		"/usr/bin/true": true, "/Applications/My Tools/server": true, "~/bin/my server": true,
		"uvx": true, "docker": true, "python3": true, "my-tool_v2.sh": true, "na me": true,
		"": false, ".": false, "..": false, "~/": false, "./server": false, "bin/server": false, "~other/server": false, "a\x00b": false,
	} {
		raw, err := json.Marshal(map[string]any{"name": "notes", "command": []string{command}})
		if err != nil {
			t.Fatal(err)
		}
		err = CheckDefinition(raw)
		var refused *DefinitionError
		if ok && err != nil || !ok && (!errors.As(err, &refused) || refused.Field != FieldCommand) {
			t.Errorf("%q: %v", command, err)
		}
	}
}

func TestURLDefinitions(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://mcp.example/mcp": true, "https://mcp.example:8443/a?b=c": true, "http://localhost:3000/mcp": true,
		"http://127.0.0.1/mcp": true, "http://127.9.9.9/": true, "http://[::1]:5/mcp": true,
		"": false, "mcp.example/mcp": false, "ftp://mcp.example": false, "https:///mcp": false, "https:mcp.example": false,
		"http://mcp.example/mcp": false, "http://192.168.1.4/mcp": false, "http://localhost.example/": false,
		"https://user:secret-token@mcp.example": false, "https://mcp.example/#secret-token": false, "https://mcp.example/#": false,
		"https://mcp.example/a b": false, "https://mcp.example/\nsecret-token": false,
		"https://mcp.example/" + strings.Repeat("secret-token", 400): false,
	} {
		raw, err := json.Marshal(map[string]any{"name": "notes", "url": url})
		if err != nil {
			t.Fatal(err)
		}
		err = CheckDefinition(raw)
		var refused *DefinitionError
		if ok && err != nil || !ok && (!errors.As(err, &refused) || refused.Field != FieldURL || strings.Contains(refused.Reason, "secret-token") || strings.Contains(refused.Reason, "mcp.example")) {
			t.Errorf("%q: %v", url, err)
		}
	}
}

func TestDefinitionKindsAndHeaders(t *testing.T) {
	const url = `"url":"https://mcp.example/mcp"`
	for content, field := range map[string]string{
		`{"name":"n",` + url + `,"headers":{"Authorization":"Bearer secret-token","X-Api_Key":"a\tb"}}`: "ok",
		`{"name":"n",` + url + `,"start_timeout_seconds":60,"call_timeout_seconds":120}`:                "ok",
		`{"name":"n"}`: "",
		`{"name":"n","command":["/usr/bin/true"],` + url + `}`:                         "",
		`{"name":"n","command":["/usr/bin/true"],"headers":{}}`:                        FieldHeaders,
		`{"name":"n",` + url + `,"cwd":"/tmp"}`:                                        FieldURL,
		`{"name":"n",` + url + `,"env":{"A":"secret-token"}}`:                          FieldURL,
		`{"name":"n",` + url + `,"pass_env":["HOME"]}`:                                 FieldURL,
		`{"name":"n",` + url + `,"headers":{"Bad Name":"secret-token"}}`:               FieldHeaders,
		`{"name":"n",` + url + `,"headers":{"":"secret-token"}}`:                       FieldHeaders,
		`{"name":"n",` + url + `,"headers":{"A":"secret-token\r\nB: c"}}`:              FieldHeaders,
		`{"name":"n",` + url + `,"headers":{"A":"` + strings.Repeat("x", 5000) + `"}}`: FieldHeaders,
		`{"name":"n",` + url + `,"headers":{"A":"1","a":"2"}}`:                         FieldHeaders,
	} {
		err := CheckDefinition([]byte(content))
		var refused *DefinitionError
		switch {
		case field == "ok" && err != nil:
			t.Errorf("%s: %v", content, err)
		case field != "ok" && (!errors.As(err, &refused) || refused.Field != field || strings.Contains(refused.Reason, "secret-token")):
			t.Errorf("%s: %v", content, err)
		}
	}
	for _, name := range []string{"Host", "content-length", "Content-Type", "ACCEPT", "Connection", "Transfer-Encoding", "Mcp-Session-Id", "MCP-Protocol-Version", "Idempotency-Key", "Accept-Encoding"} {
		if err := CheckDefinition([]byte(`{"name":"n",` + url + `,"headers":{"` + name + `":"x"}}`)); err == nil {
			t.Errorf("accepted the header %s", name)
		}
	}
}

func TestNeedsCurrentHost(t *testing.T) {
	for content, want := range map[string]bool{
		`{"name":"n","command":["/usr/bin/true"]}`: false,
		`{"name":"n","command":["uvx"]}`:           true,
		`{"name":"n","command":["~/server"]}`:      true,
		`{"name":"n","url":"https://mcp.example"}`: true,
	} {
		if got := NeedsCurrentHost([]byte(content)); got != want {
			t.Errorf("%s: %v", content, got)
		}
	}
}
