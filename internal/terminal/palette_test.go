package terminal

import (
	"strings"
	"testing"
)

func TestCommandDiscoveryAndCompletion(t *testing.T) {
	p := commandCompletion("/mod")
	item, ok := p.current()
	if !ok || item.value != "/model" || !strings.Contains(item.detail, "settings") {
		t.Fatalf("model completion: %+v %v", item, ok)
	}
	for _, draft := range []string{"hello", "/model name", "/model\n"} {
		if commandCompletion(draft) != nil {
			t.Errorf("completion opened for %q", draft)
		}
	}
	p = commandCompletion("/does-not-exist")
	if _, ok := p.current(); ok {
		t.Fatal("unknown command matched")
	}
}

func TestPaletteFilteringNavigationAndSafeDisplay(t *testing.T) {
	p := newPalette([]paletteItem{{label: "one", value: "1"}, {label: "Two\x1b[2J", detail: "saved\nwork", value: "2"}, {label: "three", value: "3"}})
	p.move(100)
	if item, _ := p.current(); item.value != "3" {
		t.Fatalf("last: %+v", item)
	}
	p.filter("SAVED")
	if item, ok := p.current(); !ok || item.value != "2" {
		t.Fatalf("filter: %+v %v", item, ok)
	}
	lines := p.lines(1)
	if len(lines) != 1 || strings.ContainsAny(lines[0], "\x1b\n") || !strings.Contains(lines[0], "^[") {
		t.Fatalf("unsafe lines: %q", lines)
	}
	p.filter("absent")
	p.move(-1)
	if _, ok := p.current(); ok || len(p.lines(2)) != 0 {
		t.Fatal("empty filter selected an item")
	}
}
