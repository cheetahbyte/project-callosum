package runtime_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestShellEnvFiltersCredentialsPassesOptInAndRedactsSecrets(t *testing.T) {
	const (
		withheldVal = "fixture-withheld-runtime-4242"
		optedInVal  = "fixture-opted-in-runtime-1313"
		somaVal     = "fixture-soma-runtime-9999"
	)
	t.Setenv("OPENAI_API_KEY", withheldVal)
	t.Setenv("GH_TOKEN", optedInVal)

	var seenToolResult string
	h := newSettingsHost(t, nil, map[string]string{
		"SOMA_TOKEN": somaVal,
		"SOMA_MODEL": "fixture-model",
	})
	h.user("shell_pass_env = [\"GH_TOKEN\"]\n")
	if err := os.WriteFile(filepath.Join(h.workspace, "dump.txt"), []byte("echoed="+withheldVal+" soma="+somaVal+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.gateway.step = func(n int, req wire.Request) string {
		if n == 0 {
			arg, _ := json.Marshal(map[string]string{"command": "env; cat dump.txt"})
			return calls(callBlock("s1", "shell", string(arg)))
		}
		raw, _ := json.Marshal(req.Messages)
		seenToolResult = string(raw)
		return answer("done")
	}

	res, err := h.rt.Run(t.Context(), runtime.Request{Prompt: "check shell env"}, func(runtime.Event) {})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Text != "done" {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{
		"GH_TOKEN=" + optedInVal,
		"echoed=[redacted] soma=[redacted]",
	} {
		if !strings.Contains(seenToolResult, want) {
			t.Errorf("model request missing %q:\n%s", want, seenToolResult)
		}
	}
	for _, leaked := range []string{"OPENAI_API_KEY", withheldVal, somaVal} {
		if strings.Contains(seenToolResult, leaked) {
			t.Errorf("model request leaked %q:\n%s", leaked, seenToolResult)
		}
	}
}

func TestShellPassEnvIsRefusedInProjectConfig(t *testing.T) {
	h := newSettingsHost(t, nil, map[string]string{"SOMA_MODEL": "fixture-model"})
	h.project("shell_pass_env = [\"GH_TOKEN\"]\n")
	if _, err := h.rt.Run(t.Context(), runtime.Request{Prompt: "hi"}, func(runtime.Event) {}); err == nil || !strings.Contains(err.Error(), "config.toml") {
		t.Fatalf("err = %v, want project config refusal", err)
	}
}
