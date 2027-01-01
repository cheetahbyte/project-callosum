package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestToolCacheRoundTrip(t *testing.T) {
	root := t.TempDir()
	if _, ok := ReadToolCache(root, "s"); ok {
		t.Fatal("missing file read as present")
	}
	tools := []ToolInfo{{
		Name: "sum", Description: "adds",
		InputSchema:  json.RawMessage(`{"type":"object"}`),
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"total":{"type":"number"}}}`),
		ReadOnly:     true,
	}, {Name: "plain"}}
	if err := WriteToolCache(root, "s", tools); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadToolCache(root, "s")
	if !ok {
		t.Fatal("not read back")
	}
	for i := range tools {
		if tools[i].Name != got[i].Name || tools[i].ReadOnly != got[i].ReadOnly ||
			!reflect.DeepEqual(compact(tools[i].OutputSchema), compact(got[i].OutputSchema)) {
			t.Errorf("tool %d: %+v != %+v", i, got[i], tools[i])
		}
	}
	path := filepath.Join(root, "cache", "mcp", "s.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadToolCache(root, "s"); ok {
		t.Error("corrupt file read as present")
	}
}

func TestToolCacheUnchangedNotRewritten(t *testing.T) {
	root := t.TempDir()
	tools := []ToolInfo{{Name: "a"}}
	if err := WriteToolCache(root, "s", tools); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "cache", "mcp", "s.json")
	before, _ := os.Stat(path)
	if err := os.Chtimes(path, before.ModTime().Add(-3600e9), before.ModTime().Add(-3600e9)); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Stat(path)
	if err := WriteToolCache(root, "s", tools); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.Stat(path); !now.ModTime().Equal(old.ModTime()) {
		t.Error("unchanged list was rewritten")
	}
}

func compact(raw json.RawMessage) string {
	var v any
	_ = json.Unmarshal(raw, &v)
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSearchDescribeNamespaceUseToolCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	tools := []ToolInfo{{
		Name:        "sum",
		Description: "adds two numbers",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}}
	if err := WriteToolCache(root, "offline", tools); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "mcp.json")
	if err := os.WriteFile(cfg, []byte(`{"mcpServers":{"offline":{"command":"/nonexistent/binary/that/fails/if/started"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tool, warnings := New(root, nil)
	if len(warnings) > 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	defer tool.Close()

	matches := tool.Search(context.Background(), "adds", "", 10)
	if len(matches) != 1 || matches[0].Name != "mcp__offline__sum" {
		t.Fatalf("Search from cache = %+v, want mcp__offline__sum", matches)
	}
	desc, _, _, ok, err := tool.Describe(context.Background(), "mcp__offline__sum")
	if err != nil || !ok || desc != "adds two numbers" {
		t.Fatalf("Describe from cache = %q, %v, %v", desc, ok, err)
	}
	ns, ok := tool.Namespace(context.Background(), "offline")
	if !ok || len(ns) != 1 || ns[0] != "mcp__offline__sum: adds two numbers" {
		t.Fatalf("Namespace from cache = %v, %v", ns, ok)
	}
}
