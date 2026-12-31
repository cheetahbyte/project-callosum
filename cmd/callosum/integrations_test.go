//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
)

func TestIntegrationCommandRoundTripWithoutCheckout(t *testing.T) {
	workspace(t) // A plain directory, with no project or Git checkout.
	def, log := fakeDefinition(t)
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	tools, err := json.Marshal(mcptest.Tools)
	if err != nil {
		t.Fatal(err)
	}
	const empty = `{"version":1,"servers":[],"tools":[]}`
	view := func(ids, tools string) string {
		return fmt.Sprintf(`{"version":1,"servers":[{"name":"fake","assistant_ids":%s}],"tools":%s}`, ids, tools)
	}
	check := func(want string, args ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		code := run(append([]string{"integration"}, args...), &out, &diag)
		if code != 0 || out.String() != want+"\n" || diag.Len() != 0 {
			t.Fatalf("%s: status %d, stdout %q, stderr %q", args[0], code, out.String(), diag.String())
		}
	}
	check(empty, "list")
	check(view("[]", "[]"), "add", def)
	assigned := fmt.Sprintf("[%q]", id)
	check(view(assigned, "[]"), "assign", "fake", id)
	if runtime.GOOS == "darwin" {
		t.Chdir("/var/empty") // Desktop's working directory when no checkout is selected.
	} else {
		t.Chdir(t.TempDir())
	}
	check(view(assigned, "[]"), "list")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("an action other than test started the server")
	}
	check(view(assigned, string(tools)), "test", "fake")
	check(view("[]", "[]"), "unassign", "fake", id)
	check(view(assigned, "[]"), "assign", "fake", id)
	check(empty, "remove", "fake")
	check(view("[]", "[]"), "add", def)
}

func TestIntegrationCommandRefusalsDoNotEchoPaths(t *testing.T) {
	_, home := workspace(t)
	missing := filepath.Join(t.TempDir(), "private-definition.json")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"list", missing}, 2, "Usage:"},
		{[]string{"assign", missing}, 2, "Usage:"},
		{[]string{"assign", missing, " "}, 2, "Usage: callosum integration assign SERVER ASSISTANT_ID\n"},
		{[]string{missing}, 2, "Usage:"},
		{[]string{"add", "private-definition.json"}, 2, "Usage: callosum integration add ABSOLUTE_FILE\n"},
		{[]string{"add", missing}, 1, "cannot be found"},
		{[]string{"test", missing}, 1, "no integration"},
	} {
		var out, diag bytes.Buffer
		code := run(append([]string{"integration"}, tc.args...), &out, &diag)
		if code != tc.code || out.Len() != 0 || !strings.Contains(diag.String(), tc.want) {
			t.Errorf("refusal: status %d (want %d), stdout %q, stderr %q", code, tc.code, out.String(), diag.String())
		}
		if strings.Contains(diag.String(), "private-definition.json") || strings.Contains(diag.String(), home) {
			t.Error("refusal echoed a private path")
		}
	}
}
