package wire

import "time"

// With explicit remote access enabled, the private Unix socket also serves:
//
//	POST /v1/clients/invite ClientNameRequest -> InvitationResponse (201, no-store)
//
// The network listener does not serve this route. It serves only the
// redemption of an invitation, see remote.Invitation.Redeem.

// InvitationResponse carries an invitation. It contains a secret.
type InvitationResponse struct {
	Invitation string    `json:"invitation"` // see remote.ParseInvitation
	ExpiresAt  time.Time `json:"expires_at"`
}
