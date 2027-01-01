package requestid

import (
	"context"
	"strings"
)

const marker = "\x1f"

type scopeKey struct{}

// WithScope carries an authenticated client scope through acceptance. The
// scope is internal, not part of the command body or its request ID.
func WithScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

func Key(ctx context.Context, id string) string {
	if scope, _ := ctx.Value(scopeKey{}).(string); scope != "" {
		return marker + scope + "/" + id
	}
	return id
}

func Display(key string) string { return strings.TrimPrefix(key, marker) }
