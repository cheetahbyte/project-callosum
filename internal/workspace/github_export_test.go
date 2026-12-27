package workspace

import (
	"context"
	"net/http"
)

func GitHubLookup(transport http.RoundTripper, credential string) SquashLookup {
	return githubProvider{transport: transport, credential: func(context.Context) (string, error) { return credential, nil }}.lookup
}

func GitHubCredential(ctx context.Context) (string, error) { return githubCredential(ctx) }

func GHCredential(ctx context.Context, dirs ...string) (string, error) {
	return ghCredential(ctx, dirs)
}
