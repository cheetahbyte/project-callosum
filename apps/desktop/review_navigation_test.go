package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestReviewFileNavigatorOpensTheSelectedPatch(t *testing.T) {
	f := newFixture(t)
	f.write("greeting.txt", "goodbye\n")
	f.write("second.txt", "another changed line\n")
	w := f.open()
	w.click("Code Review")
	w.shows("second.txt")
	w.click("Collapse all diffs")
	w.until("collapsed diffs", func() bool { return !strings.Contains(fmt.Sprintf("%+v", w.AccessAll()), "another changed line") })
	w.click("Changed files")
	w.click("Jump to second.txt")
	w.until("selected file's diff", func() bool {
		return strings.Contains(fmt.Sprintf("%+v", w.AccessAll()), "another changed line")
	})
}
