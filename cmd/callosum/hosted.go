package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// hostCallTimeout bounds each request to the host that is not a stream.
const hostCallTimeout = 30 * time.Second

// maxSocketPath is the longest socket path that fits sun_path on darwin;
// the default path is checked against it so the user learns the fix.
const maxSocketPath = 103

// hostCommand runs `callosum host SUBCOMMAND ...`. The host and its runs
// belong to package hosted and the runtime; this only translates the
// command line and renders what the host reports.
func hostCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	if args[0] == "bridge" {
		// The bridge is for programs: its request arrives on stdin and every
		// answer, including a usage error, is a JSON line on stdout.
		return hostBridge(args[1:], os.Stdin, out)
	}
	switch args[0] {
	case "assistant":
		return hostAssistantCommand(args[1:], os.Stdin, out, errOut)
	case "soma":
		return hostSomaCommand(args[1:], os.Stdin, out, errOut)
	case "serve", "pair", "list", "revoke":
		return hostAccessCommand(args[0], args[1:], out, errOut)
	}
	flags := flag.NewFlagSet("callosum host", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	socket := flags.String("socket", "", "")
	var (
		start     wire.StartRequest
		requestID *string
		timeout   *time.Duration
		detach    *bool
		after     *int64
		minArgs   = 1
	)
	sub := args[0]
	switch sub {
	case "start":
		flags.StringVar(&start.Upstream, "upstream", "", "")
		flags.StringVar(&start.Model, "model", "", "")
		flags.StringVar(&start.Effort, "effort", "", "")
		requestID = flags.String("request-id", "", "")
		timeout = flags.Duration("timeout", 0, "")
		detach = flags.Bool("detach", false, "")
	case "attach":
		after = flags.Int64("after", -1, "")
	case "status":
		minArgs = 0
	case "cancel":
	default:
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	err := flags.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return printUsage(out)
	}
	set := map[string]bool{}
	bad := err != nil || flags.NArg() < minArgs || flags.NArg() > 1
	flags.Visit(func(f *flag.Flag) {
		set[f.Name] = true
		bad = bad || strings.TrimSpace(f.Value.String()) == ""
	})
	bad = bad ||
		set["request-id"] && !runtime.ValidRequestID(*requestID) ||
		set["timeout"] && *timeout <= 0 ||
		set["after"] && *after < 0
	for _, arg := range flags.Args() {
		bad = bad || strings.TrimSpace(arg) == ""
	}
	if bad {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}

	rt := hostRuntime()
	path, err := socketPath(rt, *socket)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	h := hostClient{c: client.New(path), path: path, errOut: errOut}
	switch sub {
	case "start":
		id := *requestID
		if id == "" {
			id = rand.Text()
		}
		start.RequestID, start.Prompt, start.TimeoutMS = id, flags.Arg(0), timeout.Milliseconds()
		return h.start(start, *detach, out)
	case "attach":
		from := client.Latest()
		if *after >= 0 {
			from = client.After(uint64(*after))
		}
		return h.attach(flags.Arg(0), from, out)
	case "status":
		if flags.NArg() == 0 {
			return h.host()
		}
		return h.status(flags.Arg(0))
	default:
		return h.cancel(flags.Arg(0))
	}
}

// socketPath is the socket a host command uses: flag when given, else the
// default for this workspace, <data dir>/host/<digest of the canonical
// workspace>.sock, so every command in one directory finds its host.
func socketPath(rt *runtime.Runtime, flag string) (string, error) {
	if flag != "" {
		abs, err := filepath.Abs(flag)
		if err != nil {
			return "", fmt.Errorf("cannot resolve the socket path: %w", err)
		}
		return abs, nil
	}
	dir := dataDir()
	switch {
	case dir == "":
		return "", errors.New(errText(runtime.ErrNoDataDir))
	case !filepath.IsAbs(dir):
		return "", errors.New(errText(runtime.ErrDataDirRelative))
	}
	workspace, err := rt.Workspace()
	if err != nil {
		return "", errors.New("cannot resolve this directory as a workspace")
	}
	return defaultSocket(dir, workspace)
}

// defaultSocket is the default socket of the host of a canonical workspace.
func defaultSocket(dir, workspace string) (string, error) {
	sum := sha256.Sum256([]byte(workspace))
	path := filepath.Join(dir, "host", hex.EncodeToString(sum[:8])+".sock")
	if len(path) > maxSocketPath {
		return "", fmt.Errorf("the default socket path %s is %d bytes, over the limit of %d; pass --socket with a shorter path or set a shorter CALLOSUM_HOME", path, len(path), maxSocketPath)
	}
	return path, nil
}

// serveHost serves a durable host for this workspace in the foreground
// until an interrupt or SIGTERM, then shuts it down.
func serveHost(rt *runtime.Runtime, path string, remoteCfg *hosted.RemoteConfig, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: rt.WithControlSocket(path), DataDir: dataDir(), DefaultTimeout: defaultTimeout, Remote: remoteCfg})
	if err != nil {
		if remoteCfg != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: cannot start remote-enabled host; check the socket, listen address, certificate/key and registry")
		} else {
			_, _ = fmt.Fprintf(errOut, "callosum: cannot serve %s: %s\n", path, errText(err))
		}
		return 1
	}
	served := make(chan error, 1)
	go func() { served <- h.Serve(ctx) }()

	// The identity is asked of the served socket, so it is printed only
	// once the host answers there.
	ictx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	info, err := client.New(path).Host(ictx)
	cancel()
	switch {
	case err == nil:
		_, _ = fmt.Fprintf(errOut, "host serving socket=%s workspace=%s pid=%d instance=%s started=%s\n",
			path, info.Workspace, info.PID, info.InstanceID, info.StartedAt.Format(time.RFC3339))
		if addr := h.RemoteAddr(); addr != "" {
			_, _ = fmt.Fprintf(errOut, "host remote serving https://%s (paired clients have your OS user authority)\n", addr)
		}
		_, _ = fmt.Fprintln(errOut, "callosum: host runs are agent runs with tools as your OS user; any process of your OS user can use this socket; stop with Ctrl-C")
	case ctx.Err() == nil:
		_, _ = fmt.Fprintln(errOut, "callosum: the host does not answer on its own socket:", err)
	}
	var serveErr error
	select {
	case <-ctx.Done():
		_, _ = fmt.Fprintln(errOut, "host stopping: new runs are refused and active runs cancelled")
		serveErr = <-served
	case serveErr = <-served:
	}
	if serveErr != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: host failed:", serveErr)
		return 1
	}
	_, _ = fmt.Fprintf(errOut, "host stopped instance=%s\n", info.InstanceID)
	return 0
}

// hostClient is one client command against the host at path.
type hostClient struct {
	c      *client.Client
	path   string
	errOut io.Writer
}

func (h hostClient) start(req wire.StartRequest, detach bool, out io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The host checks the workspace it serves against this directory.
	req.Workspace, _ = os.Getwd()
	cctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	started, err := h.c.Start(cctx, req)
	cancel()
	if err != nil {
		var refused *client.Error
		if !errors.Is(err, client.ErrUnavailable) && !errors.As(err, &refused) {
			_, _ = fmt.Fprintf(h.errOut, "callosum: the start's outcome is unknown (%v); resending with --request-id %s reports the run if it started and starts nothing new\n", err, req.RequestID)
			return 1
		}
		return h.refused(err, "", req.RequestID)
	}
	run := started.Run
	_, _ = fmt.Fprintf(h.errOut, "run=%s conversation=%s request=%s duplicate=%t status=%s\n",
		run.RunID, run.ConversationID, req.RequestID, started.Duplicate, run.Status)
	if detach {
		if run.Status == wire.StatusEnded && run.Result != nil {
			hostReport(h.errOut, run.RunID, run.Result, run.Saved)
			return outcomeStatus(run.Result.Outcome)
		}
		_, _ = fmt.Fprintf(h.errOut, "callosum: run %s continues on the host; follow it with: callosum host attach %s\n", run.RunID, run.RunID)
		return 0
	}
	return h.follow(ctx, run.RunID, client.Latest(), out)
}

func (h hostClient) attach(runID string, from client.Position, out io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Following waits for a host that went away to return; one that is not
	// there at all is reported at once.
	pctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	_, err := h.c.Host(pctx)
	cancel()
	if err != nil {
		return h.refused(err, runID, "")
	}
	return h.follow(ctx, runID, from, out)
}

// follow renders a run to its end: text on out, everything else on
// errOut. Ending it early leaves the run to the host.
func (h hostClient) follow(ctx context.Context, runID string, from client.Position, out io.Writer) int {
	var shown strings.Builder // the text written to out
	var writeErr error
	write := func(s string) {
		if s != "" && writeErr == nil {
			if _, writeErr = io.WriteString(out, s); writeErr == nil {
				shown.WriteString(s)
			}
		}
	}
	view, err := h.c.Follow(ctx, runID, from, func(f wire.Frame) error {
		if s := f.Snapshot; s != nil {
			_, _ = fmt.Fprintf(h.errOut, "snapshot run=%s conversation=%s status=%s state=%s cursor=%d saved=%t\n",
				s.RunID, s.ConversationID, s.Status, s.State, s.Cursor, s.Saved)
			snapshotDiagnosticLines(h.errOut, s)
			if s.Saved {
				_, _ = fmt.Fprintf(h.errOut, "callosum: run %s is reported from the work history; its events are not replayed\n", s.RunID)
			}
			// A snapshot replaces what was known; text already shown is not
			// shown again.
			if rest, ok := strings.CutPrefix(s.Text, shown.String()); ok {
				write(rest)
			} else {
				_, _ = fmt.Fprintln(h.errOut, "callosum: the host's snapshot does not continue the text shown; showing its full text")
				write("\n" + s.Text)
			}
			if s.Status == wire.StatusEnded && s.Result != nil {
				hostReport(h.errOut, s.RunID, s.Result, s.Saved)
			}
			return writeErr
		}
		e := f.Event
		switch e.Kind {
		case wire.EventText:
			write(e.Text)
		case wire.EventOutcome:
			hostReport(h.errOut, runID, e.Result, false)
		default:
			eventLine(h.errOut, *e)
		}
		return writeErr
	})
	switch {
	case writeErr != nil:
		_, _ = fmt.Fprintf(h.errOut, "callosum: could not write response; run %s continues on the host\n", runID)
		return 1
	case err == nil && view.Result != nil:
		return outcomeStatus(view.Result.Outcome)
	case err == nil:
		return 1
	case ctx.Err() != nil:
		_, _ = fmt.Fprintf(h.errOut, "callosum: stopped following run %s; it continues on the host (cancel it with: callosum host cancel %s)\n", runID, runID)
		return 130
	case errors.Is(err, client.ErrDisconnected), errors.Is(err, client.ErrUnavailable):
		_, _ = fmt.Fprintf(h.errOut, "callosum: lost the host while following run %s (%v); if the host still serves it, it continues: attach again with: callosum host attach --after %d %s\n", runID, err, view.Cursor, runID)
		return 1
	case errors.Is(err, client.ErrProtocol):
		_, _ = fmt.Fprintf(h.errOut, "callosum: cannot read the host's stream for run %s: %v\n", runID, err)
		return 1
	}
	return h.refused(err, runID, "")
}

func (h hostClient) host() int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	info, err := h.c.Host(ctx)
	if err != nil {
		return h.refused(err, "", "")
	}
	_, _ = fmt.Fprintf(h.errOut, "host socket=%s workspace=%s pid=%d instance=%s started=%s durable=%t\n",
		h.path, info.Workspace, info.PID, info.InstanceID, info.StartedAt.Format(time.RFC3339), info.Durable)
	return 0
}

func (h hostClient) status(runID string) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	s, err := h.c.Snapshot(ctx, runID)
	if err != nil {
		return h.refused(err, runID, "")
	}
	_, _ = fmt.Fprintf(h.errOut, "run=%s conversation=%s status=%s state=%s cursor=%d saved=%t not_owned=%t\n",
		s.RunID, s.ConversationID, s.Status, s.State, s.Cursor, s.Saved, s.NotOwned)
	if s.Status == wire.StatusEnded && s.Result != nil {
		hostReport(h.errOut, s.RunID, s.Result, s.Saved)
	}
	return 0
}

func (h hostClient) cancel(runID string) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	s, err := h.c.Cancel(ctx, runID)
	if err != nil {
		return h.refused(err, runID, "")
	}
	_, _ = fmt.Fprintf(h.errOut, "run=%s status=%s\n", s.RunID, s.Status)
	if s.Status == wire.StatusEnded && s.Result != nil {
		hostReport(h.errOut, s.RunID, s.Result, s.Saved)
	} else {
		_, _ = fmt.Fprintf(h.errOut, "callosum: cancellation requested; see the outcome with: callosum host attach %s\n", s.RunID)
	}
	return 0
}

// refused words an error from the host for this command and gives the
// exit status. runID and requestID are set when the request named them.
func (h hostClient) refused(err error, runID, requestID string) int {
	var e *client.Error
	if errors.Is(err, client.ErrUnavailable) {
		_, _ = fmt.Fprintf(h.errOut, "callosum: no host is serving %s; start one in the foreground in this directory with: callosum host serve; nothing was started\n", h.path)
		return 1
	}
	if !errors.As(err, &e) {
		_, _ = fmt.Fprintln(h.errOut, "callosum:", err)
		return 1
	}
	var msg string
	switch e.Code {
	case wire.CodeUnknownRun:
		msg = fmt.Sprintf("the host knows no run %s of its workspace", runID)
	case wire.CodeNotOwner:
		msg = fmt.Sprintf("run %s is live in another process; this host does not own it and cannot follow or cancel it; attach again once it ended", runID)
	case wire.CodeWorkspaceMismatch:
		msg = fmt.Sprintf("the host at %s serves another workspace, not this directory; run callosum host serve here, or pass this directory's --socket; nothing was started", h.path)
	case wire.CodeRequestConflict:
		msg = fmt.Sprintf("request ID %s was already used with different run input; choose another --request-id; nothing was started", requestID)
	case wire.CodeBusy:
		msg = fmt.Sprintf("the host is busy: %s; nothing was started", e.Message)
	case wire.CodeShuttingDown:
		msg = "the host is shutting down; nothing was started"
	default:
		msg = "the host refused the request: " + e.Message
	}
	_, _ = fmt.Fprintln(h.errOut, "callosum:", msg)
	return 1
}

// eventLine writes the progress line of a hosted run's event, in the
// format the other commands use.
func eventLine(errOut io.Writer, e wire.Event) {
	var b strings.Builder
	switch e.Kind {
	case wire.EventRequest:
		_, _ = fmt.Fprintf(&b, "request=%s number=%d\n", e.Request.RequestID, e.Request.Number)
	case wire.EventState:
		if e.State != "idle" {
			_, _ = fmt.Fprintf(&b, "state=%s\n", e.State)
		}
	case wire.EventTool:
		t := e.Tool
		_, _ = fmt.Fprintf(&b, "request=%s operation=%s tool=%s phase=%s", t.RequestID, t.OperationID, t.Name, t.Phase)
		elapsed := time.Duration(t.ElapsedMS) * time.Millisecond
		if t.Outcome != "" {
			_, _ = fmt.Fprintf(&b, " outcome=%s elapsed=%s truncated=%t", t.Outcome, elapsed, t.Truncated)
		} else if t.Phase == "running" {
			_, _ = fmt.Fprintf(&b, " elapsed=%s", elapsed.Round(time.Second))
		}
		if t.ShellStatus != "" {
			_, _ = fmt.Fprintf(&b, " shell_status=%s", t.ShellStatus)
		}
		if t.ExitCode != nil {
			_, _ = fmt.Fprintf(&b, " exit_code=%d", *t.ExitCode)
		}
		b.WriteString(toolDetail(inference.ToolInfo{MCPStatus: t.MCPStatus, MCPTool: t.MCPTool}))
		if t.ChangedPath != "" {
			_, _ = fmt.Fprintf(&b, " changed=%q", t.ChangedPath)
		}
		b.WriteString("\n")
	case wire.EventDiagnostic:
		diagnosticLine(&b, e.Diagnostic)
	case wire.EventSteering:
		s := e.Steering
		_, _ = fmt.Fprintf(&b, "steering phase=%s id=%s request=%s\n", s.Phase, s.ID, s.RequestID)
	default:
	}
	_, _ = io.WriteString(errOut, b.String())
}

// hostReport writes the outcome line of a hosted run.
func hostReport(errOut io.Writer, runID string, r *wire.Result, saved bool) {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "run=%s outcome=%s", runID, r.Outcome)
	if saved {
		// The work history keeps only the outcome and elapsed time.
		_, _ = fmt.Fprintf(&b, " elapsed=%s saved=true\n", time.Duration(r.ElapsedMS)*time.Millisecond)
	} else {
		_, _ = fmt.Fprintf(&b, " partial=%t upstream_outcome=%s elapsed=%s", r.Partial, r.UpstreamOutcome, time.Duration(r.ElapsedMS)*time.Millisecond)
		if u := r.Usage; u != nil {
			_, _ = fmt.Fprintf(&b, " input_tokens=%d output_tokens=%d cache_read=%d cache_write=%d", u.Input, u.Output, u.CacheRead, u.CacheWrite)
		} else {
			b.WriteString(" tokens=unknown")
		}
		_, _ = fmt.Fprintf(&b, " requests=%d calls=%d usage_partial=%t", r.Requests, r.ToolCalls, r.UsagePartial)
		if r.FinishReason != "" {
			_, _ = fmt.Fprintf(&b, " finish=%q", r.FinishReason)
		}
		b.WriteString("\n")
	}
	if f := r.Failure; f != nil {
		_, _ = fmt.Fprintf(&b, "callosum: %s: %s\n", f.Category, f.Message)
	}
	_, _ = io.WriteString(errOut, b.String())
}

// outcomeStatus is the exit status of a run's outcome, as for other runs.
func outcomeStatus(outcome string) int {
	switch outcome {
	case "completed":
		return 0
	case "cancelled":
		return 130
	default:
		return 1
	}
}
