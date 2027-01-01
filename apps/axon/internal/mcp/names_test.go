package mcp

import (
	"reflect"
	"strings"
	"testing"
)

func TestMappedNames(t *testing.T) {
	if got := MappedNames("dev-radius", []string{"search"}); !reflect.DeepEqual(got, []string{"mcp__dev_radius__search"}) {
		t.Errorf("got %v", got)
	}
	ab := MappedNames("s", []string{"a-b", "a_b"})
	if ab[0] == ab[1] || !strings.HasPrefix(ab[0], "mcp__s__a_b_") || !strings.HasPrefix(ab[1], "mcp__s__a_b_") {
		t.Errorf("collision: %v", ab)
	}
	if again := MappedNames("s", []string{"a-b", "a_b"}); !reflect.DeepEqual(again, ab) {
		t.Errorf("unstable: %v vs %v", again, ab)
	}
	rev := MappedNames("s", []string{"a_b", "a-b"})
	if rev[0] != ab[1] || rev[1] != ab[0] {
		t.Errorf("depends on order: %v vs %v", rev, ab)
	}
	long := strings.Repeat("x", 100)
	l := MappedNames("s", []string{long, long[:99]})
	if len(l[0]) > 64 || len(l[1]) > 64 || l[0] == l[1] {
		t.Errorf("long: %v", l)
	}
	if !reflect.DeepEqual(l, MappedNames("s", []string{long, long[:99]})) {
		t.Error("long names unstable")
	}
}
