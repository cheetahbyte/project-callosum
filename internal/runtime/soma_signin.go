package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	// somaRequestTimeout bounds each request of a sign-in.
	somaRequestTimeout = 15 * time.Second
	// somaCloseGrace is how long Close waits for a request that may just
	// have been answered with a token, to discard that token.
	somaCloseGrace = 3 * time.Second

	revokeByHand = "Soma did not confirm that the unused token was revoked; revoke it in Soma under connected applications"
)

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

// Values of SomaStatus.Access.
const (
	SomaAccessInference = "inference"
	SomaAccessFull      = "full" // a connection from before Soma limited tokens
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
	UserCode        string `json:"user_code,omitempty"`
	VerificationURL string `json:"verification_url,omitempty"`
	// VerificationURLComplete is the page with the code filled in. Without
	// it, the user types the code.
	VerificationURLComplete string     `json:"verification_url_complete,omitempty"`
	ExpiresAt               *time.Time `json:"expires_at,omitempty"`
	Message                 string     `json:"message,omitempty"`
	// Mode is SignInDelegated for a delegated enrollment, which has no code:
	// an authority approves the key Thumbprint. Its approval ID goes only to
	// the client that began it.
	Mode       string `json:"mode,omitempty"`
	Thumbprint string `json:"thumbprint,omitempty"`
}

func (s SomaSignIn) open() bool { return s.State == SignInStarting || s.State == SignInPending }

// SomaStatus is the runtime's Soma configuration, never with its token.
type SomaStatus struct {
	Version  int       `json:"version"`
	Source   string    `json:"source"`
	State    SomaState `json:"state"`
	Endpoint string    `json:"endpoint,omitempty"`
	User     string    `json:"user,omitempty"`
	// Access is what the token of a connection allows.
	Access string `json:"access,omitempty"`
	// Upstream, Model and Effort are the defaults of new work, or "". Their
	// sources are those of Settings: "connection" was chosen for this
	// runtime, "account" follows the Soma account.
	Upstream     string `json:"upstream,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	ModelSource  string `json:"model_source,omitempty"`
	EffortSource string `json:"effort_source,omitempty"`
	// Account holds the last known preferences of a connection's account.
	Account *SomaAccount `json:"account,omitempty"`
	// Key is the thumbprint of the registered key of a delegated
	// connection, which has no token. CredentialExpiresAt ends it, if ever.
	Key                 string      `json:"key,omitempty"`
	CredentialExpiresAt *time.Time  `json:"credential_expires_at,omitempty"`
	Message             string      `json:"message,omitempty"`
	SignIn              *SomaSignIn `json:"sign_in,omitempty"`
}

// SomaAccount is what a Soma account prefers, each "" without a preference.
type SomaAccount struct {
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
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
	ended  chan struct{} // closed once the flow ended

	// start is what the owner of a pending delegated enrollment receives;
	// unsupported says that Soma offers none.
	start       *SomaEnrollment
	unsupported bool
}

// OpenSomaConnector returns the connector of this runtime's data directory.
func (rt *Runtime) OpenSomaConnector() *SomaConnector {
	base, stop := context.WithCancel(context.Background())
	return &SomaConnector{rt: rt, base: base, stop: stop}
}

// Busy keeps an update from cancelling a pending device sign-in.
func (c *SomaConnector) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flow != nil && c.flow.view.open()
}

// Close ends an open sign-in without saving it and waits for it.
func (c *SomaConnector) Close() {
	c.mu.Lock()
	c.closed = true
	c.settle(c.flow, SignInFailed, "the host stopped")
	c.mu.Unlock()
	ended := make(chan struct{})
	go func() { c.wg.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(somaCloseGrace):
	}
	c.stop()
	<-ended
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
		owner: owner, cancel: cancel, ready: make(chan struct{}), ended: make(chan struct{}),
	}
	c.flow = f
	c.wg.Go(func() { c.run(ctx, f, endpoint) })
	return f.ready, nil
}

// Await waits until the latest sign-in ended or ctx is done.
func (c *SomaConnector) Await(ctx context.Context) {
	c.mu.Lock()
	f := c.flow
	c.mu.Unlock()
	if f == nil {
		return
	}
	select {
	case <-f.ended:
	case <-ctx.Done():
	}
}

// Cancel ends the sign-in id if it is still open. Once it returns, that
// sign-in saves nothing. Repeating it, or naming an ended one, does nothing.
func (c *SomaConnector) Cancel(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flow != nil && c.flow.view.ID == id && id != "" {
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
	close(f.ended)
	f.view = SomaSignIn{ID: f.view.ID, State: state, Endpoint: f.view.Endpoint, Message: message, Mode: f.view.Mode, Thumbprint: f.view.Thumbprint}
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
	f.view.State, f.view.UserCode, f.view.ExpiresAt = SignInPending, d.UserCode, &shown
	f.view.VerificationURL, f.view.VerificationURLComplete = d.VerificationURL, d.VerificationURLComplete
	close(f.ready)
	c.mu.Unlock()

	token, err := c.await(ctx, d)
	switch {
	case err == nil:
		c.connect(f, d, token)
	case errors.Is(err, inference.ErrSignInUnscoped):
		c.discard(f, d, token, "this Soma server cannot issue a token limited to inference, so nothing was saved; update Soma and connect again")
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
	return poll(ctx, c, d.Interval, d.Poll)
}

// connect saves the token of an approved sign-in, unless it was cancelled.
func (c *SomaConnector) connect(f *signInFlow, d inference.DeviceSignIn, token inference.DeviceToken) {
	if !c.save(f, token) {
		c.discard(f, d, token, "Soma approved the sign-in, but the runtime could not save it; check its data directory and start again")
	}
}

func (c *SomaConnector) save(f *signInFlow, token inference.DeviceToken) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !f.view.open() {
		return false
	}
	next := somaConnection{Endpoint: f.view.Endpoint, Token: token.Token, TokenID: token.ID, Scope: inference.ScopeInference, User: token.User}
	// A choice belongs to its endpoint and account. A damaged connection has none.
	if old, err := readSomaConnection(c.rt.opt.DataDir); err == nil && old != nil && old.Endpoint == next.Endpoint && old.User == next.User {
		next.Upstream, next.Model, next.Effort = old.Upstream, old.Model, old.Effort
	}
	if writeSomaConnection(c.rt.opt.DataDir, next) != nil {
		return false
	}
	c.settle(f, SignInConnected, "")
	return true
}

// discard revokes a token that will not be used, then fails f with message
// unless f already ended. It never leaves a token valid without saying so.
func (c *SomaConnector) discard(f *signInFlow, d inference.DeviceSignIn, token inference.DeviceToken, message string) {
	ctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
	defer cancel()
	revoked := d.Discard(ctx, token)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case f.view.open() && !revoked:
		c.settle(f, SignInFailed, message+"; "+revokeByHand)
	case f.view.open():
		c.settle(f, SignInFailed, message)
	case !revoked:
		f.view.Message = revokeByHand
	}
}

// Disconnect forgets the saved connection, ends an open sign-in and applies
// to new work at once; a manual configuration takes effect again. revoke then
// asks Soma to revoke that connection's token, and no other. It returns ""
// or what the user has to do. Without a connection both do nothing.
func (c *SomaConnector) Disconnect() (revoke func(context.Context) string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &inference.InputError{Field: "soma", Message: "the host is stopping"}
	}
	c.settle(c.flow, SignInCancelled, "")
	conn, readErr := readSomaConnection(c.rt.opt.DataDir)
	if conn == nil && readErr == nil {
		return func(context.Context) string { return "" }, nil
	}
	if err := os.Remove(filepath.Join(c.rt.opt.DataDir, somaConnectionFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, &inference.InputError{Field: "soma", Message: "the Soma connection could not be removed from the data directory; nothing was changed"}
	}
	_ = os.Remove(filepath.Join(c.rt.opt.DataDir, somaAccountFile)) // only a copy, unusable without the connection
	return func(ctx context.Context) string {
		if conn != nil {
			// The connection is gone already: finish without the client too.
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), somaRequestTimeout)
			defer cancel()
			id := conn.TokenID
			if conn.keyed() {
				id = conn.RegistrationID
			}
			if cfg, err := c.rt.connectionConfig(*conn); err == nil && inference.RevokeToken(rctx, cfg, id) {
				if conn.keyed() {
					// Only once Soma confirmed: the key is needed to revoke.
					_ = c.rt.delegation().Keys.Delete(conn.KeyRef)
				}
				return ""
			}
		}
		return "disconnected, but Soma did not confirm that the token was revoked; revoke it in Soma under connected applications"
	}, nil
}

// Status reports the Soma configuration in effect. It asks Soma whether the
// token is still accepted and for the account's preferences, except while a
// sign-in is open.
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
	out.showTarget(eff)
	if eff.Endpoint.Value == "" || !eff.TokenSet {
		return out
	}
	out.Source = SomaSourceManual
	if eff.Endpoint.Source == config.SourceConnection {
		out.Source = SomaSourceConnection
		c.showConnection(&out)
	}
	if out.SignIn != nil && out.SignIn.open() {
		out.State = SomaUnchecked
		return out
	}
	cfg, err := c.rt.somaConfig(eff)
	if err != nil {
		out.State, out.Message = SomaUnavailable, err.Error()
		return out
	}
	user, rejected, reason := inference.CheckCredential(ctx, cfg)
	out.State, out.User, out.Message = SomaReady, user, reason
	switch {
	case rejected:
		out.State = SomaRejected
	case reason != "":
		out.State = SomaUnavailable
	case out.Source == SomaSourceConnection:
		if conn, connErr := readSomaConnection(c.rt.opt.DataDir); connErr == nil && conn != nil {
			c.rt.fetchAccount(ctx, *conn, true)
		}
		if eff, err = c.rt.loadSettings(inference.Config{}); err == nil {
			out.showTarget(eff)
			c.showConnection(&out)
		}
	}
	return out
}

func (s *SomaStatus) showTarget(eff config.Effective) {
	s.Upstream, s.Model, s.Effort = eff.Upstream.Value, eff.Model.Value, eff.Effort.Value
	s.ModelSource, s.EffortSource = string(eff.Model.Source), string(eff.Effort.Source)
}

// showConnection adds what only a saved connection has.
func (c *SomaConnector) showConnection(out *SomaStatus) {
	conn, err := readSomaConnection(c.rt.opt.DataDir)
	if err != nil || conn == nil {
		return
	}
	out.Access = SomaAccessFull
	if conn.Scope == inference.ScopeInference {
		out.Access = SomaAccessInference
	}
	out.Key = conn.Thumbprint
	if conn.CredentialExpiresAt != 0 {
		expires := time.Unix(conn.CredentialExpiresAt, 0).UTC()
		out.CredentialExpiresAt = &expires
	}
	account := SomaAccount(*readSomaAccount(c.rt.opt.DataDir, *conn))
	out.Account = &account
}

// ChooseModel checks that Soma lists a model for the saved connection and
// that it supports effort, which may be "" or EffortDefault. save makes them
// the default for new work and assistants' main chats. Without all three, new
// work follows the Soma account's preferences again. Manual configuration is
// not changed: without a connection it is refused.
func (c *SomaConnector) ChooseModel(ctx context.Context, upstream, model, effort string) (save func() error, err error) {
	refuse := func(message string) error { return &inference.InputError{Field: "model", Message: message} }
	before, err := readSomaConnection(c.rt.opt.DataDir)
	switch {
	case err != nil:
		return nil, refuse(err.Error())
	case before == nil:
		return nil, refuse("connect Soma first; a manually configured model is changed where it is configured")
	}
	if upstream != "" || model != "" || effort != "" {
		catalog := c.rt.ModelCatalog(ctx)
		if catalog.Error != "" {
			return nil, refuse(catalog.Error)
		}
		i := slices.IndexFunc(catalog.Models, func(m CatalogModel) bool { return m.Upstream == upstream && m.ID == model })
		switch {
		case i < 0:
			return nil, refuse("Soma does not list that model for this account")
		case effort != "" && effort != EffortDefault && !slices.Contains(catalog.Models[i].Efforts, effort):
			return nil, refuse("that model does not support this reasoning effort")
		}
	}
	return func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		now, err := readSomaConnection(c.rt.opt.DataDir)
		if err != nil || now == nil || now.Endpoint != before.Endpoint || now.Token != before.Token || now.KeyRef != before.KeyRef {
			return refuse("the Soma connection changed; try again")
		}
		now.Upstream, now.Model, now.Effort = upstream, model, effort
		if err := writeSomaConnection(c.rt.opt.DataDir, *now); err != nil {
			return refuse("the model could not be saved; check the data directory")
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
