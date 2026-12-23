package somatest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/server"
)

// DirectReply is what the local upstream of a Direct server answers.
const DirectReply = "hello over registered TLS"

// Direct is a real Soma server, as deployed for delegated enrollment (Soma
// docs/server.md): one router behind the browser listener and the direct TLS
// listener, an account per user, and the upstream "local" with the model
// "m1" on a loopback fake that answers DirectReply. Browser sessions are a
// test header. Keys of authorities live in memory, for tests only.
type Direct struct {
	// Browser is the plain browser listener, Issuer the direct TLS one and
	// Roots verify it.
	Browser, Issuer string
	Roots           *x509.CertPool

	tb       testing.TB
	direct   *httptest.Server
	upstream atomic.Int64
}

// NewDirect starts a server for users that ends with the test.
func NewDirect(tb testing.TB, users ...string) *Direct {
	tb.Helper()
	d := &Direct{tb: tb}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		d.upstream.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg"}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"` + DirectReply + `"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg","content":[{"type":"output_text","text":"` + DirectReply + `"}]}}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3,"output_tokens":4}}}`,
		} {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	tb.Cleanup(up.Close)
	root := tb.TempDir()
	models, _ := json.Marshal(map[string]any{"providers": map[string]any{"local": map[string]any{
		"api": "openai-responses", "baseUrl": up.URL, "apiKey": "dummy",
		"models": []map[string]any{{"id": "m1", "contextWindow": 8000}},
	}}})
	if err := os.WriteFile(filepath.Join(root, "models.json"), models, 0o600); err != nil {
		tb.Fatal(err)
	}
	for _, u := range users {
		if _, err := server.OIDCUser(root, "https://idp.test", u+"-subject", u); err != nil {
			tb.Fatal(err)
		}
	}
	m, err := server.NewMulti(server.MultiOptions{Root: root, BrowserUser: func(r *http.Request) (string, error) {
		return r.Header.Get("X-Test-User"), nil
	}})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = m.Shutdown(context.Background()) })
	browser := httptest.NewServer(m.Handler())
	tb.Cleanup(browser.Close)
	d.direct = httptest.NewUnstartedServer(m.Handler())
	d.direct.EnableHTTP2 = true
	d.direct.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert, SessionTicketsDisabled: true}
	d.direct.StartTLS()
	tb.Cleanup(d.direct.Close)
	d.Browser, d.Issuer = browser.URL, d.direct.URL
	d.Roots = x509.NewCertPool()
	d.Roots.AddCert(d.direct.Certificate())
	return d
}

// UpstreamRequests counts the model requests that reached the upstream.
func (d *Direct) UpstreamRequests() int64 { return d.upstream.Load() }

// Authority is a registered enrollment authority of one account.
type Authority struct {
	ID, Thumbprint string

	d  *Direct
	hc *http.Client
}

// NewKey returns a self-signed certificate of a new in-memory key and its
// thumbprint.
func NewKey(tb testing.TB) (tls.Certificate, string) {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, key.Public(), key)
	if err != nil {
		tb.Fatal(err)
	}
	spki, _ := x509.MarshalPKIXPublicKey(key.Public())
	sum := sha256.Sum256(spki)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, "sha256:" + hex.EncodeToString(sum[:])
}

// Client returns an HTTP client of the direct listener that presents cert.
func (d *Direct) Client(cert tls.Certificate) *http.Client {
	d.tb.Helper()
	base, ok := d.direct.Client().Transport.(*http.Transport)
	if !ok {
		d.tb.Fatal("direct test client has an unexpected transport")
	}
	tr := base.Clone()
	tr.TLSClientConfig.Certificates = []tls.Certificate{cert}
	tr.TLSClientConfig.SessionTicketsDisabled = true
	d.tb.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Authority registers a new key of user as an authority with the user's
// explicit browser consent.
func (d *Direct) Authority(user string) *Authority {
	d.tb.Helper()
	cert, thumb := NewKey(d.tb)
	a := &Authority{Thumbprint: thumb, d: d, hc: d.Client(cert)}
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	if status := a.post("/oauth/device/register", `{"client_id":"callosum","label":"Test Mac","role":"enroll","credential_expires_at":0}`, &start); status != http.StatusOK {
		d.tb.Fatalf("authority registration: HTTP %d", status)
	}
	form := url.Values{"user_code": {start.UserCode}, "approve_enrollment": {thumb}, "account": {user}}
	if status := d.Browse(user, "/oauth/device", form); status != http.StatusOK {
		d.tb.Fatalf("authority consent: HTTP %d", status)
	}
	var done struct {
		ID string `json:"registration_id"`
	}
	if status := a.post("/oauth/device/complete", fmt.Sprintf(`{"device_code":%q}`, start.DeviceCode), &done); status != http.StatusOK || done.ID == "" {
		d.tb.Fatalf("authority completion: HTTP %d", status)
	}
	a.ID = done.ID
	return a
}

// Browse posts form on the browser listener as user's session, from the
// server's own origin, and returns the status.
func (d *Direct) Browse(user, path string, form url.Values) int {
	d.tb.Helper()
	req, err := http.NewRequestWithContext(d.tb.Context(), http.MethodPost, d.Browser+path, strings.NewReader(form.Encode()))
	if err != nil {
		d.tb.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", d.Browser)
	req.Header.Set("X-Test-User", user)
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		d.tb.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// Revoke revokes a registration of user in Connected Apps.
func (d *Direct) Revoke(user, registrationID string) {
	d.tb.Helper()
	if status := d.Browse(user, "/dashboard/connected-apps", url.Values{"registration_id": {registrationID}}); status != http.StatusSeeOther {
		d.tb.Fatalf("revoke in Connected Apps: HTTP %d", status)
	}
}

// Approve approves a pending inference registration and returns the status:
// 204 confirms the approval.
func (a *Authority) Approve(approvalID, thumbprint string, credentialExpiresAt int64) int {
	return a.post("/oauth/enroll", fmt.Sprintf(`{"approval_id":%q,"thumbprint":%q,"credential_expires_at":%d}`, approvalID, thumbprint, credentialExpiresAt), nil)
}

func (a *Authority) post(path, body string, dest any) int {
	a.d.tb.Helper()
	req, err := http.NewRequestWithContext(a.d.tb.Context(), http.MethodPost, a.d.Issuer+path, bytes.NewBufferString(body))
	if err != nil {
		a.d.tb.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.hc.Do(req)
	if err != nil {
		a.d.tb.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if dest != nil {
		_ = json.NewDecoder(res.Body).Decode(dest)
	}
	return res.StatusCode
}
