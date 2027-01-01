package wire

import "time"

type InvitationResponse struct {
	Invitation string    `json:"invitation"`
	ExpiresAt  time.Time `json:"expires_at"`
}
