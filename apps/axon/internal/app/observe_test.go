package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	_ "github.com/cheetahbyte/axon/internal/tools/bash"
	_ "github.com/cheetahbyte/axon/internal/tools/edit"
	"github.com/cheetahbyte/soma/pkg/server"
)

type observerProvider struct{}

func (observerProvider) Stream(context.Context, core.Request, func(core.Delta)) (core.Message, error) {
	return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
}
func TestSubagentEditMakesMainCommandStale(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AXON_HOME", t.TempDir())
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "main.go")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(repo, "docs/plans/p.md")
	if err := os.MkdirAll(filepath.Dir(plan), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, []byte("### Task 1: x\n- [ ] Run `true`. Expected: passes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "init"}} {
		c := exec.Command("git", args...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v %s", err, out)
		}
	}
	var calls atomic.Int32
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"edit1","type":"function","function":{"name":"edit","arguments":"{\"path\":\"main.go\",\"edits\":[{\"oldText\":\"old\",\"newText\":\"new\"}]}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
		} else {
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}
	}))
	defer chat.Close()
	root := t.TempDir()
	models := fmt.Sprintf(`{"providers":{"local":{"api":"openai-chat","baseUrl":%q,"apiKey":"fixture","models":[{"id":"m","contextWindow":80000,"input":["text"],"thinking":["off"]}]}}}`, chat.URL+"/v1")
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
	defer gateway.Shutdown(context.Background())
	srv := httptest.NewServer(gateway.Handler())
	defer srv.Close()
	cfg, err := config.ExplicitSoma(context.Background(), t.TempDir(), srv.URL, token, []string{"local/m"}, "local/m", "off")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{Cwd: repo, Config: cfg, Model: "local/m", Thinking: "off", Provider: observerProvider{}, Isolated: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background(), "test")
	s.Gate.Begin(context.Background(), repo)()
	bash, ok := tools.Get("bash")
	if !ok {
		t.Fatal("no bash")
	}
	r := bash.Run(context.Background(), core.ToolEnv{Cwd: repo, Observe: s.Gate}, []byte(`{"command":"true"}`))
	if r.IsError {
		t.Fatal(r)
	}
	var worker core.Tool
	for _, tool := range s.Subagents.Tools() {
		if tool.Spec().Name == "Agent" {
			worker = tool
		}
	}
	if worker == nil {
		t.Fatal("no Agent tool")
	}
	r = worker.Run(context.Background(), core.ToolEnv{Cwd: repo}, []byte(`{"prompt":"edit main.go","description":"edit file","subagent_type":"general-purpose","run_in_background":false}`))
	if r.IsError {
		t.Fatalf("worker %+v", r)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "new" {
		t.Fatalf("file %q err %v worker %+v", data, err, r)
	}
	if err := os.WriteFile(plan, []byte("### Task 1: x\n- [x] Run `true`. Expected: passes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	in := s.Gate.Finish(context.Background(), core.ToolEnv{Cwd: repo}, nil)
	if strings.Contains(in.Text, "stale") {
		s.Gate.Finish(context.Background(), core.ToolEnv{Cwd: repo}, nil)
	}
	record := s.Gate.Record()
	if record == nil || len(record.Steps) != 1 || record.Steps[0].State != "stale" {
		t.Fatalf("record %+v", record)
	}
}
