package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	userAgent    = "Mozilla/5.0 (compatible; axon)"
	maxBodyBytes = 5_000_000
)

// SearchURL is the endpoint for HTML search; the other URLs are GitHub endpoints.
var (
	SearchURL    = "https://html.duckduckgo.com/html/"
	GitHubRawURL = "https://raw.githubusercontent.com"
	GitHubAPIURL = "https://api.github.com"
)

// A request never keeps an idle connection, so nothing in the process holds a
// timer once a tool call has returned.
var client = &http.Client{
	Transport: func() *http.Transport {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.DisableKeepAlives = true
		return t
	}(),
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		req.Header.Del("Authorization")
		return nil
	},
}

type response struct {
	status int
	header http.Header
	body   []byte
	final  *url.URL
}

// get sends one GET. The body is read, up to maxBodyBytes, only for a 2xx
// status. The timeout covers the whole exchange and exists only while it runs.
// A non-empty token is sent as a bearer token on this request alone.
func get(ctx context.Context, rawURL string, headers map[string]string, token string, timeout time.Duration) (*response, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestError(ctx, tctx, timeout, err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := &response{status: resp.StatusCode, header: resp.Header, final: resp.Request.URL}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return out, nil
	}
	if resp.ContentLength > maxBodyBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", rawURL, maxBodyBytes/1_000_000)
	}
	out.body, err = io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, requestError(ctx, tctx, timeout, err)
	}
	return out, nil
}

func requestError(ctx, tctx context.Context, timeout time.Duration, err error) error {
	switch {
	case ctx.Err() != nil:
		return errors.New("cancelled")
	case tctx.Err() != nil:
		return fmt.Errorf("timed out after %d seconds", int(timeout.Seconds()))
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	return err
}

func isHTTP(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && strings.TrimSpace(u.Host) != ""
}
