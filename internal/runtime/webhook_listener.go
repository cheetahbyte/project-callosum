package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	webhookPath          = "/events/"
	maxWebhookConns      = 32
	webhookHeaderTimeout = 5 * time.Second
	webhookReadTimeout   = 10 * time.Second
	webhookWriteTimeout  = 10 * time.Second
	webhookGrace         = 2 * time.Second
)

// ServeWebhooks accepts signed events at POST /events/{source} on an explicit
// loopback IP address until ctx is done. It calls ready with the bound address
// and returns after every run it started has ended; cancelling ctx cancels
// those runs, a sender that disconnects does not. A response is sent once the
// runs of its event ended. opt.Observe may be called concurrently.
func (rt *Runtime) ServeWebhooks(ctx context.Context, address string, sources []WebhookSource, opt EventOptions, ready func(string)) error {
	bind, err := netip.ParseAddrPort(address)
	if err != nil || !bind.Addr().IsLoopback() || bind.Addr().Zone() != "" {
		return eventInputError("address", "the webhook address must be a loopback IP address and port")
	}
	registered, err := registerWebhookSources(sources)
	if err != nil {
		return err
	}
	if _, err = rt.EventRules(ctx); err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", bind.String())
	if err != nil {
		return fmt.Errorf("listen for webhooks: %w", err)
	}

	runs, stop := context.WithCancel(ctx)
	defer stop()
	var (
		open  atomic.Int32
		conns sync.WaitGroup
	)
	srv := &http.Server{
		Handler:           &webhookHandler{ctx: runs, rt: rt, sources: registered, opt: opt},
		ReadHeaderTimeout: webhookHeaderTimeout,
		ReadTimeout:       webhookReadTimeout,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
		ConnState: func(conn net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				conns.Add(1)
				if open.Add(1) > maxWebhookConns {
					_ = conn.Close()
				}
			case http.StateClosed:
				open.Add(-1)
				conns.Done()
			default:
			}
		},
	}
	srv.SetKeepAlivesEnabled(false)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	if ready != nil {
		ready(ln.Addr().String())
	}

	select {
	case <-ctx.Done():
	case err = <-served:
		served <- err
	}
	stop()
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookGrace)
	defer cancel()
	if srv.Shutdown(grace) != nil {
		_ = srv.Close()
	}
	err = <-served
	conns.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("serve webhooks: %w", err)
}

func registerWebhookSources(sources []WebhookSource) (map[string]WebhookSource, error) {
	if len(sources) == 0 || len(sources) > maxEventSources {
		return nil, eventInputError("source", fmt.Sprintf("a webhook listener needs 1 to %d sources", maxEventSources))
	}
	registered := make(map[string]WebhookSource, len(sources))
	keys := make(map[string]bool, len(sources))
	for _, source := range sources {
		if !validEventLabel(source.Name) || strings.Contains(source.Name, "/") || source.Name == EventSourceJob || len(source.Secret) < minWebhookSecret {
			return nil, eventInputError("source", fmt.Sprintf("a webhook source needs a name without a slash other than %q and a secret of at least %d bytes", EventSourceJob, minWebhookSecret))
		}
		if _, exists := registered[source.Name]; exists {
			return nil, eventInputError("source", "a webhook source is registered twice")
		}
		key := string(hmac.New(sha256.New, source.Secret).Sum(nil))
		if keys[key] {
			return nil, eventInputError("source", "each webhook source needs its own secret")
		}
		keys[key] = true
		source.Secret = slices.Clone(source.Secret)
		registered[source.Name] = source
	}
	return registered, nil
}

type webhookHandler struct {
	ctx     context.Context
	rt      *Runtime
	sources map[string]WebhookSource
	opt     EventOptions
}

type webhookResponse struct {
	Dispositions []string `json:"dispositions,omitempty"`
	Error        string   `json:"error,omitempty"`
}

func (h *webhookHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name, found := strings.CutPrefix(req.URL.Path, webhookPath)
	source, known := h.sources[name]
	if !found || !known {
		writeWebhook(w, http.StatusNotFound, webhookResponse{Error: "not_found"})
		return
	}
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeWebhook(w, http.StatusMethodNotAllowed, webhookResponse{Error: "method_not_allowed"})
		return
	}
	timestamp, signature := req.Header.Values("X-Callosum-Timestamp"), req.Header.Values("X-Callosum-Signature")
	if len(timestamp) != 1 || len(signature) != 1 {
		writeWebhook(w, http.StatusUnauthorized, webhookResponse{Error: "unauthorized"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, MaxWebhookBody))
	if _, oversized := errors.AsType[*http.MaxBytesError](err); oversized {
		writeWebhook(w, http.StatusRequestEntityTooLarge, webhookResponse{Error: "too_large"})
		return
	}
	if err != nil {
		writeWebhook(w, http.StatusBadRequest, webhookResponse{Error: "invalid_event"})
		return
	}
	if h.ctx.Err() != nil {
		writeWebhook(w, http.StatusServiceUnavailable, webhookResponse{Error: "unavailable"})
		return
	}
	deliveries, err := h.rt.DeliverWebhook(h.ctx, source, WebhookRequest{Timestamp: timestamp[0], Signature: signature[0], Body: body}, h.opt)
	status, code := h.outcome(deliveries, err)
	response := webhookResponse{Error: code}
	for _, d := range deliveries {
		response.Dispositions = append(response.Dispositions, d.Disposition)
	}
	writeWebhook(w, status, response)
}

func (h *webhookHandler) outcome(deliveries []EventDelivery, err error) (status int, code string) {
	_, invalid := errors.AsType[*inference.InputError](err)
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, ErrWebhookRejected):
		return http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrEventChanged):
		return http.StatusConflict, "event_changed"
	case invalid && len(deliveries) == 0:
		return http.StatusBadRequest, "invalid_event"
	case h.ctx.Err() != nil:
		return http.StatusServiceUnavailable, "unavailable"
	}
	return http.StatusInternalServerError, "internal"
}

func writeWebhook(w http.ResponseWriter, status int, response webhookResponse) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webhookWriteTimeout))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}
