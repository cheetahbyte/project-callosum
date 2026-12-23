package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// bridgeVersion is the version of the bridge's request and every line it
// writes.
const bridgeVersion = 1

// maxBridgeRequest bounds the request read from stdin.
const maxBridgeRequest = 1 << 20

// Bridge error codes beyond the host's wire.ErrorCode values.
const (
	// codeUnavailable: no host serves this directory; nothing was sent.
	codeUnavailable wire.ErrorCode = "unavailable"
	// codeUncertain: a start or steer may or may not have reached the
	// host; resend the same request with the same request ID.
	codeUncertain wire.ErrorCode = "uncertain"
	// codeDisconnected: the host stopped answering while observing;
	// observe again after the cursor of the last frame received.
	codeDisconnected wire.ErrorCode = "disconnected"
)

// bridgeRequest is the one JSON object a bridge reads from stdin. Which
// fields an operation takes is checked by validate.
type bridgeRequest struct {
	Version        int         `json:"version"`
	Op             string      `json:"op"`
	RequestID      string      `json:"request_id,omitempty"`
	Prompt         string      `json:"prompt,omitempty"`
	Upstream       string      `json:"upstream,omitempty"`
	Model          string      `json:"model,omitempty"`
	Effort         string      `json:"effort,omitempty"`
	Skill          bridgeSkill `json:"skill,omitempty"`
	Name           string      `json:"name,omitempty"`
	Worktree       bool        `json:"worktree,omitempty"`
	Revision       string      `json:"revision,omitempty"`
	Branch         string      `json:"branch,omitempty"`
	Machine        string      `json:"machine,omitempty"`
	Attachments    []string    `json:"attachments,omitempty"`
	ConversationID string      `json:"conversation_id,omitempty"`
	RunID          string      `json:"run_id,omitempty"`
	After          *uint64     `json:"after,omitempty"`
	Message        string      `json:"message,omitempty"`
}

// An omitted skill is different from an invalid explicit selection.
type bridgeSkill string

func (s *bridgeSkill) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil || name == "" {
		return errors.New("skill must be a non-empty string")
	}
	*s = bridgeSkill(name)
	return nil
}

// Output lines. Each carries the version and the field of its operation.
type (
	bridgeModels struct {
		Version int                  `json:"version"`
		Catalog runtime.ModelCatalog `json:"catalog"`
	}
	bridgeUsage struct {
		Version int                   `json:"version"`
		Usage   runtime.ProviderUsage `json:"usage"`
	}
	bridgeHost struct {
		Version int           `json:"version"`
		Host    wire.HostInfo `json:"host"`
	}
	bridgeRuns struct {
		Version int             `json:"version"`
		Runs    []wire.Snapshot `json:"runs"`
	}
	bridgeStarted struct {
		Version   int           `json:"version"`
		Run       wire.Snapshot `json:"run"`
		Duplicate bool          `json:"duplicate"`
	}
	bridgeRun struct {
		Version int           `json:"version"`
		Run     wire.Snapshot `json:"run"`
	}
	bridgeSteered struct {
		Version    int    `json:"version"`
		SteeringID string `json:"steering_id"`
	}
	bridgeFrame struct {
		Version int        `json:"version"`
		Frame   wire.Frame `json:"frame"`
	}
	bridgeError struct {
		Version int        `json:"version"`
		Error   wire.Error `json:"error"`
	}
)

// hostBridge runs `callosum host bridge`: one operation against the host
// serving this directory, for a client such as the desktop app. It reads
// one request from in and writes NDJSON lines to out; stderr is not part
// of its contract. It exits 0 when the operation succeeded and 1 after
// writing one error line. It never starts a host, and ending it, at any
// point, never cancels a run: only the cancel operation does.
func hostBridge(args []string, in io.Reader, out io.Writer) int {
	b := bridgeOut{enc: json.NewEncoder(out)}
	if len(args) > 0 {
		return b.fail(wire.CodeInvalidRequest, "host bridge takes no arguments; send one JSON request on stdin")
	}
	req, msg := readBridgeRequest(in)
	if msg != "" {
		return b.fail(wire.CodeInvalidRequest, msg)
	}
	rt, workspace, resolved := bridgeWorkspace(req.ConversationID)
	if !resolved {
		return b.fail(wire.CodeInternal, "cannot resolve the conversation's local host; nothing was sent")
	}
	path, err := socketPath(rt, "")
	if err != nil {
		if req.Op == "usage" {
			return b.fail(wire.CodeInvalidRequest, "cannot resolve the local host socket")
		}
		return b.fail(wire.CodeInvalidRequest, err.Error())
	}
	c := client.New(path)
	ctx := context.Background()
	if req.Op == "observe" {
		return b.observe(ctx, c, req)
	}
	cctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	defer cancel()
	switch req.Op {
	case "models":
		catalog, err := c.Models(cctx)
		if err != nil {
			return b.refused(err, false)
		}
		return b.write(bridgeModels{Version: bridgeVersion, Catalog: catalog})
	case "usage":
		defer c.CloseIdleConnections()
		usage, err := c.Usage(cctx)
		if err != nil {
			return b.refused(err, false)
		}
		return b.write(bridgeUsage{Version: bridgeVersion, Usage: usage})
	case "status":
		info, err := c.Host(cctx)
		if err != nil {
			return b.refused(err, false)
		}
		return b.write(bridgeHost{Version: bridgeVersion, Host: info})
	case "list":
		runs, err := c.List(cctx)
		if err != nil {
			return b.refused(err, false)
		}
		return b.write(bridgeRuns{Version: bridgeVersion, Runs: runs})
	case "start":
		if err := prepareDesktopRuntime(cctx, c, workspace); err != nil {
			return b.fail(codeUnavailable, "The local runtime could not start. Nothing was sent.")
		}
		// The host checks the asserted owner workspace before starting.
		started, err := c.Start(cctx, wire.StartRequest{
			RequestID: req.RequestID, Prompt: req.Prompt, ConversationID: req.ConversationID, Workspace: workspace,
			Upstream: req.Upstream, Model: req.Model, Effort: req.Effort, Skill: string(req.Skill), Attachments: req.Attachments,
			Name: req.Name, Worktree: req.Worktree, Revision: req.Revision, Branch: req.Branch, Machine: req.Machine,
		})
		if err != nil {
			return b.refused(err, true)
		}
		return b.write(bridgeStarted{Version: bridgeVersion, Run: started.Run, Duplicate: started.Duplicate})
	case "cancel":
		snap, err := c.Cancel(cctx, req.RunID)
		if err != nil {
			return b.refused(err, true)
		}
		return b.write(bridgeRun{Version: bridgeVersion, Run: snap})
	default: // steer; validate admits no other operation
		steered, err := c.Steer(cctx, req.RunID, wire.SteerRequest{RequestID: req.RequestID, Message: req.Message})
		if err != nil {
			return b.refused(err, true)
		}
		return b.write(bridgeSteered{Version: bridgeVersion, SteeringID: steered.SteeringID})
	}
}

// bridgeWorkspace resolves the socket owner when the caller is in a placed checkout.
func bridgeWorkspace(conversation string) (*runtime.Runtime, string, bool) {
	rt := hostRuntime()
	workspace, _ := os.Getwd()
	if conversation != "" {
		call, stop := context.WithTimeout(context.Background(), hostCallTimeout)
		origin, err := rt.PlacedConversationOrigin(call, conversation)
		stop()
		if err != nil && !errors.Is(err, runtime.ErrConversationNotFound) {
			return nil, "", false
		}
		if origin != "" {
			workspace = origin
			rt = runtimeIn(dataDir(), origin)
		}
	}
	return rt, workspace, true
}

// readBridgeRequest reads and validates the one request on in. msg is a
// safe reason when it is invalid; it never quotes the request.
func readBridgeRequest(in io.Reader) (req bridgeRequest, msg string) {
	data, err := io.ReadAll(io.LimitReader(in, maxBridgeRequest+1))
	switch {
	case err != nil:
		return req, "cannot read the request from stdin"
	case len(data) > maxBridgeRequest:
		return req, "the request is over 1 MiB"
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, "stdin must hold one JSON request object with known fields"
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return req, "stdin has data after the request"
	}
	return req, req.validate()
}

// validate checks the version, the operation and that exactly its fields
// are set.
func (r bridgeRequest) validate() string {
	if r.Version != bridgeVersion {
		return "version must be 1"
	}
	type fields struct{ requestID, prompt, conversation, modelSelection, skill, attachments, runID, after, message bool }
	allowed := map[string]fields{
		"status":  {},
		"models":  {},
		"usage":   {},
		"list":    {},
		"start":   {requestID: true, prompt: true, conversation: true, modelSelection: true, skill: true, attachments: true},
		"observe": {conversation: true, runID: true, after: true},
		"cancel":  {conversation: true, runID: true},
		"steer":   {conversation: true, runID: true, requestID: true, message: true},
	}
	f, ok := allowed[r.Op]
	switch {
	case !ok:
		return "op must be status, list, models, usage, start, observe, cancel or steer"
	case !f.requestID && r.RequestID != "", !f.prompt && r.Prompt != "", !f.conversation && r.ConversationID != "",
		!f.modelSelection && (r.Upstream != "" || r.Model != "" || r.Effort != ""),
		!f.skill && r.Skill != "", !f.attachments && len(r.Attachments) > 0, !f.runID && r.RunID != "", !f.after && r.After != nil, !f.message && r.Message != "":
		return "the request sets a field op " + r.Op + " does not take"
	case f.requestID && !bridgeRequestID(r.RequestID):
		return "request_id is required: at most 128 bytes of printable ASCII without spaces"
	case f.prompt && strings.TrimSpace(r.Prompt) == "":
		return "prompt is required"
	case f.runID && strings.TrimSpace(r.RunID) == "":
		return "run_id is required"
	case f.message && strings.TrimSpace(r.Message) == "":
		return "message is required"
	}
	return ""
}

// bridgeRequestID applies the host's rule for request IDs: 1 to 128 bytes
// of printable ASCII without spaces.
func bridgeRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := range len(id) {
		if id[i] <= ' ' || id[i] > '~' {
			return false
		}
	}
	return true
}

// observe writes the run's frames until the run's end is reported,
// reconnecting through short host outages. The first frame is a snapshot
// unless after names a cursor whose events the host still retains.
func (b bridgeOut) observe(ctx context.Context, c *client.Client, req bridgeRequest) int {
	// A host that is not there at all is reported at once; one that goes
	// away while observing is waited for, briefly.
	pctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	_, err := c.Host(pctx)
	cancel()
	if err != nil {
		return b.refused(err, false)
	}
	from := client.Latest()
	if req.After != nil {
		from = client.After(*req.After)
	}
	_, err = c.Follow(ctx, req.RunID, from, func(f wire.Frame) error {
		return b.enc.Encode(bridgeFrame{Version: bridgeVersion, Frame: f})
	})
	var refused *client.Error
	switch {
	case err == nil:
		return 0
	case errors.As(err, &refused):
		return b.refused(err, false)
	case errors.Is(err, client.ErrDisconnected), errors.Is(err, client.ErrUnavailable):
		return b.fail(codeDisconnected, "lost the host while observing the run; it continues if the host still serves it; observe again after the last cursor received")
	case errors.Is(err, client.ErrProtocol):
		return b.fail(wire.CodeInternal, "cannot read the host's events stream")
	}
	return 1 // stdout is gone: the client left, and the run continues
}

// bridgeOut writes the bridge's lines.
type bridgeOut struct{ enc *json.Encoder }

func (b bridgeOut) write(v any) int {
	if b.enc.Encode(v) != nil {
		return 1
	}
	return 0
}

// fail writes the error line and returns the exit status.
func (b bridgeOut) fail(code wire.ErrorCode, msg string) int {
	_ = b.enc.Encode(bridgeError{Version: bridgeVersion, Error: wire.Error{Code: code, Message: msg}}) // stdout is gone: nothing else to report
	return 1
}

// refused reports an error from the host. sends marks an operation that
// changes the host, whose outcome is uncertain after a broken exchange.
func (b bridgeOut) refused(err error, sends bool) int {
	var e *client.Error
	switch {
	case errors.Is(err, client.ErrUnavailable):
		return b.fail(codeUnavailable, "no host is serving this directory; start one here with: callosum host serve; nothing was sent")
	case errors.As(err, &e) && e.Code != "":
		return b.fail(e.Code, e.Message)
	case errors.As(err, &e):
		return b.fail(wire.CodeInternal, "the host gave an unexpected response")
	case sends:
		return b.fail(codeUncertain, "the request's outcome is unknown; resending it with the same request ID reports what the host did and repeats nothing")
	}
	return b.fail(codeDisconnected, "lost the host before it answered; retry")
}
