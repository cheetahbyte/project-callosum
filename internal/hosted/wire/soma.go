package wire

// # Soma
//
// A durable host lets its clients, on the socket and paired, connect its
// runtime to Soma (spec 0072):
//
//	GET  /v1/soma                                  -> runtime.SomaStatus
//	POST /v1/soma/sign-in SomaSignInRequest        -> runtime.SomaStatus, once there is a code to show or none can be had
//	POST /v1/soma/enroll SomaEnrollRequest         -> runtime.SomaEnrollment; paired clients only
//	POST /v1/soma/sign-in/cancel SomaCancelRequest -> runtime.SomaStatus; idempotent
//	POST /v1/soma/model SomaModelRequest           -> runtime.SomaStatus
//	POST /v1/soma/disconnect                       -> runtime.SomaStatus; idempotent. Its message says when
//	                                                  the user has to revoke the token in Soma
//	GET  /v1/models                                -> runtime.ModelCatalog
//
// The token stays with the runtime: no response carries it. A sign-in goes on
// after a disconnect; read its progress with GET /v1/soma. It ends when the
// client that began it is revoked, and is forgotten when the host stops.
// Delegated enrollment returns the approval ID only in the start response,
// never in status. Verify its key against the invitation commitment before
// offering approval. A host or issuer without delegation returns 409 with
// CodeSomaEnrollmentUnavailable.

// SomaEnrollRequest begins delegated enrollment at the host's trusted issuer.
type SomaEnrollRequest struct {
	// CredentialExpiresAt is an absolute Unix time in seconds, or zero for durable access.
	CredentialExpiresAt int64 `json:"credential_expires_at"`
}

// SomaSignInRequest begins a sign-in and replaces an open one.
type SomaSignInRequest struct {
	// Endpoint is the Soma server; empty keeps the one in use.
	Endpoint string `json:"endpoint,omitempty"`
}

// SomaCancelRequest names the sign-in to cancel.
type SomaCancelRequest struct {
	ID string `json:"id"`
}

// SomaModelRequest chooses the default model of the Soma connection. An empty
// request follows the preferences of the Soma account again.
type SomaModelRequest struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	// Effort is a reasoning effort the model supports, "default" to send
	// none, or empty to leave it to the host's settings.
	Effort string `json:"effort,omitempty"`
}
