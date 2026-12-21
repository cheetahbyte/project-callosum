package remote_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// runtime is a fixture: a registry and certificate in a temporary
// directory, serving on loopback.
type runtime struct {
	registry    *remote.Registry
	path        string
	cert        tls.Certificate
	fingerprint string
}

func newRuntime(t *testing.T) *runtime {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "clients.json")
	registry, err := remote.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := remote.LoadOrCreateCertificate(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := remote.Fingerprint(cert)
	if err != nil {
		t.Fatal(err)
	}
	return &runtime{registry: registry, path: path, cert: cert, fingerprint: fingerprint}
}

// pair enrolls a client the way a host would: the token from the registry,
// the fingerprint from the runtime's certificate.
func (r *runtime) pair(t *testing.T, name string) remote.Enrollment {
	t.Helper()
	enrollment, err := r.registry.Pair(name)
	if err != nil {
		t.Fatal(err)
	}
	enrollment.Fingerprint = r.fingerprint
	return enrollment
}

// serve serves handler on a loopback port, over TLS unless config is nil,
// and returns its base URL.
func serve(t *testing.T, handler http.Handler, config *tls.Config) string {
	t.Helper()
	listener, err := remote.Listen(t.Context(), "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0), // refused handshakes are expected
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	scheme := "https"
	if config == nil {
		scheme = "http"
	}
	return scheme + "://" + listener.Addr().String()
}

func (r *runtime) serve(t *testing.T, next http.Handler) string {
	t.Helper()
	return serve(t, r.registry.Handler(next), remote.ServerTLS(r.cert))
}

func httpClient(t *testing.T, enrollment remote.Enrollment) *http.Client {
	t.Helper()
	client, err := enrollment.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func newRequest(t *testing.T, method, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// response is a completed exchange.
type response struct {
	status int
	code   string // refusal code, if any
	body   string
}

func do(t *testing.T, client *http.Client, req *http.Request) response {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var refusal struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &refusal) // not every body is a refusal
	return response{status: resp.StatusCode, code: refusal.Error.Code, body: string(body)}
}

// whoami accepts a command and reports the actor.
func whoami(registry *remote.Registry, accepted *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		err := registry.Accept(req.Context(), func() error {
			accepted.Add(1)
			return nil
		})
		if remote.WriteRefusal(w, err) {
			return
		}
		principal, _ := remote.PrincipalFrom(req.Context())
		_, _ = fmt.Fprint(w, principal.Actor())
	})
}

func TestPairedClientReachesTheRuntimeOverPinnedTLS(t *testing.T) {
	r := newRuntime(t)
	var accepted atomic.Int32
	base := r.serve(t, whoami(r.registry, &accepted))
	client := httpClient(t, r.pair(t, "laptop"))

	got := do(t, client, newRequest(t, http.MethodPost, base+"/v1/runs"))

	if got.status != http.StatusOK || got.body != "client:laptop" {
		t.Fatalf("got %d %q, want 200 client:laptop", got.status, got.body)
	}
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d commands, want 1", accepted.Load())
	}
}

func TestCredentialIsNotSentToAServerWithAnotherCertificate(t *testing.T) {
	r := newRuntime(t)
	enrollment := r.pair(t, "laptop")
	impostor := newRuntime(t) // same software, different certificate

	var requests atomic.Int32
	var authorization atomic.Value
	base := serve(t, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		authorization.Store(req.Header.Get("Authorization"))
	}), remote.ServerTLS(impostor.cert))

	client := httpClient(t, enrollment)
	resp, err := client.Do(newRequest(t, http.MethodPost, base+"/v1/runs"))
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("request to an impostor succeeded")
	}
	if !errors.Is(err, remote.ErrPinMismatch) {
		t.Fatalf("error = %v, want ErrPinMismatch", err)
	}
	if strings.Contains(err.Error(), enrollment.Token) {
		t.Fatal("error message contains the token")
	}
	if requests.Load() != 0 {
		t.Fatalf("impostor received %d requests with Authorization %q, want none", requests.Load(), authorization.Load())
	}
}

func TestCredentialIsNotSentOverPlaintext(t *testing.T) {
	r := newRuntime(t)
	var requests atomic.Int32
	base := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }), nil)
	client := httpClient(t, r.pair(t, "laptop"))

	resp, err := client.Do(newRequest(t, http.MethodGet, base+"/v1/runs"))
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("plaintext request succeeded")
	}
	if requests.Load() != 0 {
		t.Fatalf("plaintext server received %d requests, want none", requests.Load())
	}
}

func TestCredentialDoesNotFollowARedirect(t *testing.T) {
	r := newRuntime(t)
	var elsewhere atomic.Int32
	other := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }), nil)
	// "/plain" redirects to another server, "/pinned" to a path the pinned
	// transport itself would reach.
	base := r.serve(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/plain":
			http.Redirect(w, req, other+"/steal", http.StatusTemporaryRedirect)
		case "/pinned":
			http.Redirect(w, req, "/steal", http.StatusTemporaryRedirect)
		default:
			elsewhere.Add(1)
		}
	}))
	client := httpClient(t, r.pair(t, "laptop"))

	for _, path := range []string{"/plain", "/pinned"} {
		got := do(t, client, newRequest(t, http.MethodGet, base+path))
		if got.status != http.StatusTemporaryRedirect {
			t.Fatalf("%s: status = %d, want the unfollowed 307", path, got.status)
		}
	}
	if elsewhere.Load() != 0 {
		t.Fatal("a redirect target received a request")
	}
}

func TestEnrollmentWithoutAPinIsRefused(t *testing.T) {
	r := newRuntime(t)
	enrollment := r.pair(t, "laptop")

	for name, fingerprint := range map[string]string{
		"missing":   "",
		"truncated": r.fingerprint[:len(r.fingerprint)-2],
		"no prefix": strings.TrimPrefix(r.fingerprint, "sha256:"),
	} {
		t.Run(name, func(t *testing.T) {
			enrollment.Fingerprint = fingerprint
			if _, err := enrollment.HTTPClient(); err == nil {
				t.Fatal("got a client without a usable fingerprint")
			}
		})
	}
}

func TestRequestsWithoutAValidCredentialNeverReachTheRuntime(t *testing.T) {
	r := newRuntime(t)
	var reached atomic.Int32
	base := r.serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	enrollment := r.pair(t, "laptop")
	other := r.pair(t, "phone")
	id, secret, _ := strings.Cut(strings.TrimPrefix(enrollment.Token, "cal1."), ".")
	_, otherSecret, _ := strings.Cut(strings.TrimPrefix(other.Token, "cal1."), ".")

	// A transport that trusts the pinned certificate but adds no header.
	bare := &http.Client{Transport: &http.Transport{TLSClientConfig: pinOnly(t, r)}}
	t.Cleanup(bare.CloseIdleConnections)

	cases := []struct {
		name          string
		authorization string
		path          string
		query         string
		status        int
	}{
		{name: "missing header", status: http.StatusUnauthorized},
		{name: "empty bearer", authorization: "Bearer ", status: http.StatusUnauthorized},
		{name: "basic scheme", authorization: "Basic " + enrollment.Token, status: http.StatusUnauthorized},
		{name: "token without scheme", authorization: enrollment.Token, status: http.StatusUnauthorized},
		{name: "unknown credential", authorization: "Bearer cal1.0000000000000000." + secret, status: http.StatusUnauthorized},
		{name: "wrong secret", authorization: "Bearer cal1." + id + "." + otherSecret, status: http.StatusUnauthorized},
		{name: "truncated secret", authorization: "Bearer cal1." + id + "." + secret[:len(secret)-1], status: http.StatusUnauthorized},
		{name: "empty secret", authorization: "Bearer cal1." + id + ".", status: http.StatusUnauthorized},
		{name: "secret in query only", query: "?token=" + enrollment.Token, status: http.StatusBadRequest},
		{name: "secret in path", authorization: "Bearer " + enrollment.Token, path: "/" + enrollment.Token, status: http.StatusBadRequest},
		{
			name:          "encoded secret beside a malformed pair",
			authorization: "Bearer " + enrollment.Token,
			query:         "?t=cal1%2E" + id + "." + secret + "&junk=%zz",
			status:        http.StatusBadRequest,
		},
		{
			name:          "secret in query and header",
			authorization: "Bearer " + enrollment.Token,
			query:         "?access_token=" + enrollment.Token,
			status:        http.StatusBadRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := newRequest(t, http.MethodPost, base+"/v1/runs"+tc.path+tc.query)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			got := do(t, bare, req)
			if got.status != tc.status || got.code != remote.CodeUnauthenticated {
				t.Fatalf("got %d %q, want %d %q", got.status, got.code, tc.status, remote.CodeUnauthenticated)
			}
			if strings.Contains(got.body, secret) {
				t.Fatal("refusal echoes the secret")
			}
		})
	}
	if reached.Load() != 0 {
		t.Fatalf("%d unauthenticated requests reached the runtime", reached.Load())
	}
}

// pinOnly returns a TLS configuration that trusts only the runtime's
// certificate, for a client that sends exactly the headers a test chooses.
func pinOnly(t *testing.T, r *runtime) *tls.Config {
	t.Helper()
	leaf, err := x509.ParseCertificate(r.cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: leaf.DNSNames[0]}
}

func TestRevocationClosesOpenStreamsAndRefusesNewRequests(t *testing.T) {
	r := newRuntime(t)
	causes := make(chan string, 2)
	base := r.serve(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		principal, _ := remote.PrincipalFrom(req.Context())
		_, _ = fmt.Fprintln(w, "open")
		_ = http.NewResponseController(w).Flush()
		<-req.Context().Done()
		causes <- principal.Name + ": " + context.Cause(req.Context()).Error()
	}))
	phone := httpClient(t, r.pair(t, "phone"))
	laptop := httpClient(t, r.pair(t, "laptop"))

	// open starts a stream and waits until the runtime is serving it.
	open := func(resp *http.Response, err error) *bufio.Reader {
		if err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(resp.Body)
		if line, err := reader.ReadString('\n'); err != nil || line != "open\n" {
			t.Fatalf("stream start = %q, %v", line, err)
		}
		return reader
	}
	phoneResp, err := phone.Do(newRequest(t, http.MethodGet, base+"/v1/runs/1/events"))
	if err == nil {
		defer func() { _ = phoneResp.Body.Close() }()
	}
	phoneStream := open(phoneResp, err)
	laptopResp, err := laptop.Do(newRequest(t, http.MethodGet, base+"/v1/runs/1/events"))
	if err == nil {
		defer func() { _ = laptopResp.Body.Close() }()
	}
	open(laptopResp, err)
	closeLaptop := func() { _ = laptopResp.Body.Close() }

	if err := r.registry.Revoke("phone"); err != nil {
		t.Fatal(err)
	}

	// The revoked client's stream ends without the client doing anything.
	if rest, err := io.ReadAll(phoneStream); err != nil || len(rest) != 0 {
		t.Fatalf("revoked stream ended with %q, %v; want a clean end", rest, err)
	}
	if got := <-causes; got != "phone: "+remote.ErrRevoked.Error() {
		t.Fatalf("first stream to end = %q, want the phone's, revoked", got)
	}
	got := do(t, phone, newRequest(t, http.MethodGet, base+"/v1/runs/1/events"))
	if got.status != http.StatusUnauthorized || got.code != remote.CodeRevoked {
		t.Fatalf("revoked credential got %d %q, want 401 revoked", got.status, got.code)
	}

	// The other client's stream was still open: it ends only when that
	// client leaves, and its credential still works.
	closeLaptop()
	if got := <-causes; got != "laptop: "+context.Canceled.Error() {
		t.Fatalf("second stream to end = %q, want the laptop's, by its own close", got)
	}
	if err := r.registry.Revoke("phone"); err != nil {
		t.Fatalf("revoking twice: %v", err)
	}
	if err := r.registry.Revoke("tablet"); !errors.Is(err, remote.ErrUnknownClient) {
		t.Fatalf("revoking an unknown client: %v, want ErrUnknownClient", err)
	}
}

func TestCommandHeldBeforeAcceptanceIsRefusedAfterRevocation(t *testing.T) {
	r := newRuntime(t)
	received := make(chan struct{})
	proceed := make(chan struct{})
	var accepted atomic.Int32
	base := r.serve(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(received)
		<-proceed
		err := r.registry.Accept(req.Context(), func() error {
			accepted.Add(1)
			return nil
		})
		if !remote.WriteRefusal(w, err) {
			w.WriteHeader(http.StatusCreated)
		}
	}))
	client := httpClient(t, r.pair(t, "phone"))

	result := make(chan response, 1)
	go func() { result <- do(t, client, newRequest(t, http.MethodPost, base+"/v1/runs")) }()
	<-received
	if err := r.registry.Revoke("phone"); err != nil {
		t.Fatal(err)
	}
	close(proceed)

	if got := <-result; got.status != http.StatusUnauthorized || got.code != remote.CodeRevoked {
		t.Fatalf("got %d %q, want 401 revoked", got.status, got.code)
	}
	if accepted.Load() != 0 {
		t.Fatal("a command was accepted after revocation returned")
	}
}

func TestRevocationWaitsForACommandBeingAcceptedAndKeepsIt(t *testing.T) {
	r := newRuntime(t)
	committing := make(chan struct{})
	finish := make(chan struct{})
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, s)
	}
	workDone := make(chan error, 1)
	base := r.serve(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		err := r.registry.Accept(req.Context(), func() error {
			close(committing)
			<-finish
			note("accepted")
			// Accepted work belongs to the runtime, not to the request.
			work := context.WithoutCancel(req.Context())
			go func() {
				<-req.Context().Done() // outlive the revocation
				workDone <- work.Err()
			}()
			return nil
		})
		if !remote.WriteRefusal(w, err) {
			w.WriteHeader(http.StatusCreated)
		}
	}))
	client := httpClient(t, r.pair(t, "phone"))

	result := make(chan response, 1)
	go func() { result <- do(t, client, newRequest(t, http.MethodPost, base+"/v1/runs")) }()
	<-committing
	revoked := make(chan error, 1)
	go func() {
		err := r.registry.Revoke("phone")
		note("revoked")
		revoked <- err
	}()
	// Give a broken Revoke the chance to return early. A correct one is
	// still waiting whenever this ends, so the wait cannot fail the test.
	time.Sleep(50 * time.Millisecond)
	close(finish)

	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	if got := <-result; got.status != http.StatusCreated {
		t.Fatalf("command being accepted got %d (%s), want 201", got.status, got.body)
	}
	if err := <-workDone; err != nil {
		t.Fatalf("accepted work was cancelled by revocation: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, ",") != "accepted,revoked" {
		t.Fatalf("order = %v, want acceptance to finish before revocation returns", order)
	}
}

func TestRegistryStoresNoSecretAndSurvivesRestart(t *testing.T) {
	r := newRuntime(t)
	kept := r.pair(t, "laptop")
	gone := r.pair(t, "phone")
	if err := r.registry.Revoke("phone"); err != nil {
		t.Fatal(err)
	}

	stored, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	listed := fmt.Sprintf("%+v", r.registry.List())
	for _, enrollment := range []remote.Enrollment{kept, gone} {
		_, secret, _ := strings.Cut(strings.TrimPrefix(enrollment.Token, "cal1."), ".")
		if len(secret) < 43 {
			t.Fatalf("secret has %d characters, want at least 256 bits", len(secret))
		}
		if strings.Contains(string(stored), secret) || strings.Contains(listed, secret) {
			t.Fatalf("the secret of %s is stored or listed", enrollment.Name)
		}
	}
	info, err := os.Stat(r.path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("registry mode = %v, want 0600", info.Mode().Perm())
	}

	restarted, err := remote.Open(r.path)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := restarted.Authenticate(kept.Token)
	if err != nil {
		t.Fatal(err)
	}
	want := remote.Principal{ID: principal.ID, Name: "laptop"}
	if principal != want || principal.ID == "" || principal.Actor() != "client:laptop" {
		t.Fatalf("principal after restart = %+v", principal)
	}
	if _, err := restarted.Authenticate(gone.Token); !errors.Is(err, remote.ErrRevoked) {
		t.Fatalf("revoked credential after restart: %v, want ErrRevoked", err)
	}
	credentials := restarted.List()
	if len(credentials) != 2 || credentials[0].Revoked() || !credentials[1].Revoked() ||
		credentials[1].Name != "phone" {
		t.Fatalf("list after restart = %+v", credentials)
	}
}

func TestPairingRefusesReusedAndInvalidNames(t *testing.T) {
	r := newRuntime(t)
	r.pair(t, "phone")
	if err := r.registry.Revoke("phone"); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"phone", // revoked names stay taken: actors say client:phone
		"Phone",
		"",
		"two words",
		"-leading",
		"a/b",
		strings.Repeat("n", 65),
	} {
		if _, err := r.registry.Pair(name); err == nil {
			t.Errorf("Pair(%q) succeeded", name)
		}
	}
	if got := len(r.registry.List()); got != 1 {
		t.Fatalf("%d credentials after refused pairings, want 1", got)
	}
}

func TestOpenRejectsADamagedRegistry(t *testing.T) {
	for name, content := range map[string]string{
		"not json":     "{",
		"invalid name": `{"credentials":[{"id":"a","name":"a/b","verifier":"` + strings.Repeat("0", 64) + `"}]}`,
		"repeated id": `{"credentials":[{"id":"a","name":"x","verifier":"` + strings.Repeat("0", 64) +
			`"},{"id":"a","name":"y","verifier":"` + strings.Repeat("1", 64) + `"}]}`,
		"short verifier": `{"credentials":[{"id":"a","name":"x","verifier":"00"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "clients.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := remote.Open(path); err == nil {
				t.Fatal("opened a damaged registry")
			}
		})
	}
}

func TestListenRefusesPlaintextBeyondLoopback(t *testing.T) {
	r := newRuntime(t)
	// An invalid port ensures a regression cannot bind a non-loopback socket.
	for _, address := range []string{"192.0.2.1:65536", "10.0.0.1:65536", "192.168.1.2:65536", "0.0.0.0:65536", "[::]:65536", ":65536", "localhost:65536", "example.com:65536"} {
		listener, err := remote.Listen(t.Context(), address, nil)
		if err == nil {
			_ = listener.Close()
			t.Errorf("plaintext listener on %s started", address)
			continue
		}
		if !errors.Is(err, remote.ErrPlaintextRefused) {
			t.Errorf("Listen(%s) = %v, want ErrPlaintextRefused", address, err)
		}
	}
	for name, config := range map[string]*tls.Config{"plaintext": nil, "tls": remote.ServerTLS(r.cert)} {
		listener, err := remote.Listen(t.Context(), "127.0.0.1:0", config)
		if err != nil {
			t.Fatalf("%s on loopback: %v", name, err)
		}
		_ = listener.Close()
	}
}

func TestCertificateIsStableAcrossRestartsAndKeyIsPrivate(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	fingerprint := func() string {
		cert, err := remote.LoadOrCreateCertificate(certPath, keyPath)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := remote.Fingerprint(cert)
		if err != nil {
			t.Fatal(err)
		}
		return pin
	}

	first := fingerprint()
	if second := fingerprint(); second != first {
		t.Fatalf("fingerprint changed across restarts: %s then %s", first, second)
	}
	if other := newRuntime(t).fingerprint; other == first {
		t.Fatal("two runtimes share a certificate")
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v, want 0600", info.Mode().Perm())
	}

	// A lost key is reported, not papered over with a new identity.
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.LoadOrCreateCertificate(certPath, keyPath); err == nil {
		t.Fatal("a certificate without its key loaded")
	}
}
