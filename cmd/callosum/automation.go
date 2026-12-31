package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/cheetahbyte/project-callosum/internal/automation"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// The automation command translates `callosum automation run` into
// Runtime.RunCommand and renders its events and result. The runtime owns
// validation, deduplication, the owner lock, dispatch and recovery; this
// file only parses flags, maps Ctrl-C to cancellation and picks an exit
// status. Nothing here reads model configuration.

const automationHelp = `Usage: callosum automation run --request-id ID --at TIME --start-within DURATION
           --timeout DURATION --cwd DIR -- /path/to/executable [ARG...]

Launches one exact command once, at TIME (RFC 3339 with a UTC offset), if
it can start before TIME plus the start window. No model is involved and
no flag or grant is needed. This process owns the run: keep it running
until it reports an outcome; if it exits, nothing launches. The command
runs as your OS user with your native access: the working directory is not
a sandbox. It gets the literal arguments, no shell, no PATH lookup, closed
stdin and an empty environment. Its output is shown here, at most 64 KiB
per stream, and never saved; history keeps a fingerprint of the command,
not the command. Status lines go to stderr. A failure is reported, never
retried.

Resending a request ID reports the original run without launching or
waiting. A request ID used for other input is refused.

Exit status: 0 when the command exited zero and that outcome was saved (or
a resend's original run did); 130 when stopped by Ctrl-C; 2 when the
request was invalid and nothing was accepted; otherwise 1.`

var errAutomationUsage = errors.New("automation run accepts only --request-id, --at, --start-within, --timeout and --cwd, " +
	"then -- and the command (see callosum automation run --help)")

// automationCommand runs `callosum automation ARGS`.
func automationCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] != "run" {
		if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
			return printText(out, automationHelp)
		}
		_, _ = fmt.Fprintln(errOut, "callosum: the only automation command is run (see callosum automation run --help)")
		return 2
	}
	req, help, err := parseAutomation(args[1:])
	if help {
		return printText(out, automationHelp)
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "callosum: %v; nothing was accepted\n", err)
		return 2
	}
	errOut = &lockedWriter{w: errOut}
	req.Stdout, req.Stderr = out, errOut
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	res, err := hostRuntime().RunCommand(ctx, req, func(e runtime.CommandEvent) { reportCommandEvent(errOut, e) })
	return reportCommand(errOut, res, err)
}

// parseAutomation parses the flags of automation run. Errors never repeat
// an argument, which may be private.
func parseAutomation(args []string) (req runtime.CommandRequest, help bool, err error) {
	var flags struct {
		RequestID   string `name:"request-id"`
		At          string
		StartWithin time.Duration
		Timeout     time.Duration
		Cwd         string
	}
	sep := slices.Index(args, "--")
	prefix := args
	if sep >= 0 {
		prefix = args[:sep]
	}
	parser, e := kong.New(&flags, kong.NoDefaultHelp(), kong.Writers(io.Discard, io.Discard))
	if e != nil {
		panic(e)
	}
	if slices.Contains(prefix, "--help") || slices.Contains(prefix, "-h") {
		return req, true, nil
	}
	ctx, e := parser.Parse(prefix)
	if e != nil {
		return req, false, errAutomationUsage
	}
	if sep < 0 || sep+1 == len(args) {
		return req, false, errors.New("put the command after --, starting with the absolute path of its executable")
	}
	argv := args[sep+1:]
	set := commandFlags(ctx)
	for _, name := range []string{"request-id", "at", "start-within", "timeout", "cwd"} {
		if !set[name] {
			return req, false, fmt.Errorf("--%s is required", name)
		}
	}
	when, err := automation.ParseAt(flags.At)
	if err != nil {
		return req, false, err
	}
	return runtime.CommandRequest{RequestID: flags.RequestID, At: when, StartWithin: flags.StartWithin, Timeout: flags.Timeout, Cwd: flags.Cwd, Argv: argv}, false, nil
}

func reportCommandEvent(w io.Writer, e runtime.CommandEvent) {
	switch e.Kind {
	case runtime.CommandAccepted:
		r := e.Record
		_, _ = fmt.Fprintf(w, "run=%s request_id=%q due=%s deadline=%s timeout=%s\n",
			r.RunID, r.RequestID, r.At.Format(time.RFC3339Nano), r.Deadline.Format(time.RFC3339Nano), r.Timeout)
		_, _ = fmt.Fprintln(w, "callosum: this process owns the run; keep it running until it reports an outcome, or nothing launches")
	case runtime.CommandWaiting:
		_, _ = fmt.Fprintf(w, "run=%s state=waiting\n", e.RunID)
	case runtime.CommandLaunched:
		_, _ = fmt.Fprintf(w, "run=%s state=launched\n", e.RunID)
	case runtime.CommandStopping:
		_, _ = fmt.Fprintf(w, "run=%s state=stopping: killing the command's process group\n", e.RunID)
	}
}

// reportCommand prints the terminal status of RunCommand and returns the
// exit status.
func reportCommand(w io.Writer, res runtime.CommandResult, err error) int {
	switch {
	case res.RunID == "" && errors.Is(err, runtime.ErrCommandInvalid):
		_, _ = fmt.Fprintf(w, "callosum: %v; nothing was accepted\n", errors.Unwrap(err))
		return 2
	case res.RunID == "" && errors.Is(err, runtime.ErrRequestReused):
		_, _ = fmt.Fprintln(w, "callosum: request ID was already used for other input; nothing was accepted")
		return 1
	case res.RunID == "":
		_, _ = fmt.Fprintf(w, "callosum: %v; nothing was accepted\n", err)
		return 1
	case res.Resent:
		return reportResend(w, res.Record)
	}
	o := res.Outcome
	line := fmt.Sprintf("run=%s disposition=%s", res.RunID, o.Disposition)
	if o.ExitCode != nil {
		line += " exit_code=" + strconv.Itoa(*o.ExitCode)
	}
	if o.Reason != "" {
		line += " reason=" + o.Reason
	}
	if err == nil {
		line += " outcome=" + runtime.CommandOutcomeName(o)
	} else {
		line += " outcome=not_committed"
	}
	_, _ = fmt.Fprintln(w, line)
	_, _ = fmt.Fprintln(w, "callosum: "+describeDisposition(string(o.Disposition), o.Reason, o.ExitCode, o.Launched))
	if o.Launched && o.Disposition != automation.Exited || o.Disposition == automation.Unknown {
		_, _ = fmt.Fprintln(w, "callosum: the command may have run: its effects are uncertain and nothing was rolled back; verify them before scheduling it again")
	}
	if err != nil {
		_, _ = fmt.Fprintln(w, "callosum: the outcome could not be saved; the run stays unfinished until recovery in this data directory records it")
		return 1
	}
	switch {
	case res.Success():
		return 0
	case o.Disposition == automation.Stopped:
		return 130
	}
	return 1
}

// describeDisposition explains a disposition in one sentence.
func describeDisposition(d, reason string, code *int, launched bool) string {
	switch automation.Disposition(d) {
	case automation.Exited:
		if code == nil {
			return "the command exited"
		}
		return fmt.Sprintf("the command exited with status %d", *code)
	case automation.Missed:
		return "missed: the start deadline passed before launch; nothing was launched"
	case automation.Refused:
		return "refused (" + reason + "): a dispatch check failed; nothing was launched"
	case automation.NotStarted:
		return "not started (" + reason + "); nothing was launched"
	case automation.LaunchFailed:
		return "launch failed: the operating system did not start the command"
	case automation.TimedOut:
		return "timeout: the command ran past its timeout and its process group was killed"
	case automation.Stopped:
		if launched {
			return "stopped after launch: the command's process group was killed"
		}
		return "stopped before launch; nothing was launched"
	case automation.Unknown:
		return "outcome unknown: a launch intent was committed but no outcome was saved"
	}
	return "disposition " + d
}

// reportResend reports the original run of an exact resend. Nothing waited,
// launched or was written.
func reportResend(w io.Writer, rec runtime.CommandRecord) int {
	line := fmt.Sprintf("run=%s request_id=%q", rec.RunID, rec.RequestID)
	switch {
	case rec.Outcome != "":
		line += fmt.Sprintf(" disposition=%s outcome=%s", rec.Disposition, rec.Outcome)
		if rec.ExitCode != nil {
			line += " exit_code=" + strconv.Itoa(*rec.ExitCode)
		}
		_, _ = fmt.Fprintln(w, line)
		_, _ = fmt.Fprintln(w, "callosum: request ID was already accepted and settled: "+describeDisposition(rec.Disposition, rec.Reason, rec.ExitCode, rec.Launched)+"; nothing was launched now")
		if rec.Outcome == "completed" {
			return 0
		}
	case rec.Live:
		_, _ = fmt.Fprintln(w, line+" state="+rec.State+" live=true")
		_, _ = fmt.Fprintln(w, "callosum: request ID was already accepted; another callosum process still owns that run; nothing was launched now")
	case rec.Recovery != nil:
		_, _ = fmt.Fprintf(w, "%s state=%s live=false recovery=%s launch=%s\n", line, rec.State, rec.Recovery.Disposition, rec.Recovery.Launch)
		_, _ = fmt.Fprintln(w, "callosum: request ID was already accepted; its owner exited before an outcome and it was recovered; nothing was launched now")
	default:
		_, _ = fmt.Fprintln(w, line+" state="+rec.State+" live=false")
		_, _ = fmt.Fprintln(w, "callosum: request ID was already accepted; its owner exited before an outcome, so it is ownerless and incomplete; nothing was launched now")
	}
	return 1
}

// commandLines shows a scheduled command run for history RUN_ID. They hold
// no command and no output.
func commandLines(a runtime.CommandRecord) []string {
	state := a.Outcome
	if state == "" {
		state = "unfinished last_state=" + a.State
	}
	lines := []string{
		fmt.Sprintf("run %s kind=automation state=%s request_id=%q workspace=%q computer=%q user=%q started=%s live=%t",
			a.RunID, state, a.RequestID, a.Workspace, a.Computer, a.User, a.StartedAt.Format(time.RFC3339), a.Live),
		fmt.Sprintf("trigger at=%s deadline=%s start_within=%s timeout=%s",
			a.At.Format(time.RFC3339Nano), a.Deadline.Format(time.RFC3339Nano), a.Deadline.Sub(a.At), a.Timeout),
		"command fingerprint=sha256:" + a.Fingerprint,
		fmt.Sprintf("launch intent=%s stopping=%s", timeOrNone(a.IntentAt), timeOrNone(a.StoppingAt)),
	}
	if a.Outcome != "" {
		settled := fmt.Sprintf("settlement disposition=%s reason=%s launched=%t exit_code=", a.Disposition, orElse(a.Reason, "none"), a.Launched)
		if a.ExitCode != nil {
			settled += strconv.Itoa(*a.ExitCode)
		} else {
			settled += "unknown"
		}
		lines = append(lines, settled+" finished="+a.FinishedAt.Format(time.RFC3339))
	}
	outcome := a.Outcome
	switch r := a.Recovery; {
	case a.Outcome != "":
		lines = append(lines, "recovery none: settled by its owner")
	case r != nil:
		lines = append(lines, fmt.Sprintf("recovery disposition=%s launch=%s decided=%s", r.Disposition, r.Launch, r.DecidedAt.Format(time.RFC3339)))
		outcome = r.Disposition
	case a.Live:
		lines = append(lines, "recovery none: the owner is live")
		outcome = "unfinished: owned by a live process"
	default:
		lines = append(lines, "recovery none: not yet recorded; runtime recovery records it without relaunching the command")
		outcome = "ownerless incomplete"
	}
	return append(lines, "outcome "+outcome)
}

func timeOrNone(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.Format(time.RFC3339Nano)
}

// lockedWriter serialises status lines with the command's forwarded output.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
