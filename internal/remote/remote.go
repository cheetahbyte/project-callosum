package remote

import (
	"context"
	"errors"
)

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrRevoked         = errors.New("credential revoked")
)

type Principal struct {
	ID   string
	Name string
}

func (p Principal) Actor() string { return "client:" + p.Name }

type principalKey struct{}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
