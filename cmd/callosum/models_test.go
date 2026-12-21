package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestModelsJSON(t *testing.T) {
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	t.Setenv("SOMA_URL", "https://private:secret@example.com")
	var out, diag bytes.Buffer
	if code := run([]string{"models", "--json"}, &out, &diag); code != 0 || diag.Len() != 0 || !strings.Contains(out.String(), `"version":1,"upstreams":[],"models":[],"failures":[],"error":`) || strings.Contains(out.String(), "secret") {
		t.Fatalf("code %d: %s %s", code, &out, &diag)
	}
}
