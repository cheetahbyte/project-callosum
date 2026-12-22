// Package remote is the pairing and authentication boundary between a
// hosted runtime and network clients. It is not a runtime: it owns no run,
// no store and no event stream. A host wraps its existing handlers with
// Registry.Handler and calls Registry.Accept where it accepts a command.
//
// # Pairing
//
// Registry.Pair creates a named credential and returns an Enrollment: the
// client name, the bearer token and, once the host adds it, the SHA-256
// fingerprint of the runtime's certificate. The token is shown once; the
// registry file keeps only a SHA-256 verifier of it. The user carries the
// enrollment to the client over a channel they already trust. There is no
// trust on first use: a client without a fingerprint cannot connect.
//
// Registry.Invite avoids carrying a lasting credential: the user carries an
// Invitation, whose secret works once and for InvitationLifetime, and
// Invitation.Redeem gives the device its own credential over pinned TLS.
// Pending invitations live in the serving process only.
//
// # Transport
//
// Listen refuses plaintext on anything but a loopback address. The runtime
// serves standard TLS 1.3 with a self-signed certificate
// (LoadOrCreateCertificate). Enrollment.HTTPClient accepts exactly the
// pinned certificate, and sends the Authorization header only on a
// connection whose handshake passed that check.
//
// # Authority
//
// A live credential carries the authority of the runtime's OS user, the
// same as a local client: agents are trusted by default (ADR 0011), so
// there are no permission tiers. The credential decides who may connect,
// not what an accepted run may do.
//
// # Revocation
//
// Registry.Revoke commits, then cancels the context of every open request
// of that credential with cause ErrRevoked, which ends its streams. Later
// requests are refused, and Accept refuses commands that were received but
// not yet accepted. Work accepted earlier is not cancelled: a host must
// not tie accepted work to the request context.
//
// The package carries no events and defines one route, the redemption of an
// invitation, which Registry.Handler answers itself. Package hosted
// serves the runtime's contract through Registry.Handler, scopes request
// IDs by Principal.Actor and closes a client's WebSocket with a revoked
// reason when its request context ends with ErrRevoked.
package remote

import (
	"context"
	"errors"
)

// Refusals. Each maps to one refusal code of the remote contract.
var (
	// ErrUnauthenticated reports a missing, malformed or unknown credential.
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrRevoked reports a revoked credential. It is also the cancellation
	// cause of a request context whose credential was revoked.
	ErrRevoked = errors.New("credential revoked")
)

// Principal is an authenticated client. It holds no secret.
type Principal struct {
	ID   string // credential ID, unique for the registry's lifetime
	Name string // client name chosen at pairing, never reused
}

// Actor is the principal's name in work history.
func (p Principal) Actor() string { return "client:" + p.Name }

type principalKey struct{}

// PrincipalFrom returns the principal Registry.Handler authenticated for
// this request.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
