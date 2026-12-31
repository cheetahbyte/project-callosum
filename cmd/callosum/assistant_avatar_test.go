package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAssistantAvatarCLIReadsCustomAndReplacesItWithPreset(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	const definition = `{"body":{"path":"M20 20L80 20L80 80L20 80Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`
	wantParts(t, assistantOK(t, "avatar", id, "--", definition), "avatar="+id)
	read := func() string {
		t.Helper()
		var out, diag bytes.Buffer
		if code := run([]string{"read", "assistant", "ada"}, &out, &diag); code != 0 {
			t.Fatalf("read: %d %q", code, diag.String())
		}
		return out.String()
	}
	custom := read()
	wantParts(t, custom, `"shape":"custom"`, `"name":"Custom"`, `"body":{"path":"M20 20L80 20L80 80L20 80Z"}`, `"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1}`, `"chosen":true`)
	out, diag, code := assistantRun(t, "avatar", "--", id, strings.Replace(definition, `"x":50`, `"x":14`, 1))
	if code != 2 || out != "" || !strings.Contains(diag, "eyes") || read() != custom {
		t.Fatalf("invalid avatar: %d %q %q", code, out, diag)
	}
	wantParts(t, assistantOK(t, "avatar", id, "mug", "soft", "#3B82F6"), "avatar="+id, "shape=mug", "color=#3b82f6")
	preset := read()
	wantParts(t, preset, `"shape":"mug"`, `"color":"#3b82f6"`, `"chosen":true`)
	if strings.Contains(preset, `"body"`) || strings.Contains(preset, `"eyes"`) {
		t.Fatalf("preset has custom geometry: %s", preset)
	}
}
