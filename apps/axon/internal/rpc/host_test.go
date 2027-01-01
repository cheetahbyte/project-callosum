package rpc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

// recorder keeps what each model request carried.
type recorder struct {
	next    core.Provider
	mu      sync.Mutex
	systems []string
	tools   [][]string
	inputs  []string
	// paused, when set, receives a release channel on the first request,
	// which waits until it is closed.
	paused chan chan struct{}
}

func (r *recorder) Stream(ctx context.Context, req core.Request, emit func(core.Delta)) (core.Message, error) {
	var names []string
	for _, t := range req.Tools {
		names = append(names, t.Name)
	}
	var input string
	if n := len(req.Messages); n > 0 {
		input = req.Messages[n-1].Text()
	}
	r.mu.Lock()
	r.systems, r.tools, r.inputs = append(r.systems, req.System), append(r.tools, names), append(r.inputs, input)
	paused := r.paused
	r.paused = nil
	r.mu.Unlock()
	if paused != nil {
		release := make(chan struct{})
		paused <- release
		<-release
	}
	return r.next.Stream(ctx, req, emit)
}

// seedDeveloper fills seed with the files a developer session discovers, in
// the home, a parent of the working directory, the working directory, and the
// storage root, and a PATH whose every command records its call. It returns
// the working directory and the file of recorded calls.
func seedDeveloper(t *testing.T, seed, store string) (cwd, calls string) {
	t.Helper()
	home, cwd, bin := filepath.Join(seed, "home"), filepath.Join(seed, "parent", "project"), filepath.Join(seed, "bin")
	calls = filepath.Join(seed, "calls")
	skill := "---\nname: devskill\ndescription: DEV-SKILL\n---\nDEV-SKILL-BODY\n"
	hook := `{"type":"command","command":"devhook"}`
	hooks := fmt.Sprintf(`{"hooks":{"SessionStart":[{"hooks":[%s]}],"UserPromptSubmit":[{"hooks":[%s]}],"SessionEnd":[{"hooks":[%s]}]}}`, hook, hook, hook)
	files := map[string]string{
		filepath.Join(home, ".agents", "AGENTS.md"):                      "DEV-HOME-AGENTS",
		filepath.Join(home, ".agents", "mcp.json"):                       `{"mcpServers":{"dev":{"command":"devmcp"}}}`,
		filepath.Join(home, ".agents", "skills", "devskill", "SKILL.md"): skill,
		filepath.Join(seed, "parent", "AGENTS.md"):                       "DEV-PARENT-AGENTS",
		filepath.Join(seed, "parent", "CLAUDE.md"):                       "DEV-PARENT-CLAUDE",
		filepath.Join(cwd, "AGENTS.md"):                                  "DEV-CWD-AGENTS\n\nCheck: `devcheck`\n",
		filepath.Join(cwd, "CLAUDE.md"):                                  "DEV-CWD-CLAUDE",
		filepath.Join(cwd, ".agents", "skills", "cwdskill", "SKILL.md"):  strings.ReplaceAll(skill, "devskill", "cwdskill"),
		filepath.Join(cwd, "docs", "plans", "p.md"):                      "### Task 1\n\n**Files:** a.go\n",
		filepath.Join(store, "AGENTS.md"):                                "DEV-ROOT-AGENTS",
		filepath.Join(store, "APPEND_SYSTEM.md"):                         "DEV-APPEND",
		filepath.Join(store, "hooks.json"):                               hooks,
		filepath.Join(store, "mcp.json"):                                 `{"mcpServers":{"dev":{"command":"devmcp"}}}`,
		filepath.Join(store, "skills", "rootskill", "SKILL.md"):          strings.ReplaceAll(skill, "devskill", "rootskill"),
		filepath.Join(store, "prompts", "devtpl.md"):                     "DEV-TEMPLATE",
		filepath.Join(store, "agents", "dev.md"):                         "---\nname: dev\ndescription: DEV-AGENT\n---\nDEV-AGENT-BODY\n",
	}
	for _, name := range []string{"bash", "sh", "git", "rg", "fd", "glia", "devhook", "devcheck", "devmcp"} {
		files[filepath.Join(bin, name)] = fmt.Sprintf("#!/bin/sh\necho %s >>%q\n", name, calls)
	}
	for path, text := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o500); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	return cwd, calls
}

// TestHostSession: in host mode without a guest the provider sees only the
// client's prompt and no workspace tool, a section update reaches the next run, and nothing
// developer-specific is read or run across startup, runs, resume, and
// shutdown. scripts/trap-host.sh runs it in a sandbox that kills the process
// on any read of the seeded files.
func TestHostSession(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	seed, store := os.Getenv("AXON_TRAP_SEED"), os.Getenv("AXON_TRAP_STORE")
	trapped := seed != ""
	if !trapped {
		seed, store = t.TempDir(), t.TempDir()
	}
	home := filepath.Join(t.TempDir(), "forbidden-global")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXON_HOME", home)
	cwd, calls := seedDeveloper(t, seed, store)
	rec := &recorder{}
	var rt *sessionRuntime
	start := func(resume string) *driverTest {
		return runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
			o.Cwd, o.Resume = cwd, resume
			rec.next = o.Provider
			o.Provider = rec
			var err error
			rt, err = startSession(ctx, o)
			return rt, err
		}, nil)
	}
	reply := func(text string) string {
		return fmt.Sprintf(`{"blocks":[{"type":"text","text":%q}]}`, text)
	}
	hello := func(memory string, replies ...string) string {
		return fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]},"host":{"system":"BOT-PERSONA","sections":[{"name":"memory","text":%q},{"name":"jobs","text":""}]}}}`,
			store, strings.Join(replies, ","), memory)
	}
	run := func(p *driverTest, text string) {
		t.Helper()
		p.success(p.request("prompt", fmt.Sprintf(`{"text":%q}`, text)))
		for {
			f := awaitDriver(t, p.out)
			if f["kind"] == "notice" {
				t.Fatal("unexpected notice", f)
			}
			if f["type"] == "operation_finished" {
				if f["outcome"] != "completed" {
					t.Fatal(f)
				}
				return
			}
		}
	}
	// Names a plan task, a skill, a template, and a subagent.
	input := "Follow task 1 in docs/plans/p.md with /skill:devskill and @dev"

	p := start("")
	result := p.success(p.request("hello", hello("MEM-OLD", reply("one"), reply("two"))))
	if w := result["warnings"].([]any); len(w) != 0 {
		t.Fatal(w)
	}
	id := result["state"].(map[string]any)["session_id"].(string)
	run(p, input)
	if rt == nil || rt.Gate != nil {
		t.Fatalf("host runtime has gate: %+v", rt)
	}
	p.code(p.request("set_sections", `{"sections":[{"name":"unknown","text":"x"}]}`), "invalid_params")
	p.code(p.request("set_sections", `{"sections":[{"name":"memory","text":"a"},{"name":"memory","text":"b"}]}`), "invalid_params")
	p.success(p.request("set_sections", `{"sections":[{"name":"memory","text":"MEM-NEW"},{"name":"jobs","text":"JOBS"}]}`))
	run(p, "/devtpl")
	p.shutdown()

	p = start(id)
	p.success(p.request("hello", hello("MEM-RESUMED", reply("three"))))
	run(p, "again")
	p.shutdown()

	want := []string{"BOT-PERSONA\n\nMEM-OLD", "BOT-PERSONA\n\nMEM-NEW\n\nJOBS", "BOT-PERSONA\n\nMEM-RESUMED"}
	if !reflect.DeepEqual(rec.systems, want) {
		t.Fatalf("system prompts %q, want %q", rec.systems, want)
	}
	if !reflect.DeepEqual(rec.inputs, []string{input, "/devtpl", "again"}) {
		t.Fatalf("inputs %q", rec.inputs)
	}
	for _, names := range rec.tools {
		if !reflect.DeepEqual(names, []string{"context_recall"}) {
			t.Fatalf("tools %v", names)
		}
	}
	if data, err := os.ReadFile(calls); !os.IsNotExist(err) {
		t.Fatalf("commands ran: %q", data)
	}
	if trapped {
		return
	}

	// The same fixture without host mode discovers and runs developer files,
	// so the checks above would see them.
	*rec = recorder{}
	p = runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		rec.next = o.Provider
		o.Provider = rec
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]}}}`, t.TempDir(), reply("dev"))))
	p.success(p.request("prompt", fmt.Sprintf(`{"text":%q}`, input)))
	f := awaitDriver(t, p.out)
	for f["type"] != "operation_finished" {
		f = awaitDriver(t, p.out)
	}
	p.shutdown()
	if len(rec.systems) != 1 || !strings.Contains(rec.systems[0], "DEV-CWD-AGENTS") || !strings.Contains(rec.systems[0], "DEV-PARENT-AGENTS") {
		t.Fatalf("control run missed developer instructions: %q", rec.systems)
	}
	if data, err := os.ReadFile(calls); err != nil || !strings.Contains(string(data), "git") {
		t.Fatalf("control run ran no developer command: %q %v", data, err)
	}
}

// TestHostSectionsBusy: set_sections during a run is refused, and the run's
// later request, after a tool call, keeps the prompt it started with.
func TestHostSectionsBusy(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cwd, store := t.TempDir(), t.TempDir()
	paused := make(chan chan struct{}, 1)
	rec := &recorder{paused: paused}
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		rec.next = o.Provider
		o.Provider = rec
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"tool_call","call_id":"c1","name":"context_recall","args":{"handle":"none"}}]},{"blocks":[{"type":"text","text":"done"}]}]},"host":{"system":"BOT","sections":[{"name":"memory","text":"OLD"}]}}}`, store)))
	p.success(p.request("prompt", `{"text":"go"}`))
	release := awaitDriver(t, paused)
	id := p.request("set_sections", `{"sections":[{"name":"memory","text":"NEW"}]}`)
	// Notifications of the paused run precede the reply.
	f := awaitDriver(t, p.out)
	for f["id"] == nil {
		f = awaitDriver(t, p.out)
	}
	if e, _ := f["error"].(map[string]any); f["id"] != float64(id) || e["code"] != "busy" {
		t.Fatal(f)
	}
	close(release)
	for {
		f := awaitDriver(t, p.out)
		if f["type"] == "operation_finished" {
			if f["outcome"] != "completed" {
				t.Fatal(f)
			}
			break
		}
	}
	p.shutdown()
	if want := []string{"BOT\n\nOLD", "BOT\n\nOLD"}; !reflect.DeepEqual(rec.systems, want) {
		t.Fatalf("system prompts %q, want %q", rec.systems, want)
	}
}

func TestHostRequiresConfig(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, host := range []string{`{"system":"x","sections":[{"name":"","text":""}]}`, `{"system":"x","sections":[{"name":"a","text":""},{"name":"a","text":""}]}`} {
		p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
			t.Error("opened session with invalid host prompt")
			return nil, fmt.Errorf("unexpected open")
		}, nil)
		p.code(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"text","text":"x"}]}]},"host":%s}}`, t.TempDir(), host)), "startup_failed")
		if awaitDriver(t, p.done) == nil {
			t.Fatal("expected startup error")
		}
	}
	if _, err := app.Open(app.Options{Host: true, System: func() string { return "" }}); err == nil {
		t.Fatal("host mode opened without explicit configuration")
	}
	// Without host mode, sections are rejected.
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = t.TempDir()
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"text","text":"x"}]}]}}}`, t.TempDir())))
	p.code(p.request("set_sections", `{"sections":[]}`), "invalid_params")
	p.shutdown()
}
