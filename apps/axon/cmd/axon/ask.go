// Command axon runs a terminal-based coding agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
)

func init() {
	commands["ask"] = askCommand
}

type askOutput struct {
	FinalOutput string          `json:"final_output"`
	SessionID   string          `json:"session_id"`
	Usage       core.Usage      `json:"usage"`
	ToolCalls   int             `json:"tool_calls"`
	ElapsedMS   int64           `json:"elapsed_ms"`
	Check       *check.Report   `json:"check"`
	Record      *core.RunRecord `json:"record"`
	ReadOnly    bool            `json:"read_only"`
	ReadCalls   int             `json:"read_calls"`
	Scripts     int             `json:"scripts"`
	Requests    int             `json:"requests"`
}

// askJSON encodes a successful run; errors have no JSON output.
func askJSON(runErr error, out askOutput) ([]byte, bool, error) {
	if runErr != nil {
		return nil, false, nil
	}
	data, err := json.Marshal(out)
	return data, true, err
}

func writeAskJSON(w io.Writer, runErr error, out askOutput) error {
	data, print, err := askJSON(runErr, out)
	if err != nil || !print {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func askCommand(args []string) int { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "print one JSON object with the result")
	resume := fs.String("resume", "", "continue a saved session: an id, a path, or last")
	model := fs.String("model", "", "model as provider/model")
	effort := fs.String("effort", "", "thinking level: off, minimal, low, medium, high, xhigh")
	readOnly := fs.Bool("ro", false, "read-only mode: refuse edit and write; --ro=false turns it off for a resumed session")
	var imagePaths []string
	fs.Func("image", "attach an image file to the prompt; repeatable", func(p string) error {
		imagePaths = append(imagePaths, p)
		return nil
	})
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: axon ask [--json] [--ro] [--resume <id|last>] [--model <provider/model>] [--effort <level>] [--image <path>]... [prompt]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var mode *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "ro" {
			mode = readOnly
		}
	})

	if *effort != "" && !slices.Contains(config.ThinkingLevels, *effort) {
		fmt.Fprintf(os.Stderr, "axon: unknown thinking level %q: use one of %s\n", *effort, strings.Join(config.ThinkingLevels, ", "))
		return 2
	}

	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "axon: reading the prompt from standard input:", err)
			return 1
		}
		prompt = strings.TrimRight(string(data), "\r\n")
	}
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(os.Stderr, "axon: no prompt given in the arguments or on standard input")
		return 2
	}

	images, err := loadImages(imagePaths)
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 2
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	sink := &askSink{stdout: os.Stdout, stderr: os.Stderr, printText: !*asJSON}
	s, err := app.Open(app.Options{Cwd: cwd, Model: *model, Thinking: *effort, Resume: *resume, Sink: sink, ReadOnly: mode})
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	for _, w := range s.Warnings {
		fmt.Fprintln(os.Stderr, "axon: warning:", w)
	}
	if *resume != "" && s.Dir() != cwd {
		fmt.Fprintf(os.Stderr, "axon: session %s works in %s\n", s.Log.ID(), s.Dir())
	}

	before := s.Agent.Usage()
	ctx, stop := signalContext()
	defer stop()
	// Deferred after stop, so it runs first, while a second signal is still caught.
	defer s.Close(context.Background(), "other")
	source := "startup"
	if *resume != "" {
		source = "resume"
	}
	s.Start(ctx, source)
	if ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "axon: aborted")
		return 130
	}

	text, unknown := s.Expand(prompt)
	for _, name := range unknown {
		fmt.Fprintf(os.Stderr, "axon: unknown skill %q left as written\n", name)
	}
	blocks, err := attach.Store(s.Log.Blobs(), images)
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	sink.track = newRunTrack(time.Now(), s.Subagents.Usage())
	err = s.Agent.Run(ctx, attach.UserMessage(text, blocks))
	s.Scheduler.RunEnded(err)
	if err == nil {
		err = settle(ctx, s)
	}
	summarize := !*asJSON && (s.Config.Settings.RunSummary == nil || *s.Config.Settings.RunSummary)
	if err != nil {
		if *asJSON {
			_ = writeAskJSON(os.Stdout, err, askOutput{})
		}
		outcome := OutcomeFailed
		if errors.Is(err, context.Canceled) {
			outcome = OutcomeInterrupted
			fmt.Fprintln(os.Stderr, "axon: aborted")
		} else {
			fmt.Fprintln(os.Stderr, "axon:", err)
		}
		if summarize {
			printRunSummary(os.Stderr, sink.track.stats(time.Now(), s.Subagents.Usage(), outcome))
		}
		if outcome == OutcomeInterrupted {
			return 130
		}
		return 1
	}
	st := sink.track.stats(time.Now(), s.Subagents.Usage(), OutcomeDone)
	gate := s.Gate.Last()
	if !*asJSON && gate.Result != "none" {
		fmt.Fprintln(os.Stderr, "check:", gate.Result)
	}
	if summarize {
		printRunSummary(os.Stderr, st)
	}
	if *asJSON {
		out := sink.result()
		out.SessionID = s.Log.ID()
		out.ElapsedMS = st.Elapsed.Milliseconds()
		out.Usage = s.Subagents.Usage()
		out.Usage.Sub(before)
		out.Check = &gate
		out.Record = s.Gate.Record()
		out.ReadOnly = s.Agent.ReadOnly()
		out.ReadCalls, out.Scripts = st.Reads, st.Scripts
		out.Requests = st.Requests
		if err := writeAskJSON(os.Stdout, err, out); err != nil {
			fmt.Fprintln(os.Stderr, "axon:", err)
			return 1
		}
	}
	if s.Gate.Exhausted() {
		return 3
	}
	return 0
}

// settle drives s until the agent has stopped, nothing is queued from a
// subagent, no subagent runs, and a gate waiting for subagents has fired.
func settle(ctx context.Context, s *app.Session) error {
	for {
		var err error
		switch s.Scheduler.Next("subagent") {
		case app.ActContinue:
			err = s.Agent.Continue(ctx)
		case app.ActGate:
			err = s.Agent.FinishPending(ctx)
		case app.ActWait:
			select {
			case <-s.Subagents.Wakes():
				s.Scheduler.SubagentWoke()
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		case app.ActNone, app.ActDone:
			return nil
		}
		s.Scheduler.RunEnded(err)
		if err != nil {
			return err
		}
	}
}

func loadImages(paths []string) ([]core.Image, error) {
	if len(paths) > attach.MaxCount {
		return nil, fmt.Errorf("at most %d images per message", attach.MaxCount)
	}
	var out []core.Image
	for _, p := range paths {
		img, err := attach.Load(p)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, nil
}

// askSink prints the text of each completed reply to stdout and progress to
// stderr, and keeps what the JSON output reports.
type askSink struct {
	stdout, stderr io.Writer
	printText      bool

	mu        sync.Mutex
	final     string
	toolCalls int
	track     *runTrack
}

func (s *askSink) Emit(e core.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.track != nil {
		s.track.observe(e)
	}
	switch e.Kind {
	case core.EvAssistant:
		text := e.Message.Text()
		if s.printText && text != "" && e.Message.StopReason != core.StopAborted {
			if !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			_, _ = io.WriteString(s.stdout, text)
		}
		s.final = e.Message.Text()
	case core.EvToolStart:
		s.toolCalls++
		_, _ = fmt.Fprintf(s.stderr, "%stool: %s %s\n", nestedIndent(e.Parent), e.Call.Name, mainArgument(e.Call.Name, e.Call.Args))
	case core.EvToolEnd:
		if e.Message != nil && e.Message.IsError {
			_, _ = fmt.Fprintf(s.stderr, "%stool %s failed: %s\n", nestedIndent(e.Parent), e.Call.Name, firstLine(e.Message.Text()))
		}
	case core.EvRetry, core.EvNotice:
		_, _ = fmt.Fprintln(s.stderr, "axon:", e.Text)
	case core.EvRunStart, core.EvDelta, core.EvRunEnd, core.EvCheckStart, core.EvCheckEnd, core.EvDelivered, core.EvRunRecord:
		// Other events have nothing to print.
	}
}

func (s *askSink) result() askOutput {
	s.mu.Lock()
	defer s.mu.Unlock()
	return askOutput{FinalOutput: s.final, ToolCalls: s.toolCalls}
}

// nestedIndent is the indentation of the lines of a call nested under parent.
func nestedIndent(parent string) string {
	if parent == "" {
		return ""
	}
	return "  "
}

// mainArgument picks the argument that best names what a call does.
func mainArgument(name string, args json.RawMessage) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	switch name {
	case "ask_user_question":
		if s, ok := questionSummary(args); ok {
			return s
		}
	case "multi_grep":
		var a struct {
			Patterns []string `json:"patterns"`
		}
		if json.Unmarshal(args, &a) == nil && len(a.Patterns) > 0 {
			return firstLine(strings.Join(a.Patterns, " | "))
		}
	case "mcp":
		if s, ok := mcpSummary(args); ok {
			return firstLine(s)
		}
	case "codemode":
		var a struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(args, &a) == nil {
			for _, line := range strings.Split(a.Code, "\n") {
				if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
					return t
				}
			}
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) == nil {
		for _, k := range []string{"query", "path", "command", "pattern", "description", "agent_id", "question_id", "handle"} {
			var v string
			if json.Unmarshal(fields[k], &v) == nil && v != "" {
				return firstLine(v)
			}
		}
	}
	return firstLine(string(args))
}

func questionSummary(args json.RawMessage) (string, bool) {
	var a struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
		} `json:"questions"`
	}
	if json.Unmarshal(args, &a) != nil || len(a.Questions) == 0 {
		return "", false
	}
	q := a.Questions[0]
	s := strings.TrimSpace(q.Question)
	if s == "" {
		s = strings.TrimSpace(q.Header)
	}
	if s == "" {
		return "", false
	}
	s = firstLine(s)
	if n := len(a.Questions) - 1; n > 0 {
		s += fmt.Sprintf(" (+%d more)", n)
	}
	return s, true
}

func mcpSummary(args json.RawMessage) (string, bool) {
	var a struct {
		Search   *string         `json:"search"`
		Describe json.RawMessage `json:"describe"`
		Server   string          `json:"server"`
		Tool     string          `json:"tool"`
	}
	if json.Unmarshal(args, &a) != nil {
		return "", false
	}
	target := a.Tool
	if a.Server != "" {
		target = a.Server + "/" + a.Tool
	}
	var describeName string
	describe := string(a.Describe) == "true"
	if json.Unmarshal(a.Describe, &describeName) == nil && describeName != "" {
		describe = true
		if a.Tool == "" {
			target = describeName
		}
	}
	switch {
	case a.Search != nil:
		return "search " + strconv.Quote(*a.Search), true
	case describe:
		return "describe " + target, true
	case a.Tool != "":
		return target, true
	}
	return "", false
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}

// signalContext is signal.NotifyContext for SIGINT, SIGTERM, and SIGHUP,
// except that SIGINT, the user pressing Ctrl+C, cancels with core.ErrAborted
// so the session records an abort rather than an interruption. stop restores
// the default handling.
func signalContext() (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		select {
		case sig := <-sigs:
			if sig == os.Interrupt {
				cancel(core.ErrAborted)
			} else {
				cancel(nil)
			}
		case <-done:
		}
	}()
	return ctx, func() {
		signal.Stop(sigs)
		close(done)
		cancel(nil)
	}
}
