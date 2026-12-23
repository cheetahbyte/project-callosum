package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const (
	invitationPrefix = "callosum-invite."
	// redeemPath is the one route Handler serves without a credential.
	redeemPath = "/v1/enroll"
	// maxRedeem bounds a redemption's request and response bodies.
	maxRedeem = 4 << 10
	// redeemReadTimeout bounds how long an unauthenticated peer may take to
	// send its request body.
	redeemReadTimeout = 10 * time.Second
)

// InvitationLifetime is how long an invitation can be redeemed.
const InvitationLifetime = 10 * time.Minute

// CodeInvitationRefused is the refusal code for ErrInvitationRefused.
const CodeInvitationRefused = "invitation_refused"

// ErrInvitationRefused reports an invitation that is unknown, expired,
// replaced or already used. The runtime does not say which.
var ErrInvitationRefused = errors.New("the invitation is expired, already used or unknown")

// ErrEnrollmentUncertain reports that the secret was sent but no usable
// answer arrived: the client may exist. List the runtime's clients and revoke
// it before inviting the device under another name.
var ErrEnrollmentUncertain = errors.New("the enrollment outcome is unknown")

// Invitation lets one new device enroll with one runtime, once. It contains
// a secret: carry it to the device over a trusted channel.
type Invitation struct {
	Address     string `json:"address"`     // the runtime's HOST:PORT
	Fingerprint string `json:"fingerprint"` // see Fingerprint
	Secret      string `json:"secret"`
	SomaKey     string `json:"soma_key,omitempty"` // committed Soma key thumbprint
}

// pendingInvitation is an unredeemed invitation. It lives in memory only:
// it ends with the process that issued it.
type pendingInvitation struct {
	name     string
	verifier string // see verifier
	expires  time.Time
}

func (p pendingInvitation) expired() bool { return !time.Now().Before(p.expires) }

type redeemRequest struct {
	Secret string `json:"secret"`
}

type redeemResponse struct {
	Name  string `json:"name"`
	Token string `json:"token"`
}

// Invite returns the secret of a new invitation for a client name. The
// client is created when a device redeems it through Handler, within
// InvitationLifetime. Inviting a name again replaces its invitation.
func (r *Registry) Invite(name string) (string, error) {
	secret := rand.Text()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkNewName(name); err != nil {
		return "", err
	}
	r.pending = slices.DeleteFunc(r.pending, func(p pendingInvitation) bool {
		return p.expired() || strings.EqualFold(p.name, name)
	})
	r.pending = append(r.pending, pendingInvitation{name: name, verifier: verifier(secret), expires: time.Now().Add(InvitationLifetime)})
	return secret, nil
}

// redeem uses up the invitation with this secret and pairs its client. When
// the client cannot be stored, the invitation stays valid.
func (r *Registry) redeem(secret string) (Enrollment, error) {
	got := verifier(secret)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = slices.DeleteFunc(r.pending, pendingInvitation.expired)
	i := slices.IndexFunc(r.pending, func(p pendingInvitation) bool { return p.verifier == got })
	if i < 0 {
		return Enrollment{}, ErrInvitationRefused
	}
	return r.pair(r.pending[i].name) // ends the invitation when it succeeds
}

// handleRedeem answers a device that has an invitation but no credential.
func (r *Registry) handleRedeem(w http.ResponseWriter, req *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(redeemReadTimeout)) // best effort: bounds a stalled body
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	var body redeemRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxRedeem)).Decode(&body); err != nil {
		writeRefusal(w, http.StatusBadRequest, CodeInvitationRefused, "expected a JSON object with an invitation secret")
		return
	}
	enrollment, err := r.redeem(body.Secret)
	switch {
	case errors.Is(err, ErrInvitationRefused):
		writeRefusal(w, http.StatusForbidden, CodeInvitationRefused, ErrInvitationRefused.Error())
	case err != nil:
		writeRefusal(w, http.StatusInternalServerError, "internal", "the runtime could not store the new client")
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(redeemResponse{Name: enrollment.Name, Token: enrollment.Token}) // the device may have gone
	}
}

// Encode returns the invitation as one opaque word. It contains the secret.
func (i Invitation) Encode() string {
	data, _ := json.Marshal(i) //nolint:gosec // G117: the invitation exists to carry its secret; the string fields always marshal.
	return invitationPrefix + base64.RawURLEncoding.EncodeToString(data)
}

var somaThumbprint = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ParseInvitation reads the text Encode returned, ignoring surrounding
// space. Its error never quotes the text.
func ParseInvitation(text string) (Invitation, error) {
	invalid := errors.New("this is not a complete Callosum invitation")
	encoded, ok := strings.CutPrefix(strings.TrimSpace(text), invitationPrefix)
	if !ok {
		return Invitation{}, invalid
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Invitation{}, invalid
	}
	var decoded struct {
		Invitation
		SomaKey json.RawMessage `json:"soma_key"`
	}
	if json.Unmarshal(data, &decoded) != nil || decoded.Secret == "" {
		return Invitation{}, invalid
	}
	i := decoded.Invitation
	if decoded.SomaKey != nil && (json.Unmarshal(decoded.SomaKey, &i.SomaKey) != nil || !somaThumbprint.MatchString(i.SomaKey)) {
		return Invitation{}, invalid
	}
	if _, err = pinnedTLS(i.Fingerprint); err != nil {
		return Invitation{}, invalid
	}
	host, port, err := net.SplitHostPort(i.Address)
	if err != nil || host == "" || port == "" || strings.ContainsAny(i.Address, "/?#@ ") {
		return Invitation{}, invalid
	}
	return i, nil
}

// Redeem enrolls this device and returns its own credential. The secret is
// sent only to the server whose certificate matches the fingerprint.
func (i Invitation) Redeem(ctx context.Context) (Enrollment, error) {
	config, err := pinnedTLS(i.Fingerprint)
	if err != nil {
		return Enrollment{}, fmt.Errorf("invitation: %w", err)
	}
	// Only a connection that passed the pin check can have carried the secret.
	var connected atomic.Bool
	dialer := &tls.Dialer{Config: config}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, dialErr := dialer.DialContext(ctx, network, address)
			if dialErr == nil {
				connected.Store(true)
			}
			return conn, dialErr
		},
	}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	body, err := json.Marshal(redeemRequest{Secret: i.Secret}) //nolint:gosec // G117: sent only over the pinned connection.
	if err != nil {
		return Enrollment{}, err
	}
	target := url.URL{Scheme: "https", Host: i.Address, Path: redeemPath}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return Enrollment{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if connected.Load() {
			return Enrollment{}, fmt.Errorf("%w: %w", ErrEnrollmentUncertain, err)
		}
		return Enrollment{}, fmt.Errorf("could not connect to the runtime; the invitation was not used: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	limited := io.LimitReader(resp.Body, maxRedeem)
	if resp.StatusCode != http.StatusCreated {
		var refused refusal
		_ = json.NewDecoder(limited).Decode(&refused) // an undecodable body has no code
		if refused.Error.Code == CodeInvitationRefused {
			return Enrollment{}, ErrInvitationRefused
		}
		return Enrollment{}, fmt.Errorf("the runtime did not enroll this device: HTTP %d", resp.StatusCode)
	}
	var created redeemResponse
	if err := json.NewDecoder(limited).Decode(&created); err != nil || !strings.HasPrefix(created.Token, tokenPrefix) {
		return Enrollment{}, fmt.Errorf("%w: unreadable response", ErrEnrollmentUncertain)
	}
	return Enrollment{Name: created.Name, Token: created.Token, Fingerprint: i.Fingerprint, Address: i.Address}, nil
}
