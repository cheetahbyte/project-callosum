package inference

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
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
	if err := validate(cfg, prompt); err != nil {
		return Result{}, err
	}
	return runText(ctx, cfg, runInput{runID: newID(), msgs: []soma.Message{userMessage(prompt)}}, obs)
}

// runText starts a run with the supplied ID and sends s.msgs as one
// request, recording it through s.rec when that is not nil. When the
// context exceeds s.limit the run fails with FailLimit before any request.
// With s.inbox it delivers pending steering and results in each request
// and, when they keep a final reply from completing, sends another request.
// Input must already be validated.
func runText(ctx context.Context, cfg Config, s runInput, obs Observer) (Result, error) {
	p, err := newProvider(cfg)
	if err != nil {
		return Result{}, err
	}
	rec := s.rec

	// Text runs ignore Config.Budget.
	r := &run{obs: obs, watch: newWatcher(cfg)}
	r.res.RunInfo = RunInfo{RunID: s.runID, RequestID: newID(), Initiator: InitiatorUser, Upstream: cfg.Upstream, Model: cfg.Model}
	r.emit(Event{Kind: EventStarted, Run: r.res.RunInfo})

	if r.overLimit(s) {
		return r.res, nil
	}

	r.start = time.Now()
	if r.notSubmitted(ctx) {
		return r.res, nil
	}
	messages, reqID := s.msgs, r.res.RequestID
	for n := 1; ; n++ {
		var d delivery
		var ok bool
		if messages, d, ok = r.takeInbox(ctx, s.inbox, messages); !ok {
			return r.stopped(ctx), nil
		}
		if (n > 1 && !r.admit(ctx)) || !r.openRequest(ctx, rec, reqID, n, d) {
			return r.stopped(ctx), nil
		}
		r.mu.Lock()
		if n > 1 {
			r.res.Requests = n
			r.emit(Event{Kind: EventRequest, Request: RequestInfo{RequestID: reqID, Number: n}})
		}
		r.delivered(reqID, d)
		r.mu.Unlock()
		r.setState(StateRequesting)

		stopWatch := context.AfterFunc(ctx, func() { r.setState(StateStopping) })
		msg, streamErr := r.stream(ctx, p, soma.Request{Model: cfg.Model, System: s.system, Messages: messages, Thinking: cfg.Effort, LoadBlob: loadBlob})
		stopWatch()
		stored := r.closeRequest(ctx, rec, settledRequest(ctx, reqID, msg, streamErr, toolset{}))
		if stored && completing(ctx, msg, streamErr) {
			switch r.finalReply(ctx, s, msg, n) {
			case finalEnded:
				return r.end(), nil
			case finalStopped:
				return r.stopped(ctx), nil
			case finalContinue:
				messages, reqID = append(messages, msg), newID()
				continue
			case finalComplete:
			}
		}

		r.mu.Lock()
		r.complete(ctx, msg, streamErr)
		r.applyStoreFailure()
		return r.end(), nil
	}
}

// notSubmitted ends a run whose cancellation was accepted before its first
// submission: nothing is sent.
func (r *run) notSubmitted(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	r.res.Upstream = UpstreamNotDispatched
	r.finishContext(ctx.Err())
	r.res.Elapsed = time.Since(r.start)
	return true
}

// newProvider builds the Soma client. The provider name stays fixed so that no
// configured name can turn the token into a "$ENV" lookup or a file read;
// validate rejects "$" tokens.
func newProvider(cfg Config) (soma.Provider, error) {
	entry := config.ProviderConfig{Name: "callosum", API: "soma", Upstream: cfg.Upstream, BaseURL: cfg.Endpoint, APIKey: cfg.Token}
	var p soma.Provider
	var err error
	switch {
	case cfg.Identity != nil && cfg.Identity.RequestSigning:
		p, err = somaclient.NewSigned(&config.Config{}, entry, cfg.Identity.Signer, cfg.Identity.Roots)
	case cfg.Identity != nil:
		var cert tls.Certificate
		if cert, err = cfg.Identity.certificate(); err == nil {
			p, err = somaclient.NewTLS(&config.Config{}, entry, cert, cfg.Identity.Roots)
		}
	default:
		p, err = provider.New(&config.Config{}, entry)
	}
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
	parallelWorkspaceReads bool
	obs                    Observer
	start                  time.Time
	budget                 Budget // effective limits, resolved once per run
	watch                  *watcher
	shots                  screenshots // used only by the goroutine running the run
	codeValues             map[string]string

	mu       sync.Mutex
	res      Result
	state    State
	streamed strings.Builder // text streamed for the current reply
	prior    string          // text of earlier completed replies
	closed   bool            // no more events
	// storeFailure is the safe message of the first work-history failure;
	// once set, the run ends failed with FailStore.
	storeFailure string
	// limited is set when a shared limit of the delegation tree refused a
	// request; the run ends failed with FailLimit.
	limited bool
	// overflow is the safe message set when the next request would exceed
	// the context limit even after masking; the run ends failed with
	// FailLimit before that request is recorded or sent.
	overflow string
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
	end := requestEnd(ctx, "", msg, err)
	if end.FinishReason != "" {
		r.res.FinishReason = end.FinishReason
	}
	r.res.Upstream = end.Upstream

	var pe *soma.ProviderError
	switch {
	case ctx.Err() != nil:
		r.finishContext(ctx.Err())
	case err == nil:
		switch msg.StopReason {
		case soma.StopEnd, "":
			r.res.Outcome = OutcomeCompleted
			r.res.FinalReply = msg.Text()
		case soma.StopLength:
			r.res.Outcome = OutcomeIncomplete
		case soma.StopToolCalls:
			r.fail(FailToolCall, 0, "the model requested a tool call, which this run does not support")
		default:
			r.fail(FailProvider, 0, "the provider ended the reply without a usable answer")
		}
	case errors.As(err, &pe):
		cat, msg := classify(pe)
		r.fail(cat, pe.Status, msg)
	default:
		r.fail(FailProvider, 0, "the request failed for an unexpected reason")
	}
	r.res.Partial = r.res.Text != "" && r.res.Outcome != OutcomeCompleted
}

// addUsage counts one reply's reported usage once.
func (r *run) addUsage(u *soma.Usage) {
	// Text-only runs count their requests only from the second one.
	defer func() { r.totals(max(r.res.Requests, 1)) }()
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
		return FailAuth, credentialRejected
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

func validate(cfg Config, prompt string) error {
	if strings.TrimSpace(prompt) == "" {
		return &InputError{Field: "prompt", Message: "the prompt is empty"}
	}
	return ValidateTarget(cfg)
}

// ValidateTarget checks the Soma target and effort locally. It does not
// contact Soma or check whether the model supports the requested effort.
func ValidateTarget(cfg Config) error {
	if err := ValidateConnection(cfg); err != nil {
		return err
	}
	if err := checkName("upstream", cfg.Upstream); err != nil {
		return err
	}
	if err := checkName("model", cfg.Model); err != nil {
		return err
	}
	if cfg.Effort != "" && !slices.Contains(Efforts, cfg.Effort) {
		return &InputError{Field: "effort", Message: "the reasoning effort must be one of " + strings.Join(Efforts, ", ")}
	}
	return nil
}

// ValidateConnection checks the Soma endpoint and token locally.
func ValidateConnection(cfg Config) error {
	if cfg.Endpoint == "" {
		return &InputError{Field: "endpoint", Message: "no Soma endpoint is configured"}
	}
	if cfg.Identity != nil {
		if cfg.Token != "" {
			return &InputError{Field: "token", Message: "a Soma token cannot be combined with a registered key"}
		}
		if cfg.Identity.Signer == nil {
			return &InputError{Field: "token", Message: "the registered Soma key is unavailable"}
		}
		if cfg.Identity.RequestSigning {
			return CheckRequestSigningEndpoint(cfg.Endpoint)
		}
		return checkIdentityEndpoint(cfg.Endpoint)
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
	return nil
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

// newID returns 128 random bits in hex, for run, request and operation IDs.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
