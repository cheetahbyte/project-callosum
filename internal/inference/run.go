package inference

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	somaclient "github.com/cheetahbyte/soma/pkg/client"
	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/provider"
	"github.com/cheetahbyte/soma/pkg/soma"
)

// Run sends prompt as one inference request through Soma and reports progress
// to obs. See the package documentation for the contract.
func Run(ctx context.Context, cfg Config, prompt string, obs Observer) (Result, error) {
	if err := validate(ctx, cfg, prompt); err != nil {
		return Result{}, err
	}
	return runText(ctx, cfg, newID(), []soma.Message{userMessage(prompt)}, 0, obs)
}

// runText starts a run with the supplied ID and sends msgs as one request.
// When size exceeds MaxContextBytes the run fails with FailLimit before any
// request. Input must already be validated.
func runText(ctx context.Context, cfg Config, runID string, msgs []soma.Message, size int, obs Observer) (Result, error) {
	p, err := newProvider(cfg)
	if err != nil {
		return Result{}, err
	}

	r := &run{obs: obs}
	r.res.RunInfo = RunInfo{RunID: runID, RequestID: newID(), Initiator: InitiatorUser, Upstream: cfg.Upstream, Model: cfg.Model}
	r.emit(Event{Kind: EventStarted, Run: r.res.RunInfo})

	if size > MaxContextBytes {
		r.res.Upstream = UpstreamNotDispatched
		r.fail(FailLimit, 0, "the conversation context exceeds Callosum's context limit; start a new conversation")
		return r.res, nil
	}

	start := time.Now()
	r.start = start
	if ctx.Err() != nil {
		// Cancellation accepted before submission: nothing is sent.
		r.res.Upstream = UpstreamNotDispatched
		r.finishContext(ctx.Err())
		r.res.Elapsed = time.Since(start)
		return r.res, nil
	}
	r.setState(StateRequesting)

	stopWatch := context.AfterFunc(ctx, func() { r.setState(StateStopping) })
	msg, streamErr := r.stream(ctx, p, soma.Request{Model: cfg.Model, Messages: msgs})
	stopWatch()

	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.res.Elapsed = time.Since(start)
	r.complete(ctx, msg, streamErr)
	return r.res, nil
}

// newProvider builds the Soma client. The provider name stays fixed so that no
// configured name can turn the token into a "$ENV" lookup or a file read;
// validate rejects "$" tokens.
func newProvider(cfg Config) (soma.Provider, error) {
	p, err := provider.New(&config.Config{}, config.ProviderConfig{
		Name: "callosum", API: "soma", Upstream: cfg.Upstream, BaseURL: cfg.Endpoint, APIKey: cfg.Token,
	})
	if err != nil {
		return nil, &InputError{Field: "endpoint", Message: "the Soma endpoint must be an http(s) server URL without credentials, query or fragment"}
	}
	return p, nil
}

func userMessage(prompt string) soma.Message {
	return soma.Message{Role: soma.RoleUser, Blocks: []soma.Block{{Type: soma.BlockText, Text: prompt}}}
}

// stream sends one request, reporting drain waits as states and deltas as
// events.
func (r *run) stream(ctx context.Context, p soma.Provider, req soma.Request) (soma.Message, error) {
	sctx := somaclient.WithDrainWait(ctx, func(waiting bool) {
		if waiting {
			r.setState(StateWaiting)
		} else {
			r.setState(StateRequesting)
		}
	})
	return p.Stream(sctx, req, r.delta)
}

type run struct {
	obs   Observer
	start time.Time

	mu       sync.Mutex
	res      Result
	state    State
	streamed strings.Builder // text streamed for the current reply
	prior    string          // text of earlier completed replies
	closed   bool            // no more events
}

func (r *run) emit(e Event) {
	if r.obs != nil {
		r.obs(e)
	}
}

func (r *run) setState(s State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.state == s || r.state == StateStopping {
		return
	}
	// A drain handshake that ends after streaming began is not a new request.
	if s == StateRequesting && r.state == StateStreaming {
		return
	}
	r.state = s
	r.emit(Event{Kind: EventState, State: s})
}

func (r *run) delta(d soma.Delta) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.state == StateStopping {
		return
	}
	if r.state != StateStreaming {
		r.state = StateStreaming
		r.emit(Event{Kind: EventState, State: StateStreaming})
	}
	if d.Kind != soma.DeltaText || d.Text == "" {
		return
	}
	if r.res.TimeToFirstText == nil {
		ttft := time.Since(r.start)
		r.res.TimeToFirstText = &ttft
	}
	r.streamed.WriteString(d.Text)
	r.emit(Event{Kind: EventText, Text: d.Text})
}

// complete sets the terminal fields from the Soma reply. r.mu is held.
func (r *run) complete(ctx context.Context, msg soma.Message, err error) {
	streamed := r.streamed.String()
	r.res.Text = r.prior + streamed
	// After cancellation nothing new becomes visible, even if Soma's settled
	// reply holds more text than was shown.
	if final := msg.Text(); ctx.Err() == nil && final != "" && strings.HasPrefix(final, streamed) {
		r.res.Text, r.res.Unstreamed = r.prior+final, final[len(streamed):]
	}
	r.addUsage(msg.Usage)
	reply := msg.Role != ""
	if reply && msg.StopReason != soma.StopAborted {
		r.res.FinishReason = string(msg.StopReason)
	}

	var pe *soma.ProviderError
	switch {
	case ctx.Err() != nil:
		// Soma substitutes an empty reply when the abort was not settled.
		r.res.Upstream = UpstreamUnknown
		if msg.Usage != nil || len(msg.Blocks) > 0 {
			r.res.Upstream = UpstreamReported
		}
		r.finishContext(ctx.Err())
	case err == nil:
		r.res.Upstream = UpstreamReported
		switch msg.StopReason {
		case soma.StopEnd, "":
			r.res.Outcome = OutcomeCompleted
		case soma.StopLength:
			r.res.Outcome = OutcomeIncomplete
		case soma.StopToolCalls:
			r.fail(FailToolCall, 0, "the model requested a tool call, which this run does not support")
		default:
			r.fail(FailProvider, 0, "the provider ended the reply without a usable answer")
		}
	case errors.As(err, &pe):
		r.res.Upstream = upstreamOutcome(pe, reply)
		cat, msg := classify(pe)
		r.fail(cat, pe.Status, msg)
	default:
		r.res.Upstream = UpstreamUnknown
		r.fail(FailProvider, 0, "the request failed for an unexpected reason")
	}
	r.res.Partial = r.res.Text != "" && r.res.Outcome != OutcomeCompleted
}

// addUsage counts one reply's reported usage once.
func (r *run) addUsage(u *soma.Usage) {
	if u == nil {
		if r.res.Usage != nil {
			r.res.UsagePartial = true
		}
		return
	}
	if r.res.Usage == nil {
		r.res.UsagePartial = r.res.Requests > 1
		r.res.Usage = &Usage{}
	}
	r.res.Usage.Input += u.Input
	r.res.Usage.Output += u.Output
	r.res.Usage.CacheRead += u.CacheRead
	r.res.Usage.CacheWrite += u.CacheWrite
}

func (r *run) finishContext(err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		r.fail(FailTimeout, 0, "the request did not finish before its deadline")
		return
	}
	r.res.Outcome = OutcomeCancelled
	r.res.Partial = r.res.Text != ""
}

func (r *run) fail(cat FailureCategory, status int, msg string) {
	r.res.Outcome = OutcomeFailed
	r.res.Failure = &Failure{Category: cat, Status: status, Message: msg}
}

// upstreamOutcome says what a Soma error proves about upstream work. Broken
// streams, bare gateway errors and server errors do not prove non-dispatch.
func upstreamOutcome(pe *soma.ProviderError, reply bool) UpstreamOutcome {
	switch {
	case reply:
		return UpstreamReported
	case pe.Kind == soma.ErrNetwork || pe.Kind == soma.ErrServer || isGateway(pe):
		return UpstreamUnknown
	case pe.Kind == soma.ErrAuth || pe.Kind == soma.ErrDraining || isProtocolError(pe):
		return UpstreamNotDispatched // Soma refused before any upstream call
	}
	return UpstreamReported // a structured rejection answers the request
}

func isGateway(pe *soma.ProviderError) bool {
	return pe.Kind == soma.ErrOther && (pe.Status == 502 || pe.Status == 503 || pe.Status == 504) && strings.Contains(pe.Message, "gateway unavailable")
}

func isProtocolError(pe *soma.ProviderError) bool {
	return pe.Kind == soma.ErrOther && strings.Contains(pe.Message, "is incompatible with client protocol") ||
		pe.Status == http.StatusUpgradeRequired
}

// classify maps a Soma error to a safe category and message. The provider
// message itself is never returned.
func classify(pe *soma.ProviderError) (FailureCategory, string) {
	switch pe.Kind {
	case soma.ErrAuth:
		return FailAuth, "Soma rejected the credential; check the Soma token"
	case soma.ErrRateLimit:
		return FailRateLimit, "the upstream is rate limiting requests; try again later"
	case soma.ErrQuota:
		return FailQuota, "the upstream quota is exhausted; check the upstream plan or limits"
	case soma.ErrContextOverflow:
		return FailContextOverflow, "the prompt does not fit the model's context window; shorten it"
	case soma.ErrDraining:
		return FailUnavailable, "Soma is restarting and did not become ready in time; try again"
	case soma.ErrServer:
		return FailUnavailable, "Soma or the upstream reported a server error; the outcome of the request is unknown"
	case soma.ErrNetwork:
		return FailTransport, "the connection to Soma failed or the response stream broke; the outcome of the request is unknown"
	default:
		// ErrOther and unknown kinds are classified by status below.
	}
	switch {
	case isProtocolError(pe):
		return FailProtocol, "the endpoint did not answer as a compatible Soma server; check the Soma endpoint and versions"
	case isGateway(pe):
		return FailUnavailable, "a gateway in front of Soma is unavailable; the outcome of the request is unknown"
	case pe.Status == http.StatusNotFound:
		return FailNotFound, "Soma does not know the upstream or model; check the upstream and model names"
	case pe.Status == http.StatusUnauthorized || pe.Status == http.StatusForbidden:
		return FailAuth, "the request was not authorized; check the Soma token and upstream access"
	case pe.Status >= 400 && pe.Status < 500:
		return FailRejected, "the request was rejected; check the upstream and model names"
	}
	return FailProvider, "the provider reported an error"
}

func validate(ctx context.Context, cfg Config, prompt string) error {
	if strings.TrimSpace(prompt) == "" {
		return &InputError{Field: "prompt", Message: "the prompt is empty"}
	}
	if _, ok := ctx.Deadline(); !ok {
		return &InputError{Field: "deadline", Message: "the request needs a deadline"}
	}
	if cfg.Endpoint == "" {
		return &InputError{Field: "endpoint", Message: "no Soma endpoint is configured"}
	}
	if err := checkEndpoint(cfg.Endpoint); err != nil {
		return err
	}
	if cfg.Token == "" {
		return &InputError{Field: "token", Message: "no Soma token is configured"}
	}
	if strings.HasPrefix(cfg.Token, "$") || strings.IndexFunc(cfg.Token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return &InputError{Field: "token", Message: "the Soma token is malformed"}
	}
	if err := checkName("upstream", cfg.Upstream); err != nil {
		return err
	}
	return checkName("model", cfg.Model)
}

func checkName(field, v string) error {
	if strings.TrimSpace(v) == "" {
		return &InputError{Field: field, Message: "no Soma " + field + " is configured"}
	}
	if strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return &InputError{Field: field, Message: "the Soma " + field + " contains control characters"}
	}
	return nil
}

func checkEndpoint(raw string) error {
	bad := &InputError{Field: "endpoint", Message: "the Soma endpoint must be an https URL (http only for loopback) without credentials, query or fragment"}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return bad
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopback(u.Hostname()) {
			return nil
		}
		return &InputError{Field: "endpoint", Message: "the Soma endpoint must use https unless it is a loopback address"}
	}
	return bad
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
