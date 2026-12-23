package runtime_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestSignedSomaEnrollmentAndInferenceThroughTLSProxy(t *testing.T) {
	const approval = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var thumb atomic.Value
	var starts atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		switch r.Method + " " + r.URL.Path {
		case "POST /oauth/device/register", "POST /oauth/device/complete":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "test-code", "approval_id": approval, "thumbprint": thumb.Load(),
				"interval": 1, "expires_in": 60, "registration_id": "test-registration", "user": "alice", "role": "inference",
			})
		case "GET /v1/whoami":
			_, _ = io.WriteString(w, `{"user":"alice"}`)
		case "GET /v1/upstreams":
			_, _ = io.WriteString(w, `{"upstreams":["local"]}`)
		case "GET /v1/info":
			_, _ = io.WriteString(w, `{"models":[{"id":"m1","contextWindow":8000}]}`)
		case "GET /v1/preferences":
			_, _ = io.WriteString(w, `{"upstream":"local","model":"m1"}`)
		case "GET /v1/limits":
			_, _ = io.WriteString(w, `{"limits":[]}`)
		case "POST /v1/stream":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"stream":"test-stream"}`+"\n"+
				`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"hello through proxy"}],"stopReason":"stop"}}`+"\n")
		case "DELETE /v1/tokens/test-registration":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Soma request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	target, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	reverse := httputil.NewSingleHostReverseProxy(target)
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) != 0 || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Signature") == "" || r.Header.Get("Signature-Input") == "" {
			t.Errorf("%s %s did not use only request signing", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/oauth/device/register" && starts.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reverse.ServeHTTP(w, r)
	}))
	proxy.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS13}
	proxy.StartTLS()
	t.Cleanup(proxy.Close)
	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate())
	del := &runtime.SomaDelegation{Issuer: proxy.URL, Account: "alice", Roots: roots, Keys: &somatest.Keys{}, RequestSigning: true}
	host := newDelegated(t, del, map[string]string{"SOMA_TOKEN": "manual-token"})
	commit, err := host.soma.Commitment(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	thumb.Store(commit)
	if _, err := host.soma.Enroll(t.Context(), "mac", 0); err == nil || starts.Load() != 1 {
		t.Fatalf("rejected signed registration: %v, %d starts", err, starts.Load())
	}
	host.wantNoSavedConnection()
	if _, enrollErr := host.soma.Enroll(t.Context(), "mac", 0); enrollErr != nil {
		t.Fatal(enrollErr)
	}
	host.settled(runtime.SignInConnected)
	host.wantNoSecrets(approval)
	host.restart()
	catalog := host.rt.ModelCatalog(t.Context())
	if catalog.Error != "" || !slices.ContainsFunc(catalog.Models, func(m runtime.CatalogModel) bool { return m.Upstream == "local" && m.ID == "m1" }) {
		t.Fatalf("catalog = %+v", catalog)
	}
	if usage := host.rt.ProviderUsage(t.Context()); usage.Error != "" || usage.Windows == nil {
		t.Fatalf("usage = %+v", usage)
	}
	if res, askErr := host.ask(); askErr != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "hello through proxy" {
		t.Fatalf("inference = %+v, %v", res, askErr)
	}
	if msg := host.disconnect(); msg != "" || host.keys.Count() != 0 {
		t.Fatalf("disconnect: %q, %d keys left", msg, host.keys.Count())
	}
}
