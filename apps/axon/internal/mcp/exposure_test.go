package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadOne(t *testing.T, entry map[string]any) (ServerConfig, []string) {
	t.Helper()
	root := isolatedConfigRoot(t)
	entry["url"] = "http://127.0.0.1:1"
	writeConfig(t, root, map[string]any{"s": entry})
	servers, warnings := LoadConfig(root)
	if len(servers) != 1 {
		t.Fatalf("servers = %v, warnings = %v", servers, warnings)
	}
	return servers[0], warnings
}

func TestExposureOf(t *testing.T) {
	root := isolatedConfigRoot(t)
	raw := `{"mcpServers":{"s":{"url":"http://127.0.0.1:1","exposure":"deferred","toolExposure":{"delete_*":"hidden","search":"direct","s*":"codemode"}}}}`
	writeFile(t, root, raw)
	servers, _ := LoadConfig(root)
	c := servers[0]
	// direct and deferred, which declare a tool to the model elsewhere, are
	// read as codemode.
	want := map[string]Exposure{"search": Codemode, "delete_x": Hidden, "sum": Codemode, "other": Codemode}
	for tool, e := range want {
		if got := c.ExposureOf(tool); got != e {
			t.Errorf("ExposureOf(%q) = %q, want %q", tool, got, e)
		}
	}
	for _, order := range []struct {
		raw  string
		want Exposure
	}{
		{`{"a*":"direct","*b":"hidden"}`, Codemode},
		{`{"*b":"hidden","a*":"direct"}`, Hidden},
	} {
		writeFile(t, root, `{"mcpServers":{"s":{"url":"http://127.0.0.1:1","toolExposure":`+order.raw+`}}}`)
		servers, _ := LoadConfig(root)
		if got := servers[0].ExposureOf("ab"); got != order.want {
			t.Errorf("%s: ExposureOf(ab) = %q, want %q", order.raw, got, order.want)
		}
	}
}

func TestExposureDefaults(t *testing.T) {
	c, w := loadOne(t, map[string]any{})
	if c.Exposure != Codemode || len(w) != 0 {
		t.Errorf("absent: %q %v", c.Exposure, w)
	}
	c, w = loadOne(t, map[string]any{"exposure": "codemode-deferred"})
	if c.Exposure != Codemode || len(w) != 0 {
		t.Errorf("codemode-deferred: %q %v", c.Exposure, w)
	}
	for _, v := range []string{"direct", "deferred"} {
		c, w = loadOne(t, map[string]any{"exposure": v})
		if c.Exposure != Codemode || len(w) != 0 {
			t.Errorf("%s: %q %v", v, c.Exposure, w)
		}
	}
	c, w = loadOne(t, map[string]any{"exposure": "bogus"})
	if c.Exposure != Codemode || len(w) != 1 || !strings.Contains(w[0], `"s"`) || !strings.Contains(w[0], `"bogus"`) {
		t.Errorf("bogus: %q %v", c.Exposure, w)
	}
	c, w = loadOne(t, map[string]any{"toolExposure": []string{"x"}})
	if c.ToolExposure != nil || len(w) != 1 {
		t.Errorf("array toolExposure: %v %v", c.ToolExposure, w)
	}
}

func TestMayHave(t *testing.T) {
	c := ServerConfig{Exposure: Hidden, ToolExposure: []ExposureRule{{"x", Codemode}}}
	if !c.MayHave(Hidden) || !c.MayHave(Codemode) {
		t.Errorf("MayHave wrong for %+v", c)
	}
	if c := (ServerConfig{Exposure: Hidden}); c.MayHave(Codemode) {
		t.Errorf("MayHave(Codemode) for %+v", c)
	}
}

func TestToolExposureKeepsFileOrder(t *testing.T) {
	rules, _, err := parseToolExposure("s", []byte(`{"z":"direct","a":"hidden","m*":"deferred"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ExposureRule{{"z", Codemode}, {"a", Hidden}, {"m*", Codemode}}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules = %v, want %v", rules, want)
	}
}

func writeFile(t *testing.T, root, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "mcp.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
