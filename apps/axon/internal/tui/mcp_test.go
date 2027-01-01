package tui

import (
	"fmt"
	"strings"
	"testing"
)

func mcpRows(n int) []MCPRow {
	var rows []MCPRow
	for i := 0; i < n; i++ {
		rows = append(rows, MCPRow{Name: fmt.Sprintf("srv%02d", i), Target: "example.com/mcp", Status: "3 tools"})
	}
	return rows
}

func TestMCPMenuKeepsTheSelectedServer(t *testing.T) {
	m := NewMCP()
	m.Update(mcpRows(3), "3/3 connected")
	m.Move(1)
	m.Update(append([]MCPRow{{Name: "aaa"}}, mcpRows(3)...), "3/4 connected")
	if r, _ := m.Selected(); r.Name != "srv01" {
		t.Fatalf("selected %q after an update, want srv01", r.Name)
	}
	m.Update(mcpRows(1), "")
	if r, ok := m.Selected(); !ok || r.Name != "srv00" {
		t.Fatalf("selected %q %v after rows went away", r.Name, ok)
	}
}

func TestMCPMenuRows(t *testing.T) {
	m := NewMCP()
	m.Update(mcpRows(2), "2/2 connected")
	rows := m.RenderMenu(60, 10)
	got := plainAll(rows)
	if len(rows) != 2 || !strings.Contains(got[0], "● srv00") || !strings.Contains(got[0], "3 tools") {
		t.Fatalf("rows %q", got)
	}
	for _, r := range rows {
		if displayWidth(r) != 60 {
			t.Errorf("row %q is %d cells", plain(r), displayWidth(r))
		}
	}
	if title := plain(m.PanelTitle(60)); title != "MCP servers  2/2 connected" {
		t.Errorf("title %q", title)
	}
}

func TestMCPMenuScrollsToTheSelection(t *testing.T) {
	m := NewMCP()
	m.Update(mcpRows(10), "")
	for i := 0; i < 9; i++ {
		m.Move(1)
	}
	rows := m.RenderMenu(60, 6)
	got := strings.Join(plainAll(rows), "\n")
	if len(rows) > 6 || !strings.Contains(got, "srv09") || len(selectedRows(rows)) != 1 {
		t.Fatalf("rows %q", plainAll(rows))
	}
}
