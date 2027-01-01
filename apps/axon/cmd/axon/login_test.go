package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestLoginArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want loginOpts
	}{
		{
			args: []string{"--model", "p/m", "http://soma"},
			want: loginOpts{url: "http://soma", model: "p/m"},
		},
		{
			args: []string{"http://soma", "--model=p/m"},
			want: loginOpts{url: "http://soma", model: "p/m"},
		},
		{
			args: []string{"http://soma", "--token=secret"},
			want: loginOpts{url: "http://soma", token: "secret"},
		},
		{
			args: []string{"--token", "secret", "http://soma", "--model", "p/m"},
			want: loginOpts{url: "http://soma", token: "secret", model: "p/m"},
		},
		{
			args: []string{"--device", "http://soma"},
			want: loginOpts{url: "http://soma", device: true},
		},
		{
			args: []string{"http://soma", "--device", "--model=p/m"},
			want: loginOpts{url: "http://soma", device: true, model: "p/m"},
		},
	} {
		got, ok := parseLoginArgs(tc.args)
		if !ok || got != tc.want {
			t.Errorf("parseLoginArgs(%q) = (%+v, %v), want (%+v, true)", tc.args, got, ok, tc.want)
		}
	}
	for _, args := range [][]string{
		nil,
		{"http://soma", "secret"},
		{"--model", "p/m"},
		{"--model=", "http://soma"},
		{"--token=", "http://soma"},
		{"--device", "--token", "secret", "http://soma"},
		{"--unknown", "http://soma"},
	} {
		if _, ok := parseLoginArgs(args); ok {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestLoginSelectModel(t *testing.T) {
	models := []string{"first/token-value", "second/model"}
	for _, input := range []string{"2\n", "0\n", "3\n", "no\n", ""} {
		var out bytes.Buffer
		got, err := selectLoginModel(strings.NewReader(input), &out, models, "token-value")
		if input == "2\n" {
			if err != nil || got != models[1] || !strings.Contains(out.String(), "second/model") {
				t.Fatal("did not offer and select the second model")
			}
		} else if err == nil {
			t.Errorf("accepted selection %q", input)
		}
		if strings.Contains(out.String(), "token-value") {
			t.Fatal("selection printed token")
		}
	}
}

func TestLoginNoninteractive(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	const secret = "private-test-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized: "+r.Header.Get("Authorization"), http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["test"]}`)
		case "/v1/info":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"m"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	for _, tc := range []struct{ name, envToken, flagToken, model string }{
		{"success env", secret, "", "test/m"},
		{"success flag", "", secret, "test/m"},
		{"unknown model", secret, "", "test/other"},
		{"missing model", secret, "", ""},
		{"unauthorized", "wrong-private-token", "", "test/m"},
		{"missing token", "", "", "test/m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("AXON_HOME", root)
			t.Setenv("SOMA_TOKEN", tc.envToken)
			path := filepath.Join(root, "connection.json")
			const previous = `{"url":"https://previous.invalid"}`
			if err := os.WriteFile(path, []byte(previous), 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err := login(context.Background(), loginOpts{
				url:   srv.URL,
				model: tc.model,
				token: tc.flagToken,
			}, in, &out, oauthDeps{})
			tok := tc.flagToken
			if tok == "" {
				tok = tc.envToken
			}
			if tok != "" && strings.Contains(out.String()+fmt.Sprint(err), tok) {
				t.Fatal("login exposed token")
			}
			if strings.HasPrefix(tc.name, "success") {
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := config.Load()
				if err != nil || cfg.Settings.DefaultModel != tc.model {
					t.Fatal("login did not save selected model")
				}
			} else {
				if err == nil {
					t.Fatal("unexpected success")
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != previous {
					t.Fatal("failed login changed the saved connection")
				}
			}
		})
	}
}

func TestLoginPKCE(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	const (
		authCode    = "test-auth-code-123"
		accessToken = "soma-pkce-access-token-secret"
	)

	var (
		recordedChallenge string
		recordedRedirect  string
		tokenExchanged    atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize":
			w.WriteHeader(http.StatusOK)
			return
		case "/oauth/token":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var body struct {
				GrantType    string `json:"grant_type"`
				Code         string `json:"code"`
				CodeVerifier string `json:"code_verifier"`
				RedirectURI  string `json:"redirect_uri"`
				ClientID     string `json:"client_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if body.GrantType != "authorization_code" || body.ClientID != "axon" || body.Code != authCode || body.RedirectURI != recordedRedirect {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256([]byte(body.CodeVerifier))
			gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
			if gotChallenge != recordedChallenge {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			tokenExchanged.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_id":"tok_1","user":"alice"}`, accessToken)
			return
		}

		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.Header.Get("Authorization") != "Bearer "+accessToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["test"]}`)
		case "/v1/info":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"m"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	t.Setenv("SOMA_TOKEN", "")

	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()

	browserErrCh := make(chan error, 1)
	deps := oauthDeps{
		hostname: func() string { return "test-host" },
		openBrowser: func(rawAuthURL string) error {
			go func() {
				u, err := url.Parse(rawAuthURL)
				if err != nil {
					browserErrCh <- err
					return
				}
				q := u.Query()
				if q.Get("response_type") != "code" {
					browserErrCh <- fmt.Errorf("unexpected response_type: %q", q.Get("response_type"))
					return
				}
				if q.Get("client_id") != "axon" {
					browserErrCh <- fmt.Errorf("unexpected client_id: %q", q.Get("client_id"))
					return
				}
				if q.Get("code_challenge_method") != "S256" {
					browserErrCh <- fmt.Errorf("unexpected code_challenge_method: %q", q.Get("code_challenge_method"))
					return
				}
				if q.Get("label") != "test-host" {
					browserErrCh <- fmt.Errorf("unexpected label: %q", q.Get("label"))
					return
				}
				state := q.Get("state")
				if len(state) != 32 {
					browserErrCh <- fmt.Errorf("unexpected state length: %d", len(state))
					return
				}
				recordedChallenge = q.Get("code_challenge")
				recordedRedirect = q.Get("redirect_uri")
				if recordedChallenge == "" || !strings.HasPrefix(recordedRedirect, "http://127.0.0.1:") || !strings.HasSuffix(recordedRedirect, "/callback") {
					browserErrCh <- fmt.Errorf("invalid challenge/redirect: %q / %q", recordedChallenge, recordedRedirect)
					return
				}

				// 1. Verify state mismatch is rejected with HTTP 400.
				badResp, err := http.Get(recordedRedirect + "?state=wrong-state&code=bad-code")
				if err != nil {
					browserErrCh <- fmt.Errorf("bad state callback request failed: %w", err)
					return
				}
				_, _ = io.Copy(io.Discard, badResp.Body)
				_ = badResp.Body.Close()
				if badResp.StatusCode != http.StatusBadRequest {
					browserErrCh <- fmt.Errorf("expected 400 on state mismatch, got %d", badResp.StatusCode)
					return
				}

				// 2. Send valid callback with matching state.
				okResp, err := http.Get(recordedRedirect + "?state=" + url.QueryEscape(state) + "&code=" + url.QueryEscape(authCode))
				if err != nil {
					browserErrCh <- fmt.Errorf("valid callback request failed: %w", err)
					return
				}
				bodyBytes, _ := io.ReadAll(okResp.Body)
				_ = okResp.Body.Close()
				if okResp.StatusCode != http.StatusOK {
					browserErrCh <- fmt.Errorf("expected 200 on valid callback, got %d", okResp.StatusCode)
					return
				}
				if !strings.Contains(string(bodyBytes), "Signed in to Axon. You can close this tab.") {
					browserErrCh <- fmt.Errorf("unexpected callback HTML: %q", string(bodyBytes))
					return
				}
				browserErrCh <- nil
			}()
			return nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var out bytes.Buffer
	if err := login(ctx, loginOpts{url: srv.URL, model: "test/m"}, in, &out, deps); err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if err := <-browserErrCh; err != nil {
		t.Fatalf("browser simulation failed: %v", err)
	}
	if !tokenExchanged.Load() {
		t.Fatal("token endpoint was not called")
	}
	if strings.Contains(out.String(), accessToken) {
		t.Fatal("login output leaked access token")
	}

	connPath := filepath.Join(root, "connection.json")
	info, err := os.Stat(connPath)
	if err != nil {
		t.Fatalf("connection.json missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("connection.json permissions = %#o, want 0600", perm)
	}
	raw, err := os.ReadFile(connPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		URL          string `json:"url"`
		Token        string `json:"token"`
		DefaultModel string `json:"defaultModel"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.URL != srv.URL || saved.Token != accessToken || saved.DefaultModel != "test/m" {
		t.Fatalf("unexpected saved connection: %+v", saved)
	}
}

func TestLoginDevice(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	const (
		deviceCode      = "dev-code-xyz"
		userCode        = "ABCD-1234"
		verificationURI = "https://soma.example/device"
		accessToken     = "soma-device-access-token-secret"
	)

	var polls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/device":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var body struct {
				ClientID string `json:"client_id"`
				Label    string `json:"label"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if body.ClientID != "axon" || body.Label != "ssh-box" {
				http.Error(w, `{"error":"invalid_client"}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"device_code":%q,"user_code":%q,"verification_uri":%q,"expires_in":60,"interval":1}`, deviceCode, userCode, verificationURI)
			return

		case "/oauth/token":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var body struct {
				GrantType  string `json:"grant_type"`
				DeviceCode string `json:"device_code"`
				ClientID   string `json:"client_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if body.GrantType != deviceGrantType || body.DeviceCode != deviceCode || body.ClientID != "axon" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			n := polls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n < 3 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"error":"authorization_pending"}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_id":"tok_2","user":"bob"}`, accessToken)
			return
		}

		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.Header.Get("Authorization") != "Bearer "+accessToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["test"]}`)
		case "/v1/info":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"m"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	t.Setenv("SOMA_TOKEN", "")

	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()

	deps := oauthDeps{
		hostname: func() string { return "ssh-box" },
		sleep:    func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var out bytes.Buffer
	if err := login(ctx, loginOpts{url: srv.URL, model: "test/m", device: true}, in, &out, deps); err != nil {
		t.Fatalf("device login failed: %v", err)
	}
	if polls.Load() != 3 {
		t.Fatalf("expected 3 token polls, got %d", polls.Load())
	}
	wantPrompt := fmt.Sprintf("Open %s and enter code: %s", verificationURI, userCode)
	if !strings.Contains(out.String(), wantPrompt) {
		t.Fatalf("output missing device prompt %q:\n%s", wantPrompt, out.String())
	}
	if strings.Contains(out.String(), accessToken) {
		t.Fatal("device login output leaked access token")
	}

	connPath := filepath.Join(root, "connection.json")
	info, err := os.Stat(connPath)
	if err != nil {
		t.Fatalf("connection.json missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("connection.json permissions = %#o, want 0600", perm)
	}
	raw, err := os.ReadFile(connPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		URL          string `json:"url"`
		Token        string `json:"token"`
		DefaultModel string `json:"defaultModel"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.URL != srv.URL || saved.Token != accessToken || saved.DefaultModel != "test/m" {
		t.Fatalf("unexpected saved connection: %+v", saved)
	}
}
