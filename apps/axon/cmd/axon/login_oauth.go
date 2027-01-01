package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	oauthClientID        = "axon"
	deviceGrantType      = "urn:ietf:params:oauth:grant-type:device_code"
	defaultDeviceTimeout = 600
	defaultPollInterval  = 5
)

var errOAuthUnsupported = errors.New("soma server does not support OAuth login")

type oauthDeps struct {
	client      *http.Client
	openBrowser func(string) error
	hostname    func() string
	sleep       func(context.Context, time.Duration) error
}

func (d oauthDeps) httpClient() *http.Client {
	if d.client != nil {
		return d.client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (d oauthDeps) open(rawURL string) error {
	if d.openBrowser != nil {
		return d.openBrowser(rawURL)
	}
	return openBrowserURL(rawURL)
}

func (d oauthDeps) label() string {
	if d.hostname != nil {
		if h := strings.TrimSpace(d.hostname()); h != "" {
			return h
		}
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	return oauthClientID
}

func (d oauthDeps) wait(ctx context.Context, dur time.Duration) error {
	if d.sleep != nil {
		return d.sleep(ctx, dur)
	}
	return sleepContext(ctx, dur)
}

func sleepContext(ctx context.Context, dur time.Duration) error {
	t := time.NewTimer(dur)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func openBrowserURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("refusing to open non-http(s) URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL) // #nosec G204 -- http(s) URL validated above; passed as a single argument
	case "linux":
		cmd = exec.Command("xdg-open", rawURL) // #nosec G204 -- http(s) URL validated above; passed as a single argument
	default:
		return errors.New("unsupported platform")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func generatePKCE() (state, verifier, challenge string, err error) {
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return "", "", "", err
	}
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		return "", "", "", err
	}
	state = hex.EncodeToString(stateBytes)
	verifier = base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return state, verifier, challenge, nil
}

func oauthSupported(ctx context.Context, client *http.Client, baseURL string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, baseURL+"/oauth/authorize", nil)
	if err != nil {
		return false, err
	}
	probe := *client
	probe.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := probe.Do(req)
	if err != nil {
		return false, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusUnauthorized, nil
}

type oauthTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenID     string `json:"token_id"`
	User        string `json:"user"`
}

type oauthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func loginPKCE(ctx context.Context, rawURL string, out io.Writer, deps oauthDeps) (string, error) {
	baseURL := strings.TrimRight(rawURL, "/")
	client := deps.httpClient()

	supported, err := oauthSupported(ctx, client, baseURL)
	if err != nil {
		return "", errors.New("could not reach Soma server")
	}
	if !supported {
		return "", errOAuthUnsupported
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("could not start local callback listener: %w", err)
	}
	defer func() { _ = ln.Close() }()

	callbackURL := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	state, verifier, challenge, err := generatePKCE()
	if err != nil {
		return "", fmt.Errorf("could not generate PKCE parameters: %w", err)
	}

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", oauthClientID)
	q.Set("redirect_uri", callbackURL)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	q.Set("label", deps.label())
	authURL := baseURL + "/oauth/authorize?" + q.Encode()

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)
	var once sync.Once
	deliver := func(res callbackResult) {
		once.Do(func() {
			resCh <- res
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if errCode := r.URL.Query().Get("error"); errCode != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, "<!doctype html><html><body><p>Sign-in failed. You can close this tab.</p></body></html>")
			deliver(callbackResult{err: fmt.Errorf("authorization failed: %s", errCode)})
			return
		}
		gotState := r.URL.Query().Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			http.Error(w, "invalid state parameter", http.StatusBadRequest)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			http.Error(w, "missing authorization code", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "<!doctype html><html><body><p>Signed in to Axon. You can close this tab.</p></body></html>")
		deliver(callbackResult{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	_, _ = fmt.Fprintf(out, "Opening browser to sign in:\n%s\n", authURL)
	_ = deps.open(authURL)

	var code string
	select {
	case res := <-resCh:
		if res.err != nil {
			return "", res.err
		}
		code = res.code
	case <-ctx.Done():
		return "", ctx.Err()
	}

	return exchangeAuthorizationCode(ctx, client, baseURL, code, verifier, callbackURL)
}

func exchangeAuthorizationCode(ctx context.Context, client *http.Client, baseURL, code, verifier, redirectURI string) (string, error) {
	payload := struct {
		GrantType    string `json:"grant_type"`
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
		RedirectURI  string `json:"redirect_uri"`
		ClientID     string `json:"client_id"`
	}{
		GrantType:    "authorization_code",
		Code:         code,
		CodeVerifier: verifier,
		RedirectURI:  redirectURI,
		ClientID:     oauthClientID,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/oauth/token", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("could not exchange authorization code")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		var errResp oauthErrorResponse
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&errResp)
		if errResp.Error != "" {
			return "", fmt.Errorf("token exchange failed: %s", errResp.Error)
		}
		return "", fmt.Errorf("token exchange failed with status %d", resp.StatusCode)
	}

	var tok oauthTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&tok); err != nil {
		return "", errors.New("invalid token response from Soma server")
	}
	tok.AccessToken = strings.TrimSpace(tok.AccessToken)
	if tok.AccessToken == "" {
		return "", errors.New("soma server returned an empty access token")
	}
	return tok.AccessToken, nil
}

type deviceAuthorizationResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

func loginDevice(ctx context.Context, rawURL string, out io.Writer, deps oauthDeps) (string, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	baseURL := strings.TrimRight(rawURL, "/")
	client := deps.httpClient()

	reqBody, err := json.Marshal(struct {
		ClientID string `json:"client_id"`
		Label    string `json:"label"`
	}{
		ClientID: oauthClientID,
		Label:    deps.label(),
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/oauth/device", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("could not reach Soma server")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", errOAuthUnsupported
	}
	if resp.StatusCode != http.StatusOK {
		var errResp oauthErrorResponse
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&errResp)
		if errResp.Error != "" {
			return "", fmt.Errorf("device authorization failed: %s", errResp.Error)
		}
		return "", fmt.Errorf("device authorization failed with status %d", resp.StatusCode)
	}

	var dev deviceAuthorizationResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&dev); err != nil {
		return "", errors.New("invalid device authorization response from Soma server")
	}
	if dev.DeviceCode == "" || dev.UserCode == "" || dev.VerificationURI == "" {
		return "", errors.New("incomplete device authorization response from Soma server")
	}
	if dev.Interval <= 0 {
		dev.Interval = defaultPollInterval
	}
	if dev.ExpiresIn <= 0 {
		dev.ExpiresIn = defaultDeviceTimeout
	}

	_, _ = fmt.Fprintf(out, "Open %s and enter code: %s\n", dev.VerificationURI, dev.UserCode)

	pollCtx, cancel := context.WithTimeout(ctx, time.Duration(dev.ExpiresIn)*time.Second)
	defer cancel()

	interval := time.Duration(dev.Interval) * time.Second
	pollPayload, err := json.Marshal(struct {
		GrantType  string `json:"grant_type"`
		DeviceCode string `json:"device_code"`
		ClientID   string `json:"client_id"`
	}{
		GrantType:  deviceGrantType,
		DeviceCode: dev.DeviceCode,
		ClientID:   oauthClientID,
	})
	if err != nil {
		return "", err
	}

	for {
		if err := deps.wait(pollCtx, interval); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return "", errors.New("device authorization expired; try again")
			}
			return "", err
		}

		pollReq, err := http.NewRequestWithContext(pollCtx, http.MethodPost, baseURL+"/oauth/token", bytes.NewReader(pollPayload))
		if err != nil {
			return "", err
		}
		pollReq.Header.Set("Content-Type", "application/json")

		pollResp, err := client.Do(pollReq)
		if err != nil {
			if pollCtx.Err() != nil {
				if errors.Is(pollCtx.Err(), context.DeadlineExceeded) {
					return "", errors.New("device authorization expired; try again")
				}
				return "", pollCtx.Err()
			}
			return "", errors.New("could not poll Soma server for device authorization")
		}

		switch pollResp.StatusCode {
		case http.StatusOK:
			var tok oauthTokenResponse
			err := json.NewDecoder(io.LimitReader(pollResp.Body, 64*1024)).Decode(&tok)
			_ = pollResp.Body.Close()
			if err != nil {
				return "", errors.New("invalid token response from Soma server")
			}
			tok.AccessToken = strings.TrimSpace(tok.AccessToken)
			if tok.AccessToken == "" {
				return "", errors.New("soma server returned an empty access token")
			}
			return tok.AccessToken, nil

		case http.StatusBadRequest:
			var errResp oauthErrorResponse
			_ = json.NewDecoder(io.LimitReader(pollResp.Body, 4096)).Decode(&errResp)
			_ = pollResp.Body.Close()
			switch errResp.Error {
			case "authorization_pending":
				continue
			case "slow_down":
				interval += 5 * time.Second
				continue
			case "expired_token":
				return "", errors.New("device authorization expired; try again")
			case "access_denied":
				return "", errors.New("device authorization was denied")
			default:
				if errResp.Error != "" {
					return "", fmt.Errorf("device authorization failed: %s", errResp.Error)
				}
				return "", errors.New("device authorization failed")
			}

		default:
			_, _ = io.Copy(io.Discard, pollResp.Body)
			_ = pollResp.Body.Close()
			return "", fmt.Errorf("device authorization failed with status %d", pollResp.StatusCode)
		}
	}
}
