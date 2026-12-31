package remote

import (
	"context"
	"errors"
)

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
