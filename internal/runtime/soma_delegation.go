package runtime

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// SomaDelegation lets a trusted embedder enable delegated Soma enrollment
// (ADR 0016): the runtime registers a protected key of its own for inference
// and an authority approves it, without a bearer token or a second login.
// Nil, or any field missing, leaves it disabled: the runtime then offers only
// device sign-in.
type SomaDelegation struct {
	// Issuer is the canonical HTTPS base of Soma,
	// from trusted configuration only, never from a peer or a redirect.
	Issuer string
	// Account is the expected Soma user from trusted provisioning, never a peer.
	Account string
	// Roots verify Issuer's certificate; nil uses the system roots.
	Roots *x509.CertPool
	// Keys holds the runtime's signing keys.
	Keys SomaKeys
	// RequestSigning uses signed HTTPS requests instead of direct mTLS.
	RequestSigning bool
}

// SomaKeys is a custody of non-exportable signing keys, such as a platform
// keystore or an isolated supervisor. The runtime stores only references and
// never sees key material; tools of runs never reach it.
type SomaKeys interface {
	// Create makes a new key and returns a reference to it, an opaque
	// printable name safe to store.
	Create(ctx context.Context) (ref string, err error)
	// Signer opens the key ref.
	Signer(ref string) (crypto.Signer, error)
	// Delete destroys the key ref. Deleting an unknown key is not an error.
	Delete(ref string) error
}

// ErrSomaEnrollmentUnavailable means this host or its Soma server does not
// offer delegated enrollment; connect Soma by device sign-in instead.
var ErrSomaEnrollmentUnavailable = errors.New("delegated Soma enrollment is not available for this host; connect Soma instead")

// SomaEnrollment is what the client that began a delegated enrollment needs
// for an authority to approve it. Only that client receives it.
type SomaEnrollment struct {
	// ID names the attempt, as SomaSignIn.ID, to cancel it.
	ID         string    `json:"id"`
	ApprovalID string    `json:"approval_id"`
	Thumbprint string    `json:"thumbprint"`
	ExpiresAt  time.Time `json:"expires_at"`
	// CredentialExpiresAt ends the approved registration, in Unix seconds;
	// zero is durable. The authority confirms the exact value.
	CredentialExpiresAt int64 `json:"credential_expires_at"`
}

// somaKeyFile names the key committed in invitations and not yet registered.
const somaKeyFile = "soma-key.json"

// SignInDelegated identifies sign-in through delegated enrollment.
const SignInDelegated = "delegated"

type pendingKey struct {
	Version    int    `json:"version"`
	Issuer     string `json:"issuer"`
	Ref        string `json:"ref"`
	Thumbprint string `json:"thumbprint"`
}

// delegation returns the configuration when it is complete, or nil.
func (rt *Runtime) delegation() *SomaDelegation {
	d := rt.opt.SomaDelegation
	if d == nil || strings.TrimSpace(d.Account) == "" || d.Keys == nil || inference.CheckEndpoint(d.Issuer) != nil || !strings.HasPrefix(d.Issuer, "https://") || !filepath.IsAbs(rt.opt.DataDir) {
		return nil
	}
	if d.RequestSigning && inference.CheckRequestSigningEndpoint(d.Issuer) != nil {
		return nil
	}
	return d
}

// openKey opens ref and checks that it is the pinned key.
func openKey(d *SomaDelegation, ref, thumbprint string) (*inference.Identity, error) {
	signer, err := d.Keys.Signer(ref)
	if err != nil || signer == nil {
		return nil, &inference.InputError{Field: "token", Message: "the registered Soma key is unavailable on this host"}
	}
	if got, err := inference.Thumbprint(signer); err != nil || got != thumbprint {
		return nil, &inference.InputError{Field: "token", Message: "the registered Soma key on this host does not match its connection; connect Soma again"}
	}
	return &inference.Identity{Signer: signer, Roots: d.Roots, RequestSigning: d.RequestSigning}, nil
}

// connectionConfig returns the endpoint and credential of conn. A keyed
// connection works only with the trusted issuer it was made with.
func (rt *Runtime) connectionConfig(conn somaConnection) (inference.Config, error) {
	if !conn.keyed() {
		return inference.Config{Endpoint: conn.Endpoint, Token: conn.Token}, nil
	}
	d := rt.delegation()
	if d == nil || conn.User != d.Account || strings.TrimRight(d.Issuer, "/") != strings.TrimRight(conn.Endpoint, "/") {
		return inference.Config{}, &inference.InputError{Field: "token", Message: "the Soma connection uses a registered key that this host's trusted settings do not provide; connect Soma again"}
	}
	id, err := openKey(d, conn.KeyRef, conn.Thumbprint)
	if err != nil {
		return inference.Config{}, err
	}
	return inference.Config{Endpoint: conn.Endpoint, Identity: id}, nil
}

func readPendingKey(dataDir string) (*pendingKey, error) {
	path := filepath.Join(dataDir, somaKeyFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // No key is committed yet.
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > maxSomaConnection {
		return nil, errors.New("the committed Soma key reference is damaged")
	}
	data, err := os.ReadFile(path) //nolint:gosec // The path is a fixed file of the data directory.
	var k pendingKey
	if err != nil || json.Unmarshal(data, &k) != nil || k.Version != 1 || !keyRef(k.Ref) || !inference.CheckThumbprint(k.Thumbprint) {
		return nil, errors.New("the committed Soma key reference is damaged")
	}
	return &k, nil
}

// Commitment returns the thumbprint of the key this host will register at
// its trusted issuer, creating that key once. An invitation carries it, so
// that an authority approves only the key its user expects. It is "" when
// delegated enrollment is not configured.
func (c *SomaConnector) Commitment(ctx context.Context) (string, error) {
	d := c.rt.delegation()
	if d == nil {
		return "", nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := readPendingKey(c.rt.opt.DataDir)
	if err == nil && k != nil && k.Issuer == d.Issuer {
		if _, keyErr := openKey(d, k.Ref, k.Thumbprint); keyErr == nil {
			return k.Thumbprint, nil
		}
	}
	ref, err := d.Keys.Create(ctx)
	if err != nil || !keyRef(ref) {
		return "", errors.New("the host could not create a protected Soma key")
	}
	signer, err := d.Keys.Signer(ref)
	if err != nil || signer == nil {
		_ = d.Keys.Delete(ref)
		return "", errors.New("the host could not open its protected Soma key")
	}
	thumb, err := inference.Thumbprint(signer)
	if err == nil {
		err = writePrivate(c.rt.opt.DataDir, somaKeyFile, pendingKey{Version: 1, Issuer: d.Issuer, Ref: ref, Thumbprint: thumb})
	}
	if err != nil {
		_ = d.Keys.Delete(ref)
		return "", errors.New("the host could not save its Soma key reference")
	}
	if k != nil && k.Ref != ref {
		_ = d.Keys.Delete(k.Ref) // never registered: it was only committed
	}
	return thumb, nil
}

// Enroll begins a delegated enrollment of the committed key at the trusted
// issuer, cancels an open sign-in and waits until Soma started it. owner
// names the paired client that asked; only it receives the result.
// credentialExpiresAt is zero for a durable registration, or a Unix time at
// most a day away. The connection in use stays until the new one is
// approved and checked.
func (c *SomaConnector) Enroll(ctx context.Context, owner string, credentialExpiresAt int64) (SomaEnrollment, error) {
	wait, err := c.StartEnroll(owner, credentialExpiresAt)
	if err != nil {
		return SomaEnrollment{}, err
	}
	return wait(ctx)
}

// StartEnroll is Enroll without waiting for Soma: it checks the request,
// begins the attempt and returns at once. wait returns what Enroll does.
func (c *SomaConnector) StartEnroll(owner string, credentialExpiresAt int64) (wait func(context.Context) (SomaEnrollment, error), err error) {
	d := c.rt.delegation()
	if d == nil {
		return nil, ErrSomaEnrollmentUnavailable
	}
	if owner == "" {
		return nil, &inference.InputError{Field: "owner", Message: "a delegated enrollment must be started by a paired client"}
	}
	var credExpires time.Time
	if credentialExpiresAt != 0 {
		credExpires = time.Unix(credentialExpiresAt, 0)
		if until := time.Until(credExpires); until <= 0 || until > inference.MaxCredentialLifetime {
			return nil, &inference.InputError{Field: "credential_expires_at", Message: "the credential must be durable or expire within a day"}
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, &inference.InputError{Field: "soma", Message: "the host is stopping"}
	}
	k, err := readPendingKey(c.rt.opt.DataDir)
	if err != nil || k == nil || k.Issuer != d.Issuer {
		c.mu.Unlock()
		return nil, &inference.InputError{Field: "soma", Message: "this host committed no Soma key for its trusted issuer; pair the client again"}
	}
	id, err := openKey(d, k.Ref, k.Thumbprint)
	if err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.settle(c.flow, SignInCancelled, "")
	fctx, cancel := context.WithCancel(c.base)
	f := &signInFlow{
		view:  SomaSignIn{ID: newAttemptID(), State: SignInStarting, Endpoint: d.Issuer, Mode: SignInDelegated, Thumbprint: k.Thumbprint},
		owner: owner, cancel: cancel, ready: make(chan struct{}), ended: make(chan struct{}),
	}
	c.flow = f
	c.wg.Go(func() { c.runEnroll(fctx, f, *k, id, credExpires) })
	c.mu.Unlock()
	return func(ctx context.Context) (SomaEnrollment, error) { return c.awaitStart(ctx, f) }, nil
}

func (c *SomaConnector) awaitStart(ctx context.Context, f *signInFlow) (SomaEnrollment, error) {
	select {
	case <-f.ready:
	case <-ctx.Done():
		return SomaEnrollment{}, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case f.start != nil:
		return *f.start, nil
	case f.unsupported:
		return SomaEnrollment{}, ErrSomaEnrollmentUnavailable
	}
	msg := f.view.Message
	if msg == "" {
		msg = "the enrollment ended before it started"
	}
	return SomaEnrollment{}, &inference.InputError{Field: "soma", Message: msg}
}

func (c *SomaConnector) runEnroll(ctx context.Context, f *signInFlow, k pendingKey, id *inference.Identity, credExpires time.Time) {
	defer f.cancel()
	rctx, cancel := context.WithTimeout(ctx, somaRequestTimeout)
	r, err := inference.StartRegistration(rctx, k.Issuer, id, signInLabel(), credExpires)
	cancel()
	if err != nil {
		c.mu.Lock()
		f.unsupported = errors.Is(err, inference.ErrRegistrationUnsupported)
		c.settle(f, SignInFailed, err.Error())
		c.mu.Unlock()
		return
	}
	ctx, cancel = context.WithDeadline(ctx, r.ExpiresAt)
	defer cancel()
	shown := r.ExpiresAt.UTC()
	c.mu.Lock()
	if !f.view.open() {
		c.mu.Unlock()
		return
	}
	f.view.State, f.view.ExpiresAt = SignInPending, &shown
	f.start = &SomaEnrollment{
		ID: f.view.ID, ApprovalID: r.ApprovalID, Thumbprint: r.Thumbprint, ExpiresAt: shown,
		CredentialExpiresAt: unixOrZero(r.CredentialExpiresAt),
	}
	close(f.ready)
	c.mu.Unlock()

	done, err := poll(ctx, c, r.Interval, r.Poll)
	switch {
	case err == nil && done.User != c.rt.opt.SomaDelegation.Account:
		c.discardKey(f, r, k, done, "another Soma account approved this request; nothing was saved")
	case err == nil:
		c.installKey(f, r, k, done)
	case errors.Is(err, inference.ErrSignInRefused) && done.ID != "":
		c.discardKey(f, r, k, done, "Soma completed a registration other than the one requested, so nothing was saved; start again")
	case errors.Is(err, inference.ErrSignInExpired), errors.Is(err, context.DeadlineExceeded):
		c.end(f, SignInExpired, "the enrollment expired before it was approved")
	case errors.Is(err, inference.ErrSignInDenied):
		c.end(f, SignInDenied, "the enrollment was denied in Soma")
	default:
		c.end(f, SignInFailed, "Soma did not complete the enrollment; check Connected Apps for attempt "+f.view.ID+" before starting again")
	}
}

// installKey saves the registration unless the attempt ended or the
// committed key changed; the previous connection stays otherwise.
func (c *SomaConnector) installKey(f *signInFlow, r inference.Registration, k pendingKey, done inference.Registered) {
	c.mu.Lock()
	ok := f.view.open()
	var old *somaConnection
	if ok {
		now, err := readPendingKey(c.rt.opt.DataDir)
		ok = err == nil && now != nil && *now == k
	}
	if ok {
		next := somaConnection{
			Endpoint: k.Issuer, Scope: inference.ScopeInference, User: done.User,
			KeyRef: k.Ref, Thumbprint: k.Thumbprint, RegistrationID: done.ID, CredentialExpiresAt: unixOrZero(done.CredentialExpiresAt),
		}
		if prev, err := readSomaConnection(c.rt.opt.DataDir); err == nil && prev != nil {
			if prev.Endpoint == next.Endpoint && prev.User == next.User {
				next.Upstream, next.Model, next.Effort = prev.Upstream, prev.Model, prev.Effort
			}
			if prev.keyed() && prev.KeyRef != next.KeyRef {
				old = prev
			}
		}
		ok = writeSomaConnection(c.rt.opt.DataDir, next) == nil
		if ok {
			_ = os.Remove(filepath.Join(c.rt.opt.DataDir, somaKeyFile)) // now the connection's key
			c.settle(f, SignInConnected, "")
		}
	}
	c.mu.Unlock()
	if !ok {
		c.discardKey(f, r, k, done, "Soma approved the enrollment, but the runtime could not save it; check its data directory and start again")
		return
	}
	if old != nil {
		c.retire(*old)
	}
}

// retire revokes a replaced keyed connection and destroys its key once Soma
// confirmed that.
func (c *SomaConnector) retire(old somaConnection) {
	cfg, err := c.rt.connectionConfig(old)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
	defer cancel()
	if inference.RevokeToken(ctx, cfg, old.RegistrationID) {
		_ = c.rt.delegation().Keys.Delete(old.KeyRef)
	}
}

// discardKey revokes a registration that will not be used. Its key can never
// be registered again, so it is no longer committed.
func (c *SomaConnector) discardKey(f *signInFlow, r inference.Registration, k pendingKey, done inference.Registered, message string) {
	ctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
	defer cancel()
	revoked := r.Discard(ctx, done)
	c.mu.Lock()
	defer c.mu.Unlock()
	if now, err := readPendingKey(c.rt.opt.DataDir); err == nil && now != nil && *now == k {
		_ = os.Remove(filepath.Join(c.rt.opt.DataDir, somaKeyFile))
	}
	if revoked {
		if d := c.rt.delegation(); d != nil {
			_ = d.Keys.Delete(k.Ref)
		}
	}
	const byHand = "Soma did not confirm that the unused registration was revoked; revoke it in Soma under Connected Apps"
	switch {
	case f.view.open() && !revoked:
		c.settle(f, SignInFailed, message+"; "+byHand)
	case f.view.open():
		c.settle(f, SignInFailed, message)
	case !revoked:
		f.view.Message = byHand
	}
}

// poll asks until Soma decides or ctx ends, keeping the pending and
// slow-down rules of device sign-in.
func poll[T any](ctx context.Context, c *SomaConnector, interval time.Duration, ask func(context.Context) (T, error)) (T, error) {
	sleep := c.rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	for {
		sleep(ctx, interval)
		if err := ctx.Err(); err != nil {
			var zero T
			return zero, err
		}
		// A cancelled attempt still hears the answer to a request it sent:
		// it may carry a credential that has to be discarded.
		pctx, cancel := context.WithTimeout(c.base, somaRequestTimeout)
		got, err := ask(pctx)
		cancel()
		switch {
		case errors.Is(err, inference.ErrSignInSlowDown):
			interval += 5 * time.Second
		case errors.Is(err, inference.ErrSignInPending), errors.Is(err, inference.ErrSignInUnavailable):
		default:
			return got, err
		}
	}
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func newAttemptID() string { return rand.Text() }
