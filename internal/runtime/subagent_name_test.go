package runtime

import (
	"regexp"
	"strconv"
	"testing"
)

func TestSubagentNameIsReadableStableAndVaried(t *testing.T) {
	// Saved delegates keep their names across versions.
	const id = "f0540a31d34cb58f56c045ba33b06923"
	if got, want := subagentName(id), "bold-jaguar"; got != want {
		t.Errorf("name = %q, want %q", got, want)
	}
	shape := regexp.MustCompile(`^[a-z]+-[a-z]+$`)
	names := map[string]bool{}
	for i := range 500 {
		name := subagentName(strconv.Itoa(i))
		if !shape.MatchString(name) {
			t.Fatalf("name = %q, want adjective-animal", name)
		}
		names[name] = true
	}
	if len(names) < 400 {
		t.Errorf("500 IDs gave only %d names", len(names))
	}
}
