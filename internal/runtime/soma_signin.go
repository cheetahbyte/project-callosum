package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// somaRequestTimeout bounds each request of a sign-in.
const somaRequestTimeout = 15 * time.Second

// SomaState says whether the runtime can use Soma.
type SomaState string

// States of SomaStatus.
const (
	SomaMissing     SomaState = "missing"     // no endpoint or token
	SomaReady       SomaState = "ready"       // Soma accepted the token just now
	SomaRejected    SomaState = "rejected"    // Soma does not accept the token: connect again
	SomaUnavailable SomaState = "unavailable" // not known: see Message
	SomaUnchecked   SomaState = "unchecked"   // not asked while a sign-in is open
)

// Values of SomaStatus.Source.
const (
	SomaSourceNone       = "none"
	SomaSourceConnection = "connection" // a sign-in this runtime keeps
	SomaSourceManual     = "manual"     // the environment or settings files
)

// SomaSignInState is the progress of a sign-in.
type SomaSignInState string

// States of SomaSignIn. All but the first two are final.
const (
	SignInStarting  SomaSignInState = "starting"
	SignInPending   SomaSignInState = "pending" // waits for approval in Soma
	SignInConnected SomaSignInState = "connected"
	SignInDenied    SomaSignInState = "denied"
	SignInExpired   SomaSignInState = "expired"
	SignInCancelled SomaSignInState = "cancelled"
	SignInFailed    SomaSignInState = "failed"
)

// SomaSignIn is the latest sign-in since the runtime's owner started. It
// holds no credential: the code is worthless without the approver's account.
type SomaSignIn struct {
	ID       string          `json:"id"`
	State    SomaSignInState `json:"state"`
	Endpoint string          `json:"endpoint"`
	// UserCode, VerificationURL and ExpiresAt are set while pending.
	UserCode        string     `json:"user_code,omitempty"`
	VerificationURL string     `json:"verification_url,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Message         string     `json:"message,omitempty"`
}

func (s SomaSignIn) open() bool { return s.State == SignInStarting || s.State == SignInPending }

// SomaStatus is the runtime's Soma configuration, never with its token.
type SomaStatus struct {
	Version  int       `json:"version"`
	Source   string    `json:"source"`
	State    SomaState `json:"state"`
	Endpoint string    `json:"endpoint,omitempty"`
	User     string    `json:"user,omitempty"`
	// Upstream and Model are the defaults of new work, or "".
	Upstream string      `json:"upstream,omitempty"`
	Model    string      `json:"model,omitempty"`
	Message  string      `json:"message,omitempty"`
	SignIn   *SomaSignIn `json:"sign_in,omitempty"`
}

// SomaConnector signs a runtime in to Soma. Its owner, such as a host, keeps
// it open for as long as it serves: a sign-in goes on without the client that
// began it, and ends with Close.
type SomaConnector struct {
	rt   *Runtime
	base context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu     sync.Mutex // also orders writes of the saved connection
	closed bool
	flow   *signInFlow
}

type signInFlow struct {
	view   SomaSignIn
	owner  string
	cancel context.CancelFunc
	ready  chan struct{} // closed once the flow left SignInStarting
}

// OpenSomaConnector returns the connector of this runtime's data directory.
func (rt *Runtime) OpenSomaConnector() *SomaConnector {
	base, stop := context.WithCancel(context.Background())
	return &SomaConnector{rt: rt, base: base, stop: stop}
}

// Close ends an open sign-in without saving it and waits for it.
func (c *SomaConnector) Close() {
	c.mu.Lock()
	c.closed = true
	c.settle(c.flow, SignInFailed, "the host stopped")
	c.mu.Unlock()
	c.stop()
	c.wg.Wait()
}

// SignIn begins a sign-in at endpoint, or at the endpoint in use when it is
// blank, and cancels an open one. owner names who asked, for CancelOwned.
// ready is closed when Status has the code to show, or why there is none.
// The connection in use stays until the new one is approved.
func (c *SomaConnector) SignIn(endpoint, owner string) (ready <-chan struct{}, err error) {
	endpoint = strings.TrimSpace(endpoint)
	// Settings that cannot be read must not prevent a new connection.
	if eff, settingsErr := c.rt.loadSettings(inference.Config{}); settingsErr == nil {
		// Saved conversations are bound to the endpoint as it is spelled.
		if endpoint == "" || strings.TrimRight(endpoint, "/") == strings.TrimRight(eff.Endpoint.Value, "/") {
			endpoint = eff.Endpoint.Value
		}
	}
	if endpoint == "" {
		return nil, &inference.InputError{Field: "endpoint", Message: "enter the address of your Soma server"}
	}
	if err := inference.CheckEndpoint(endpoint); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &inference.InputError{Field: "soma", Message: "the host is stopping"}
	}
	c.settle(c.flow, SignInCancelled, "")
	ctx, cancel := context.WithCancel(c.base)
	f := &signInFlow{
		view:  SomaSignIn{ID: rand.Text(), State: SignInStarting, Endpoint: endpoint},
		owner: owner, cancel: cancel, ready: make(chan struct{}),
	}
	c.flow = f
	c.wg.Go(func() { c.run(ctx, f, endpoint) })
	return f.ready, nil
}

// Cancel ends the sign-in id if it is still open. Once it returns, that
// sign-in saves nothing. Repeating it, or naming an ended one, does nothing.
func (c *SomaConnector) Cancel(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flow != nil && c.flow.view.ID == id {
		c.settle(c.flow, SignInCancelled, "")
	}
}

// CancelOwned ends an open sign-in that owner began.
func (c *SomaConnector) CancelOwned(owner string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flow != nil && c.flow.owner == owner {
		c.settle(c.flow, SignInCancelled, "")
	}
}

// settle ends f unless it already ended. c.mu is held.
func (c *SomaConnector) settle(f *signInFlow, state SomaSignInState, message string) {
	if f == nil || !f.view.open() {
		return
	}
	if f.view.State == SignInStarting {
		close(f.ready)
	}
	f.view = SomaSignIn{ID: f.view.ID, State: state, Endpoint: f.view.Endpoint, Message: message}
	f.cancel()
}

func (c *SomaConnector) end(f *signInFlow, state SomaSignInState, message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settle(f, state, message)
}

func (c *SomaConnector) run(ctx context.Context, f *signInFlow, endpoint string) {
	defer f.cancel()
	rctx, cancel := context.WithTimeout(ctx, somaRequestTimeout)
	d, err := inference.StartDeviceSignIn(rctx, endpoint, signInLabel())
	cancel()
	if err != nil {
		c.end(f, SignInFailed, err.Error())
		return
	}
	expires := time.Now().Add(d.Lifetime)
	ctx, cancel = context.WithDeadline(ctx, expires)
	defer cancel()
	shown := expires.UTC() // clients read UTC timestamps
	c.mu.Lock()
	if !f.view.open() {
		c.mu.Unlock()
		return
	}
	f.view.State, f.view.UserCode, f.view.VerificationURL, f.view.ExpiresAt = SignInPending, d.UserCode, d.VerificationURL, &shown
	close(f.ready)
	c.mu.Unlock()

	token, err := c.await(ctx, d)
	switch {
	case err == nil:
		c.connect(f, d, token)
	case errors.Is(err, inference.ErrSignInExpired), errors.Is(err, context.DeadlineExceeded):
		c.end(f, SignInExpired, "the code expired before it was approved")
	case errors.Is(err, inference.ErrSignInDenied):
		c.end(f, SignInDenied, "the sign-in was denied in Soma")
	default:
		c.end(f, SignInFailed, "Soma did not complete the sign-in; start again")
	}
}

// await polls until Soma decides or ctx ends.
func (c *SomaConnector) await(ctx context.Context, d inference.DeviceSignIn) (inference.DeviceToken, error) {
	sleep := c.rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	for interval := d.Interval; ; {
		sleep(ctx, interval)
		if err := ctx.Err(); err != nil {
			return inference.DeviceToken{}, err
		}
		// A cancelled sign-in still hears the answer to a request it sent:
		// it may carry a token that has to be discarded.
		pctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
		token, err := d.Poll(pctx)
		cancel()
		switch {
		case errors.Is(err, inference.ErrSignInSlowDown):
			interval += 5 * time.Second
		case errors.Is(err, inference.ErrSignInPending), errors.Is(err, inference.ErrSignInUnavailable):
		default:
			return token, err
		}
	}
}

// connect saves the token of an approved sign-in, unless it was cancelled.
func (c *SomaConnector) connect(f *signInFlow, d inference.DeviceSignIn, token inference.DeviceToken) {
	c.mu.Lock()
	saved := false
	if f.view.open() {
		next := somaConnection{Endpoint: f.view.Endpoint, Token: token.Token, User: token.User}
		// A target belongs to its endpoint. A damaged connection has none.
		if old, err := readSomaConnection(c.rt.opt.DataDir); err == nil && old != nil && old.Endpoint == next.Endpoint {
			next.Upstream, next.Model = old.Upstream, old.Model
		}
		if err := writeSomaConnection(c.rt.opt.DataDir, next); err != nil {
			c.settle(f, SignInFailed, "Soma approved the sign-in, but the host could not save it; check its data directory and start again")
		} else {
			saved = true
			c.settle(f, SignInConnected, "")
		}
	}
	c.mu.Unlock()
	if !saved {
		ctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
		defer cancel()
		d.Discard(ctx, token)
	}
}

// Status reports the Soma configuration in effect. It asks Soma whether the
// token is still accepted, except while a sign-in is open.
func (c *SomaConnector) Status(ctx context.Context) SomaStatus {
	out := SomaStatus{Version: 1, Source: SomaSourceNone, State: SomaMissing}
	c.mu.Lock()
	if c.flow != nil {
		view := c.flow.view
		out.SignIn = &view
	}
	c.mu.Unlock()
	eff, err := c.rt.loadSettings(inference.Config{})
	if err != nil {
		out.State, out.Message = SomaUnavailable, err.Error()
		return out
	}
	out.Endpoint, _ = eff.ShownEndpoint()
	out.Upstream, out.Model = eff.Upstream.Value, eff.Model.Value
	if eff.Endpoint.Value == "" || !eff.TokenSet {
		return out
	}
	out.Source = SomaSourceManual
	if eff.Endpoint.Source == config.SourceConnection {
		out.Source = SomaSourceConnection
	}
	if out.SignIn != nil && out.SignIn.open() {
		out.State = SomaUnchecked
		return out
	}
	token, err := c.rt.token(eff)
	if err != nil {
		out.State, out.Message = SomaUnavailable, err.Error()
		return out
	}
	user, rejected, reason := inference.CheckCredential(ctx, eff.Inference(token))
	out.State, out.User, out.Message = SomaReady, user, reason
	switch {
	case rejected:
		out.State = SomaRejected
	case reason != "":
		out.State = SomaUnavailable
	}
	return out
}

// ChooseModel checks that Soma lists a model for the saved connection. save
// makes it the default for new work and assistants' main chats. Manual
// configuration is not changed: without a connection it is refused.
func (c *SomaConnector) ChooseModel(ctx context.Context, upstream, model string) (save func() error, err error) {
	refuse := func(message string) error { return &inference.InputError{Field: "model", Message: message} }
	before, err := readSomaConnection(c.rt.opt.DataDir)
	switch {
	case err != nil:
		return nil, refuse(err.Error())
	case before == nil:
		return nil, refuse("connect Soma first; a manually configured model is changed on the host")
	}
	catalog := c.rt.ModelCatalog(ctx)
	if catalog.Error != "" {
		return nil, refuse(catalog.Error)
	}
	listed := false
	for _, m := range catalog.Models {
		listed = listed || m.Upstream == upstream && m.ID == model
	}
	if !listed {
		return nil, refuse("Soma does not list that model for this account")
	}
	return func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		now, err := readSomaConnection(c.rt.opt.DataDir)
		if err != nil || now == nil || now.Endpoint != before.Endpoint || now.Token != before.Token {
			return refuse("the Soma connection changed; try again")
		}
		now.Upstream, now.Model = upstream, model
		if err := writeSomaConnection(c.rt.opt.DataDir, *now); err != nil {
			return refuse("the host could not save the model")
		}
		return nil
	}, nil
}

// signInLabel names the runtime in Soma's list of tokens.
func signInLabel() string {
	if name, err := os.Hostname(); err == nil && name != "" {
		return "Callosum on " + name
	}
	return "Callosum"
}
