package runtime_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestCodeValuesResumeOnlyTheirConversation(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("store", "code", codeArgs(t, `store("item", {"answer": 42})`)))
		case 2, 4:
			return calls(callBlock("load", "code", codeArgs(t, `print(json.encode(load_value("item")))`)))
		default:
			return answer("done")
		}
	})
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "first", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	reopened := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	if _, err := reopened.Run(deadline(t), runtime.Request{Prompt: "resume", Model: gateway.model(), Conversation: seen.accepted(t).ConversationID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Run(deadline(t), runtime.Request{Prompt: "unrelated", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]string{3: `{"answer":42}` + "\n", 5: "null\n"} {
		if got := lastText(gateway.requests()[n]); got != want {
			t.Errorf("request %d: result = %q, want %q", n, got, want)
		}
	}
}

func TestCodeValuesAcrossEphemeralScripts(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("store", "code", codeArgs(t, `store("item", {"array": [None, True, 9007199254740993], "name": "first"})`)))
		case 1, 3:
			return calls(callBlock("load", "code", codeArgs(t, `print(json.encode(load_value("item")))`)))
		default:
			return answer("done")
		}
	})
	for range 2 {
		if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: gateway.model(), Ephemeral: true}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "history.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ephemeral runs should leave no history database; stat error = %v", err)
	}
	for n, want := range map[int]string{2: `{"array":[null,true,9007199254740993],"name":"first"}` + "\n", 4: "null\n"} {
		if got := lastText(gateway.requests()[n]); got != want {
			t.Errorf("request %d: result = %q, want %q", n, got, want)
		}
	}
}
