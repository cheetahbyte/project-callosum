package subagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestDefaultNicknamePairsShortAdjectiveWithBotName(t *testing.T) {
	for i := 0; i < 256; i++ {
		name := Nickname(nil, fmt.Sprintf("id-%d", i))
		words := strings.Fields(name)
		if len(words) != 2 || !slices.Contains(defaultAdjectives, words[0]) || !slices.Contains(defaultNicknames, words[1]) {
			t.Fatalf("default nickname is not an adjective and bot name: %q", name)
		}
		if len(name) > 16 {
			t.Fatalf("nickname exceeds the display's 16-cell name column: %q", name)
		}
	}
}

func TestDefaultNicknameIsStableForSameID(t *testing.T) {
	want := Nickname(nil, "id-1")
	for i := 0; i < 10; i++ {
		if got := Nickname(nil, "id-1"); got != want {
			t.Fatalf("nickname changed from %q to %q", want, got)
		}
	}
}

func TestDefaultNicknamesVaryAdjectiveForSameBotName(t *testing.T) {
	seen := make(map[string]string)
	for i := 0; i < 256; i++ {
		name := Nickname(nil, fmt.Sprintf("id-%d", i))
		_, bot, ok := strings.Cut(name, " ")
		if !ok {
			t.Fatalf("nickname has no adjective: %q", name)
		}
		if previous, ok := seen[bot]; ok && previous != name {
			return
		}
		seen[bot] = name
	}
	t.Fatal("bots with the same base name never get different adjectives")
}

func TestNicknameKeepsConfiguredNamesWithoutAdjectives(t *testing.T) {
	own := []string{" Ada ", "", "Grace\tHopper"}
	seen := map[string]bool{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		seen[Nickname(own, id)] = true
	}
	if len(seen) != 2 || !seen["Ada"] || !seen["Grace Hopper"] {
		t.Errorf("configured names are cleaned without adding adjectives: %v", seen)
	}
}

func TestNicknameFallsBackToDefaultWhenConfiguredNamesAreBlank(t *testing.T) {
	if n := Nickname([]string{" ", ""}, "id-1"); n != Nickname(nil, "id-1") {
		t.Errorf("a blank list doesn't fall back to the default: %q", n)
	}
}
