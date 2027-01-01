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
	somaRequestTimeout = 15 * time.Second
	somaCloseGrace     = 3 * time.Second

	revokeByHand = "Soma did not confirm that the unused token was revoked; revoke it in Soma under connected applications"
)

type SomaState string

const (
	SomaMissing     SomaState = "missing"
	SomaReady       SomaState = "ready"
	SomaRejected    SomaState = "rejected"
	SomaUnavailable SomaState = "unavailable"
	SomaUnchecked   SomaState = "unchecked"
)

const (
	SomaSourceNone       = "none"
	SomaSourceConnection = "connection"
	SomaSourceManual     = "manual"
)

const (
	SomaAccessInference = "inference"
	SomaAccessFull      = "full" // a connection from before Soma limited tokens
)

type SomaSignInState string

const (
	SignInStarting  SomaSignInState = "starting"
	SignInPending   SomaSignInState = "pending"
	SignInConnected SomaSignInState = "connected"
	SignInDenied    SomaSignInState = "denied"
	SignInExpired   SomaSignInState = "expired"
	SignInCancelled SomaSignInState = "cancelled"
	SignInFailed    SomaSignInState = "failed"
)

type SomaSignIn struct {
	ID                      string          `json:"id"`
	State                   SomaSignInState `json:"state"`
	Endpoint                string          `json:"endpoint"`
	UserCode                string          `json:"user_code,omitempty"`
	VerificationURL         string          `json:"verification_url,omitempty"`
	VerificationURLComplete string          `json:"verification_url_complete,omitempty"`
	ExpiresAt               *time.Time      `json:"expires_at,omitempty"`
	Message                 string          `json:"message,omitempty"`
	Mode                    string          `json:"mode,omitempty"`
	Thumbprint              string          `json:"thumbprint,omitempty"`
}

func (s SomaSignIn) open() bool { return s.State == SignInStarting || s.State == SignInPending }

type SomaStatus struct {
	Version             int          `json:"version"`
	Source              string       `json:"source"`
	State               SomaState    `json:"state"`
	Endpoint            string       `json:"endpoint,omitempty"`
	User                string       `json:"user,omitempty"`
	Access              string       `json:"access,omitempty"`
	Upstream            string       `json:"upstream,omitempty"`
	Model               string       `json:"model,omitempty"`
	Effort              string       `json:"effort,omitempty"`
	ModelSource         string       `json:"model_source,omitempty"`
	EffortSource        string       `json:"effort_source,omitempty"`
	Account             *SomaAccount `json:"account,omitempty"`
	Key                 string       `json:"key,omitempty"`
	CredentialExpiresAt *time.Time   `json:"credential_expires_at,omitempty"`
	Message             string       `json:"message,omitempty"`
	SignIn              *SomaSignIn  `json:"sign_in,omitempty"`
}

type SomaAccount struct {
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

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
	ready  chan struct{}
	ended  chan struct{}

	start       *SomaEnrollment
	unsupported bool
}

func (rt *Runtime) OpenSomaConnector() *SomaConnector {
	base, stop := context.WithCancel(context.Background())
	return &SomaConnector{rt: rt, base: base, stop: stop}
}

func (c *SomaConnector) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flow != nil && c.flow.view.open()
}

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

func (c *SomaConnector) SignIn(endpoint, owner string) (ready <-chan struct{}, err error) {
	endpoint = strings.TrimSpace(endpoint)
	// Settings that cannot be read must not prevent a new connection.
	if eff, settingsErr := c.rt.loadSettings(inference.Config{}); settingsErr == nil {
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

func (c *SomaConnector) Cancel(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flow != nil && c.flow.view.ID == id && id != "" {
		c.settle(c.flow, SignInCancelled, "")
	}
}

func (c *SomaConnector) CancelOwned(owner string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flow != nil && c.flow.owner == owner {
		c.settle(c.flow, SignInCancelled, "")
	}
}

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
	shown := expires.UTC()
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

func (c *SomaConnector) await(ctx context.Context, d inference.DeviceSignIn) (inference.DeviceToken, error) {
	return poll(ctx, c, d.Interval, d.Poll)
}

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
	_ = os.Remove(filepath.Join(c.rt.opt.DataDir, somaAccountFile))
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

func signInLabel() string {
	if name, err := os.Hostname(); err == nil && name != "" {
		return "Callosum on " + name
	}
	return "Callosum"
}
