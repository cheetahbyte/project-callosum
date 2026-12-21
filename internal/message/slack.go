// Package message adapts authenticated personal messages to the typed hosted client.
package message

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const (
	// SlackPath is the Request URL path for the /callosum command.
	SlackPath    = "/slack/commands"
	maxBody      = 64 << 10
	slackSkew    = 5 * time.Minute
	hostDeadline = 2 * time.Second // leave time in Slack's three-second acknowledgement window
)

// SlackOptions binds one Slack app, team, sender and channel to one existing
// conversation on a durable host. Workspace is the host's canonical workspace.
// ReceiptDir is a dedicated, existing, private directory; preserve it across
// adapter restarts. It stores only opaque digests of claimed delivery IDs.
type SlackOptions struct {
	SigningSecret, AppID, TeamID, UserID, ChannelID string
	Workspace, ConversationID, ReceiptDir           string
}

// Slack serves the single signed slash command /callosum. It never uses the
// supplied response_url or contacts Slack. Replies are ephemeral plain text.
type Slack struct {
	host     *client.Client
	opts     SlackOptions
	receipts *os.Root
}

// NewSlack configures the adapter without contacting the host. A separately
// paired hosted client lets the operator revoke this adapter independently.
func NewSlack(host *client.Client, opts SlackOptions) (*Slack, error) {
	if host == nil || strings.TrimSpace(opts.SigningSecret) == "" || !filepath.IsAbs(opts.Workspace) ||
		!identifier(opts.ConversationID) || !identifier(opts.AppID) || !identifier(opts.TeamID) ||
		!identifier(opts.UserID) || !identifier(opts.ChannelID) || !filepath.IsAbs(opts.ReceiptDir) {
		return nil, errors.New("Slack requires a hosted client, signing secret, explicit app/team/user/channel and conversation IDs, and absolute workspace and receipt paths")
	}
	root, err := os.OpenRoot(opts.ReceiptDir)
	if err != nil {
		return nil, errors.New("cannot open Slack receipt directory")
	}
	info, err := root.Stat(".")
	if err != nil || info.Mode().Perm() != 0o700 {
		_ = root.Close()
		return nil, errors.New("Slack receipt directory must have mode 0700")
	}
	return &Slack{host: host, opts: opts, receipts: root}, nil
}

// Close releases the receipt directory. Call after serving has stopped.
func (s *Slack) Close() error { return s.receipts.Close() }

func (s *Slack) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != SlackPath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/x-www-form-urlencoded" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !s.signed(r.Header, body, time.Now()) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || !s.bound(form) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	replySlack(w, s.command(r.Context(), one(form, "trigger_id"), one(form, "text")))
}

func (s *Slack) signed(head http.Header, body []byte, now time.Time) bool {
	timestamps, signatures := head.Values("X-Slack-Request-Timestamp"), head.Values("X-Slack-Signature")
	if len(timestamps) != 1 || len(signatures) != 1 {
		return false
	}
	ts, err := strconv.ParseInt(timestamps[0], 10, 64)
	if err != nil || ts < now.Add(-slackSkew).Unix() || ts > now.Add(slackSkew).Unix() {
		return false
	}
	sig, ok := strings.CutPrefix(signatures[0], "v0=")
	if !ok || len(sig) != 2*sha256.Size {
		return false
	}
	provided, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.opts.SigningSecret))
	_, _ = io.WriteString(mac, "v0:"+timestamps[0]+":")
	_, _ = mac.Write(body)
	return hmac.Equal(provided, mac.Sum(nil))
}

func (s *Slack) bound(form url.Values) bool {
	return one(form, "api_app_id") == s.opts.AppID && one(form, "team_id") == s.opts.TeamID &&
		one(form, "user_id") == s.opts.UserID && one(form, "channel_id") == s.opts.ChannelID &&
		one(form, "command") == "/callosum" && validTrigger(one(form, "trigger_id"))
}

func one(form url.Values, key string) string {
	vs := form[key]
	if len(vs) != 1 {
		return ""
	}
	return vs[0]
}

func identifier(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		switch {
		case '0' <= r && r <= '9', 'A' <= r && r <= 'Z', 'a' <= r && r <= 'z':
		default:
			return false
		}
	}
	return true
}

func validTrigger(s string) bool {
	return s != "" && len(s) <= 256 && strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) == -1
}

func (s *Slack) command(parent context.Context, trigger, text string) string {
	const usage = "Use /callosum status [RUN_ID] or /callosum continue RUN_ID PROMPT."
	verb, args, _ := strings.Cut(strings.TrimSpace(text), " ")
	run, prompt, _ := strings.Cut(strings.TrimSpace(args), " ")
	prompt = strings.TrimSpace(prompt)
	observe := verb == "status" && prompt == "" && (run == "" || identifier(run))
	mutate := verb == "continue" && prompt != "" && identifier(run)
	if !observe && !mutate {
		return usage
	}
	ctx, cancel := context.WithTimeout(parent, hostDeadline)
	defer cancel()
	host, err := s.host.Host(ctx)
	if err != nil {
		return hostFailure(err, "Hosted runtime unavailable; nothing was submitted.")
	}
	if !host.Durable || host.Workspace != s.opts.Workspace {
		return "The hosted workspace does not match the binding."
	}
	if observe {
		return s.status(ctx, run)
	}
	return s.continueRun(ctx, trigger, run, prompt)
}

func (s *Slack) status(ctx context.Context, run string) string {
	snapshot, err := s.hostedSnapshot(ctx, run)
	if err != nil {
		return hostFailure(err, "Run not available in the bound conversation.")
	}
	if snapshot.RunID == "" || (run != "" && snapshot.RunID != run) || snapshot.ConversationID != s.opts.ConversationID {
		return "Run not available in the bound conversation."
	}
	text := "Run " + snapshot.RunID + " — " + string(snapshot.Status)
	if snapshot.Result != nil {
		text += " (" + snapshot.Result.Outcome + ")"
	}
	if snapshot.Text != "" {
		text += "\n" + snapshot.Text
	}
	return text
}

func hostFailure(err error, fallback string) string {
	if client.IsCode(err, wire.CodeRevoked) || client.IsCode(err, wire.CodeUnauthenticated) {
		return "Hosted access refused."
	}
	return fallback
}

func (s *Slack) continueRun(ctx context.Context, trigger, run, prompt string) string {
	id := s.deliveryID(trigger)
	claimed, err := s.claim(id)
	if err != nil {
		return "Could not record delivery; nothing was submitted."
	}
	if !claimed {
		return "Delivery already handled; not submitted again. Check the hosted conversation."
	}
	started, err := s.startPinned(ctx, id, run, prompt)
	if err == nil && started.Run.RunID != "" && started.Run.ConversationID == s.opts.ConversationID {
		return "Started run " + started.Run.RunID
	}
	if staleOrBusy(err) {
		return "The pinned run is stale or busy; nothing was started. Check the hosted conversation."
	}
	if client.IsCode(err, wire.CodeWorkspaceMismatch) || client.IsCode(err, wire.CodeInvalidRequest) || client.IsCode(err, wire.CodeBusy) {
		return "The host refused this continuation; nothing was started."
	}
	return hostFailure(err, "Continuation not confirmed; it will not be retried. Check the hosted conversation.")
}

// Trigger IDs belong to command invocations. Do not mix in retries' HTTP
// metadata, prompts or the mutable target binding. The same delivery stays
// claimed even if the operator redirects the adapter to another conversation.
func (s *Slack) deliveryID(trigger string) string {
	sum := sha256.Sum256([]byte(s.opts.AppID + ":" + s.opts.TeamID + ":" + trigger))
	return "slack-" + hex.EncodeToString(sum[:])
}

// claim writes no payload. O_EXCL serializes duplicate deliveries even
// across processes. Sync the claim before dispatch; never remove it after
// timeout, refusal or a dropped response. A crash before dispatch can lose
// a command, but must never cause automatic replay.
func (s *Slack) claim(id string) (bool, error) {
	f, err := s.receipts.OpenFile(id, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = errors.Join(f.Sync(), f.Close()); err != nil {
		return false, err
	}
	d, err := s.receipts.Open(".")
	if err != nil {
		return false, err
	}
	return true, errors.Join(d.Sync(), d.Close())
}

type plainText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type section struct {
	Type string    `json:"type"`
	Text plainText `json:"text"`
}

func replySlack(w http.ResponseWriter, text string) {
	// Slack section text allows 3000 characters. Bound by bytes and keep UTF-8
	// intact without converting the host's entire answer to runes.
	const maxText = 2900
	for i := range text {
		if i >= maxText-4 {
			text = text[:i] + "…"
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		ResponseType string    `json:"response_type"`
		Text         string    `json:"text"`
		Blocks       []section `json:"blocks"`
	}{"ephemeral", "Callosum", []section{{"section", plainText{"plain_text", text}}}})
}
