package mcp

import "strings"

// Auth says what a server has to sign in with.
type Auth string

// These values describe how an MCP server is authenticated and whether credentials are available.
const (
	AuthNone       Auth = ""                      // stdio: no sign-in
	AuthMissing    Auth = "no stored credentials" // HTTP, nothing in mcp-auth.json
	AuthStored     Auth = "credentials stored"
	AuthHeader     Auth = "authorization header" // mcp.json sets Authorization; OAuth is not used
	AuthUnreadable Auth = "credentials unreadable"
)

// AuthOf says what the HTTP server c signs in with: the Authorization header
// of mcp.json, the credentials stored under root, or nothing.
func AuthOf(root string, c ServerConfig) (Auth, error) {
	switch {
	case c.Stdio():
		return AuthNone, nil
	case hasAuthorizationHeader(c):
		return AuthHeader, nil
	}
	_, ok, err := LoadCredentials(root, c.Name, c.URL)
	switch {
	case err != nil:
		return AuthUnreadable, err
	case ok:
		return AuthStored, nil
	}
	return AuthMissing, nil
}

func hasAuthorizationHeader(s ServerConfig) bool {
	for k := range s.Headers {
		if strings.EqualFold(k, "Authorization") {
			return true
		}
	}
	return false
}
