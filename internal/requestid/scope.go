// Package requestid separates authenticated client receipt keys from raw
// request IDs without rewriting old work history.
package requestid

import (
	"context"
	"strings"
)

// The marker could never occur in previously accepted request IDs: the
// history rejects control characters before encoding a key.
const marker = "\x1f"

type scopeKey struct{}

// WithScope carries an authenticated client scope through acceptance. The
// scope is internal, not part of the command body or its request ID.
func WithScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

// Key encodes a validated raw ID for receipt lookup and storage. Without
// an authenticated scope, local keys remain exactly as they were.
func Key(ctx context.Context, id string) string {
	if scope, _ := ctx.Value(scopeKey{}).(string); scope != "" {
		return marker + scope + "/" + id
	}
	return id
}

// Display removes the storage marker so it is never printed as a control
// character in work history output. The display value is not a storage key.
func Display(key string) string { return strings.TrimPrefix(key, marker) }
