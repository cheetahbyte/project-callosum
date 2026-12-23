package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestComputerHelp(t *testing.T) {
	for _, args := range [][]string{{"computer", "--help"}, {"computer", "hub", "--help"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), "callosum computer setup") || !strings.Contains(out.String(), "callosum computer hub serve") {
			t.Fatalf("%v: code %d, missing computer help", args, code)
		}
	}
}
