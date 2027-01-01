package rpc

import (
	"context"
	"errors"
	"fmt"
	"github.com/cheetahbyte/soma/pkg/server"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
)

// Use the real Soma client, gateway, and openai-chat adapter. Only the
// Chat Completions upstream is synthetic.
func testGateway(t *testing.T) (string, string) {
	t.Helper()
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture-chat" {
			t.Error("unexpected upstream request")
			http.Error(w, "unexpected", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":2}}

data: [DONE]

`)
	}))
	t.Cleanup(chat.Close)
	root := t.TempDir()
	models := fmt.Sprintf(`{"providers":{"local":{"api":"openai-chat","baseUrl":%q,"apiKey":"fixture-chat","models":[{"id":"m","contextWindow":80000,"input":["text","image"],"thinking":["off","low"],"inputPrice":1000,"outputPrice":1000},{"id":"alt","thinking":["off"]},{"id":"hidden"}]}}}`, chat.URL+"/v1")
	if err := os.WriteFile(filepath.Join(root, "models.json"), []byte(models), 0600); err != nil {
		t.Fatal(err)
	}
	if err := server.SingleUser(root, "fixture"); err != nil {
		t.Fatal(err)
	}
	_, token, err := server.MintToken(server.UserDir(root, "fixture"), "axon", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := server.NewMulti(server.MultiOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gateway.Handler())
	t.Cleanup(func() {
		srv.Close()
		if err := gateway.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return srv.URL, token
}

func TestExplicitSomaRPC(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	// scripts/trap-global.sh supplies a home that kills the process on access.
	home := os.Getenv("AXON_TRAP_HOME")
	if home == "" {
		home = filepath.Join(t.TempDir(), "forbidden-global")
		// A non-directory poisons every settings or credential lookup beneath it.
		if err := os.WriteFile(home, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("AXON_HOME", home)
	cwd := t.TempDir()
	var firstPath string
	for range 2 {
		root := t.TempDir()
		endpoint, token := testGateway(t)
		hello := fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"soma":{"endpoint":%q,"token":%q},"models":["local/m","local/alt"],"default_model":"local/m","default_thinking":"low"}}`, root, endpoint, token)
		start := func(resume string, flags ...string) *driverTest {
			return runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
				o.Cwd, o.Resume = cwd, resume
				if len(flags) == 2 {
					o.Model, o.Thinking = flags[0], flags[1]
				}
				s, err := startSession(ctx, o)
				if err == nil {
					err = s.RefreshModels()
				}
				return s, err
			}, nil)
		}
		// --model outside the offered catalog, or --effort the model lacks.
		for _, flags := range [][]string{{"local/hidden", ""}, {"local/m", "high"}} {
			p := start("", flags...)
			p.code(p.request("hello", hello), "startup_failed")
			if awaitDriver(t, p.done) == nil {
				t.Fatal("opened with", flags)
			}
		}
		p := start("")
		state := p.success(p.request("hello", hello))["state"].(map[string]any)
		if state["thinking"] != "low" {
			t.Fatal("wrong initial thinking")
		}
		id := state["session_id"].(string)
		result := p.success(p.request("models", `{}`))
		if !reflect.DeepEqual(result["models"], []any{"local/m", "local/alt"}) {
			t.Fatal(result)
		}
		details := result["details"].(map[string]any)
		if !reflect.DeepEqual(details["local/m"], map[string]any{"image_input": true, "thinking_levels": []any{"off", "low"}, "context_window": float64(80000)}) || len(details) != 2 {
			t.Fatal(details)
		}
		p.code(p.request("set_model", `{"model":"local/hidden"}`), "invalid_params")
		p.success(p.request("set_thinking", `{"thinking":"off"}`))
		p.success(p.request("set_model", `{"model":"local/alt"}`))
		if m := p.success(p.request("set_model", `{"model":"local/m"}`)); m["thinking"] != "off" {
			t.Fatal(m)
		}
		for range 2 {
			p.success(p.request("prompt", `{"text":"Describe","images":[{"name":"pixel.gif","data":"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"}]}`))
			seen := false
			for {
				f := awaitDriver(t, p.out)
				if f["kind"] == "assistant" {
					u := f["data"].(map[string]any)["message"].(map[string]any)["usage"].(map[string]any)
					if u["input"] != float64(8) || u["output"] != float64(2) || u["cost"] != 0.01 {
						t.Fatal(u)
					}
					seen = true
				}
				if f["type"] == "operation_finished" {
					if !seen || f["outcome"] != "completed" {
						t.Fatal(f)
					}
					break
				}
			}
		}
		p.shutdown()
		logs, _ := filepath.Glob(filepath.Join(root, "sessions", "*", "*.jsonl"))
		blobs, _ := filepath.Glob(filepath.Join(root, "sessions", "*", "*.blobs", "*"))
		if len(logs) != 1 || len(blobs) != 1 {
			t.Fatal("unexpected log/blob placement")
		}
		p = start(id)
		state = p.success(p.request("hello", hello))["state"].(map[string]any)
		if state["usage"].(map[string]any)["cost"] != 0.02 || state["thinking"] != "off" {
			t.Fatal(state)
		}
		history := p.success(p.request("history_page", `{}`))
		var assistants int
		for _, e := range history["entries"].([]any) {
			m, _ := e.(map[string]any)["message"].(map[string]any)
			if m["role"] == "assistant" {
				assistants++
				if m["usage"].(map[string]any)["cost"] != 0.01 {
					t.Fatal("lost saved cost")
				}
			}
		}
		if assistants != 2 {
			t.Fatal("wrong saved history")
		}
		p.shutdown()
		if firstPath != "" {
			p = start(firstPath)
			p.code(p.request("hello", hello), "startup_failed")
			if awaitDriver(t, p.done) == nil {
				t.Fatal("foreign resume succeeded")
			}
		}
		firstPath = logs[0]
	}
}

func TestExplicitSelector(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, fields := range []string{`"soma":{"endpoint":"http://127.0.0.1","token":"fixture"}`, `"scripted_model":{"replies":[]},"default_thinking":""`, `"scripted_model":{"replies":[]},"soma":{"endpoint":"","token":""}`, `"soma":{"endpoint":"http://127.0.0.1","token":""},"models":["a/b"],"default_model":"a/b","default_thinking":"off"`, `"models":[]`} {
		p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
			t.Error("opened session after incomplete or conflicting config")
			return nil, errors.New("unexpected open")
		}, nil)
		p.code(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,%s}}`, t.TempDir(), fields)), "startup_failed")
		if awaitDriver(t, p.done) == nil {
			t.Fatal("expected startup error")
		}
	}
}
