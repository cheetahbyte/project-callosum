package wire

// With explicit remote access enabled, the private Unix socket also serves:
//
//	GET  /v1/clients                         -> []remote.Credential
//	POST /v1/clients        ClientNameRequest -> remote.Enrollment (201, no-store)
//	POST /v1/clients/revoke ClientNameRequest -> {} (200, idempotent)
//
// No network listener serves these routes.

// ClientNameRequest identifies a client to pair or revoke over the private
// Unix socket. It contains no credential.
type ClientNameRequest struct {
	Name string `json:"name"`
}
