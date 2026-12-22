package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const hostAssistantUsage = `Usage: callosum host assistant --credential-file FILE list
       callosum host assistant --credential-file - manage
       callosum host assistant --credential-file FILE skills
       callosum host assistant --credential-file FILE chat-show ID
       callosum host assistant --credential-file FILE chat [--request-id ID] [--upstream U] [--model M] [--effort E]
                               [--skill NAME] [--attach FILE]... ID "message"
       callosum host assistant --credential-file FILE project-turns ID RUN_ID
       callosum host assistant --credential-file FILE attachment ID RUN_ID INDEX
       callosum host assistant --credential-file FILE screenshots ID RUN_ID
       callosum host assistant --credential-file FILE screenshot ID RUN_ID OPERATION_ID
       callosum host assistant --credential-file FILE stop ID

Use the assistants of a paired personal host. FILE holds the enrollment as
JSON, with its address, and must be private; "-" reads it from stdin. It is
never printed. For manage, stdin combines credential and request in one
object; see manage --help. list and chat-show print the JSON of read assistants and
assistant chat-show, without the paths of attachments, which are on the host;
chat streams like assistant chat. skills prints the JSON of read skills
--user-only for the host's user; --skill NAME uses one of those for this
message, never a skill of this computer. project-turns prints the JSON of
read conversation for project work that the assistant's chat started; RUN_ID
is the run_id in that turn's project_work.

--attach FILE, up to ten times, uploads a copy of a local file with the
message. attachment writes the bytes of a file sent with turn RUN_ID to
stdout; INDEX is its position in that turn's attachments, from 0.
screenshots prints the JSON of read screenshots for a turn of the chat or of
project work it started; screenshot writes one of them to stdout as PNG.

The host owns the turn: Ctrl-C or a lost connection only stops following
it. Without a "run=ID outcome=..." line the outcome is unknown; read it with
chat-show, or send the same message with the same --request-id to follow
the turn again without starting another. stop cancels the assistant's
current turn, not project work it started.`

// maxCredential bounds an enrollment file.
const maxCredential = 64 << 10

// hostTransferTimeout bounds sending or receiving attachments.
const hostTransferTimeout = 10 * time.Minute

// hostAssistantCommand runs `callosum host assistant ...` against a paired
// host. It only translates the command line and renders what the host says.
func hostAssistantCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	usageError := func() int {
		_, _ = fmt.Fprintln(errOut, hostAssistantUsage)
		return 2
	}
	flags := flag.NewFlagSet("callosum host assistant", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	file := flags.String("credential-file", "", "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, hostAssistantUsage)
	}
	if err != nil || strings.TrimSpace(*file) == "" || flags.NArg() == 0 {
		return usageError()
	}
	sub := flags.Arg(0)
	if sub == "manage" {
		return hostManageCommand(flags.Args()[1:], *file, in, out, errOut)
	}
	arity, known := map[string]int{"list": 0, "skills": 0, "chat-show": 1, "project-turns": 2, "chat": 2, "stop": 1, "attachment": 3, "screenshots": 2, "screenshot": 3}[sub]
	if !known {
		return usageError()
	}
	turn := flag.NewFlagSet("callosum host assistant "+sub, flag.ContinueOnError)
	turn.SetOutput(io.Discard)
	req := wire.AssistantChatRequest{RequestID: rand.Text()}
	var paths attachFlags
	var skills skillFlags
	if sub == "chat" {
		turn.Var(&paths, "attach", "")
		turn.Var(&skills, "skill", "")
		turn.StringVar(&req.RequestID, "request-id", req.RequestID, "")
		turn.StringVar(&req.Upstream, "upstream", "", "")
		turn.StringVar(&req.Model, "model", "", "")
		turn.StringVar(&req.Effort, "effort", "", "")
	}
	err = turn.Parse(flags.Args()[1:])
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, hostAssistantUsage)
	}
	pos := turn.Args()
	bad := err != nil || len(pos) != arity || blank(pos) || len(skills) > 1
	turn.Visit(func(f *flag.Flag) { bad = bad || strings.TrimSpace(f.Value.String()) == "" })
	index := 0
	if sub == "attachment" && !bad {
		index, err = strconv.Atoi(pos[2])
		bad = err != nil || index < 0
	}
	if bad {
		return usageError()
	}
	files, err := attachment.Read(paths)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "callosum: %v; nothing was sent\n", err)
		return 1
	}

	c, err := pairedClient(*file, in)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer c.CloseIdleConnections()
	h := hostedAssistants{c: c, out: out, errOut: errOut}
	switch sub {
	case "list":
		return showHosted(h, c.Assistants)
	case "skills":
		return showHosted(h, c.Skills)
	case "project-turns":
		return showHosted(h, func(ctx context.Context) (runtime.ConversationView, error) {
			return c.AssistantProjectTurns(ctx, pos[0], pos[1])
		})
	case "chat-show":
		return showHosted(h, func(ctx context.Context) (runtime.ConversationView, error) { return c.AssistantChat(ctx, pos[0]) })
	case "screenshots":
		return showHosted(h, func(ctx context.Context) (desktop.EvidenceView, error) {
			return c.AssistantScreenshots(ctx, pos[0], pos[1])
		})
	case "screenshot":
		return h.screenshot(pos[0], pos[1], pos[2])
	case "stop":
		return h.stop(pos[0])
	case "attachment":
		return h.attachment(pos[0], pos[1], index)
	}
	req.Prompt, req.Skill = pos[1], skills.single()
	return h.chat(pos[0], req, files)
}

// pairedClient reads the enrollment in file, or on in for "-". Errors never
// quote its content.
func pairedClient(file string, in io.Reader) (*client.Client, error) {
	if file != "-" {
		f, err := os.Open(file) //nolint:gosec // G304: the user names their own credential file.
		if err != nil {
			return nil, errors.New("cannot open the credential file")
		}
		defer func() { _ = f.Close() }()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("the credential file must be a regular file")
		}
		if info.Mode().Perm()&0o077 != 0 {
			return nil, errors.New("the credential file is accessible to other users; restrict it with chmod 600")
		}
		in = f
	}
	data, err := io.ReadAll(io.LimitReader(in, maxCredential+1))
	var e remote.Enrollment
	if err != nil || len(data) > maxCredential || json.Unmarshal(data, &e) != nil {
		return nil, errors.New("the credential is not a readable enrollment")
	}
	if host, port, addrErr := net.SplitHostPort(e.Address); addrErr != nil || host == "" || port == "" {
		return nil, errors.New("the credential has no HOST:PORT address of its host")
	}
	c, err := client.NewRemote("https://"+e.Address, e)
	if err != nil {
		return nil, errors.New("the credential is incomplete; pair this device again")
	}
	return c, nil
}

type hostedAssistants struct {
	c           *client.Client
	out, errOut io.Writer
}

func showHosted[T any](h hostedAssistants, read func(context.Context) (T, error)) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	view, err := read(ctx)
	if err != nil {
		return h.failed(err)
	}
	return writeJSON(view, h.out, h.errOut)
}

func (h hostedAssistants) stop(assistant string) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	stopped, err := h.c.StopAssistantChat(ctx, assistant)
	if err != nil {
		return h.failed(err)
	}
	for _, s := range stopped {
		_, _ = fmt.Fprintf(h.errOut, "run=%s status=%s\n", s.RunID, s.Status)
	}
	if len(stopped) == 0 {
		_, _ = fmt.Fprintln(h.errOut, "callosum: no turn of that assistant is running")
	}
	return 0
}

// attachment writes a saved file to out once it arrived whole.
func (h hostedAssistants) attachment(assistant, runID string, index int) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostTransferTimeout)
	defer cancel()
	data, err := h.c.AssistantAttachment(ctx, assistant, runID, index)
	if err != nil {
		return h.failed(err)
	}
	if _, err = h.out.Write(data); err != nil {
		_, _ = fmt.Fprintln(h.errOut, "callosum: could not write the attachment")
		return 1
	}
	return 0
}

func (h hostedAssistants) chat(assistant string, req wire.AssistantChatRequest, files []attachment.Item) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	timeout := hostCallTimeout
	if len(files) > 0 {
		timeout = hostTransferTimeout
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	started, err := h.c.SendAssistantChat(sctx, assistant, req, files...)
	cancel()
	if err != nil {
		if refused := (*client.Error)(nil); errors.As(err, &refused) || errors.Is(err, client.ErrNoAttachments) || errors.Is(err, client.ErrNoSkills) {
			return h.failed(err)
		}
		_, _ = fmt.Fprintf(h.errOut, "callosum: the host did not confirm the message; it may have started: send it again with --request-id %s to follow it without starting another\n", req.RequestID)
		return 1
	}
	run := started.Run
	_, _ = fmt.Fprintf(h.errOut, "conversation=%s run=%s\n", run.ConversationID, run.RunID)
	return h.follow(ctx, run.RunID, req.RequestID)
}

// follow renders a turn to its end as `assistant chat` does. Ending it
// early leaves the turn to the host and reports no outcome.
func (h hostedAssistants) follow(ctx context.Context, runID, requestID string) int {
	var shown strings.Builder // the text written to out
	var writeErr error
	write := func(s string) {
		if s != "" && writeErr == nil {
			if _, writeErr = io.WriteString(h.out, s); writeErr == nil {
				shown.WriteString(s)
			}
		}
	}
	diverged := false
	view, err := h.c.Follow(ctx, runID, client.Latest(), func(f wire.Frame) error {
		if s := f.Snapshot; s != nil {
			// A snapshot replaces what was known; only its new text is shown.
			rest, ok := strings.CutPrefix(s.Text, shown.String())
			if diverged = !ok; ok {
				write(rest)
			}
			return writeErr
		}
		switch e := f.Event; e.Kind {
		case wire.EventText:
			if !diverged {
				write(e.Text)
			}
		case wire.EventProjectSession:
			h.projectSession(*e.ProjectSession)
		case wire.EventOutcome: // reported below, once
		default:
			eventLine(h.errOut, *e)
		}
		return writeErr
	})
	switch {
	case writeErr != nil:
		_, _ = fmt.Fprintf(h.errOut, "callosum: could not write response; turn %s continues on the host\n", runID)
		return 1
	case err == nil && view.Result != nil:
		if diverged {
			_, _ = fmt.Fprintln(h.errOut, "callosum: the saved reply differs from the text shown; read it with chat-show")
		}
		report(h.errOut, hostedResult(runID, view.Result))
		return outcomeStatus(view.Result.Outcome)
	case ctx.Err() != nil:
		// Not 130, which says that the turn was cancelled.
		_, _ = fmt.Fprintf(h.errOut, "callosum: stopped following turn %s; it continues on the host\n", runID)
		return 1
	}
	if refused := (*client.Error)(nil); errors.As(err, &refused) {
		return h.failed(err)
	}
	_, _ = fmt.Fprintf(h.errOut, "callosum: lost the host while following turn %s; its outcome is unknown here: read it with chat-show, or follow it again with --request-id %s\n", runID, requestID)
	return 1
}

func (h hostedAssistants) projectSession(s wire.ProjectSession) {
	e := runtime.Event{
		Kind: runtime.EventProjectSessionStarted, RunID: s.SourceRunID, Project: s.Project,
		Accepted: &runtime.Accepted{ConversationID: s.ConversationID, RunID: s.RunID},
	}
	if s.Outcome != "" {
		e.Kind, e.SessionOutcome = runtime.EventProjectSessionEnded, inference.Outcome(s.Outcome)
	}
	notice(h.errOut, e)
}

// hostedResult is r as the local commands report it. A turn read from the
// work history keeps only its outcome and elapsed time.
func hostedResult(runID string, r *wire.Result) inference.Result {
	res := inference.Result{
		RunInfo: inference.RunInfo{RunID: runID}, Outcome: inference.Outcome(r.Outcome), Partial: r.Partial,
		FinishReason: r.FinishReason, Upstream: inference.UpstreamOutcome(r.UpstreamOutcome),
		Elapsed: time.Duration(r.ElapsedMS) * time.Millisecond, CommentaryEnds: r.CommentaryEnds,
		UsagePartial: r.UsagePartial, Requests: r.Requests, ToolCalls: r.ToolCalls,
	}
	if res.Upstream == "" {
		res.Upstream = inference.UpstreamUnknown
	}
	if u := r.Usage; u != nil {
		res.Usage = &inference.Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	if f := r.Failure; f != nil {
		res.Failure = &inference.Failure{Category: inference.FailureCategory(f.Category), Status: f.Status, Message: f.Message}
	}
	return res
}

// failed words a request the host refused or never answered.
func (h hostedAssistants) failed(err error) int {
	var refused *client.Error
	msg := "cannot reach the host; check that it is running and that this device can connect to it"
	switch {
	case errors.Is(err, remote.ErrPinMismatch):
		msg = "the host's certificate is not the one this device was paired with; nothing was sent"
	case client.IsCode(err, wire.CodeUnauthenticated), client.IsCode(err, wire.CodeRevoked):
		msg = "the host no longer accepts this device; pair it again"
	case errors.Is(err, client.ErrNoSkills):
		msg = "the host's Callosum is too old for skills in a message; update it; nothing was sent"
	case errors.Is(err, client.ErrNoAttachments):
		msg = "the host's Callosum is too old for attachments; update it; nothing was sent"
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound && refused.Message == "no such endpoint":
		msg = "the host's Callosum is too old for this; update it"
	case errors.As(err, &refused):
		msg = refused.Message
	}
	_, _ = fmt.Fprintln(h.errOut, "callosum:", msg)
	return 1
}
