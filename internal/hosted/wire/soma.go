package wire

type SomaEnrollRequest struct {
	// CredentialExpiresAt is an absolute Unix time in seconds, or zero for durable access.
	CredentialExpiresAt int64 `json:"credential_expires_at"`
}

type SomaSignInRequest struct {
	Endpoint string `json:"endpoint,omitempty"`
}

type SomaCancelRequest struct {
	ID string `json:"id"`
}

type SomaModelRequest struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	// Effort is a reasoning effort the model supports, "default" to send
	// none, or empty to leave it to the host's settings.
	Effort string `json:"effort,omitempty"`
}
