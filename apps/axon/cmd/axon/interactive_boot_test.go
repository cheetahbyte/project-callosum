package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func bootKeysOf(t *testing.T, input string) []tui.Key {
	t.Helper()
	var ks []tui.Key
	for k := range tui.ReadKeys(strings.NewReader(input)) {
		ks = append(ks, k)
	}
	return ks
}

func TestBootMetadataBypassesQueue(t *testing.T) {
	u := newThemeTestUI(t, "auto")
	for _, k := range bootKeysOf(t, "\x1b[I\x1b]11;rgb:f/f/f\x07\x1b[?997;1n") {
		u.bootKey(k)
	}
	if len(u.bootKeys) != 0 {
		t.Fatalf("metadata queued: %d keys", len(u.bootKeys))
	}
	// A live dark notification took precedence over the light reply.
	if u.light || u.shade != tui.Shade(false) {
		t.Errorf("light=%v shade=%q; want dark", u.light, u.shade)
	}
	for _, k := range bootKeysOf(t, "ab") {
		u.bootKey(k)
	}
	if u.editor.Text() != "ab" || len(u.bootKeys) != 0 {
		t.Errorf("typing held: text=%q queue=%d", u.editor.Text(), len(u.bootKeys))
	}
}

func TestBootMetadataAroundQueuedEnter(t *testing.T) {
	u := newThemeTestUI(t, "auto")
	enter := tui.Key{Name: "enter"}
	steps := []tui.Key{}
	steps = append(steps, bootKeysOf(t, "\x1b]11;rgb:f/f/f\x07")...)
	steps = append(steps, enter)
	steps = append(steps, bootKeysOf(t, "\x1b[I\x1b[?997;1n")...)
	for _, k := range steps {
		u.bootKey(k)
	}
	if len(u.bootKeys) != 1 || u.bootKeys[0].Name != "enter" {
		t.Fatalf("queue = %+v; want only Enter", u.bootKeys)
	}
	if u.light || u.shade != tui.Shade(false) {
		t.Errorf("light=%v shade=%q; want dark", u.light, u.shade)
	}
}

func TestBootBackgroundReportsChange(t *testing.T) {
	u := newThemeTestUI(t, "auto")
	ks := bootKeysOf(t, "\x1b]11;rgb:f/f/f\x07")
	if !u.bootKey(ks[0]) || !u.light {
		t.Errorf("light reply: light=%v", u.light)
	}
	if u.bootKey(ks[0]) {
		t.Error("same reply reported a change")
	}
}

func TestReplayBootKeyDropsAfterQuit(t *testing.T) {
	u := newThemeTestUI(t, "dark")
	u.quitting = true
	u.bootKeys = []tui.Key{{Rune: 'a'}, {Name: "enter"}}
	if !u.replayBootKey() {
		t.Fatal("replayBootKey reported no keys")
	}
	if u.editor.Text() != "" || u.bootKeys != nil {
		t.Errorf("keys handled after quit: text=%q boot=%d", u.editor.Text(), len(u.bootKeys))
	}
	if u.replayBootKey() {
		t.Error("empty replay reported keys")
	}
}

func TestReplayBootKeyKeepsOrder(t *testing.T) {
	u := newThemeTestUI(t, "dark")
	u.bootKeys = bootKeysOf(t, "ab")
	for u.replayBootKey() {
	}
	if u.editor.Text() != "ab" || len(u.bootKeys) != 0 {
		t.Errorf("replay: text=%q boot=%d", u.editor.Text(), len(u.bootKeys))
	}
}
