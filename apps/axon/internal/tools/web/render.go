package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type renderedResponse struct {
	Success bool   `json:"success"`
	Result  string `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Meta struct {
		FinalURL string `json:"finalUrl"`
		Status   int    `json:"status"`
	} `json:"meta"`
}

// fetchRenderedPage owns the remote render, including credentials, its deadline,
// and its cache namespace. No request or timer exists until rendering is called.
func fetchRenderedPage(ctx context.Context, u *url.URL) (page, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	account := strings.TrimSpace(os.Getenv("AXON_KITESURF_ACCOUNT_ID"))
	token := strings.TrimSpace(os.Getenv("AXON_KITESURF_API_TOKEN"))
	if account == "" || token == "" {
		return page{}, fmt.Errorf("kitesurf rendering requires both AXON_KITESURF_ACCOUNT_ID and AXON_KITESURF_API_TOKEN")
	}
	if ctx.Err() != nil {
		return page{}, fmt.Errorf("cancelled")
	}
	// Unlike direct HTTP, page JavaScript can use the fragment as a route.
	cacheKey := "render:" + account + ":" + u.String()
	if p, ok := cache.get(cacheKey); ok {
		return p, nil
	}

	tctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		"url": u.String(),
		"gotoOptions": map[string]any{
			"waitUntil": "networkidle2",
			"timeout":   fetchTimeout.Milliseconds(),
		},
	})
	if err != nil {
		return page{}, fmt.Errorf("could not prepare the kitesurf request")
	}
	// The credential destination is fixed, never taken from an environment
	// variable or the target page. Tests replace the HTTP transport, not this URL.
	endpoint := "https://api.cloudflare.com/client/v4/accounts/" + url.PathEscape(account) + "/browser-rendering/content?browser=kitesurf"
	req, err := http.NewRequestWithContext(tctx, http.MethodPost, endpoint, bytes.NewReader(body)) // #nosec G704 -- host is fixed to api.cloudflare.com; only account ID is path-escaped
	if err != nil {
		return page{}, fmt.Errorf("could not prepare the kitesurf request")
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req) // #nosec G704 -- host is fixed to api.cloudflare.com; only account ID is path-escaped
	if err != nil {
		err = requestError(ctx, tctx, fetchTimeout, err)
		return page{}, fmt.Errorf("kitesurf: %s", strings.ReplaceAll(err.Error(), token, "[redacted]"))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > maxBodyBytes {
		return page{}, fmt.Errorf("kitesurf response exceeds %d MB", maxBodyBytes/1_000_000)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		err = requestError(ctx, tctx, fetchTimeout, err)
		return page{}, fmt.Errorf("kitesurf: %s", strings.ReplaceAll(err.Error(), token, "[redacted]"))
	}
	if len(body) > maxBodyBytes {
		return page{}, fmt.Errorf("kitesurf response exceeds %d MB", maxBodyBytes/1_000_000)
	}

	var rendered renderedResponse
	decodeErr := json.Unmarshal(body, &rendered)
	if resp.StatusCode < 200 || resp.StatusCode > 299 || (decodeErr == nil && !rendered.Success) {
		reason := "Kitesurf could not render the page"
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			reason = fmt.Sprintf("Kitesurf returned status %d", resp.StatusCode)
		}
		if len(rendered.Errors) > 0 {
			e := rendered.Errors[0]
			message := strings.ReplaceAll(e.Message, token, "[redacted]")
			reason += fmt.Sprintf(" (%d: %s)", e.Code, cutBytes(message, 1000))
		}
		return page{}, fmt.Errorf("%s", reason)
	}
	if decodeErr != nil {
		return page{}, fmt.Errorf("kitesurf returned an unexpected response; expected JSON with rendered HTML in result")
	}
	if rendered.Result == "" {
		return page{}, fmt.Errorf("kitesurf returned no rendered HTML")
	}
	if rendered.Meta.Status != 0 && (rendered.Meta.Status < 200 || rendered.Meta.Status > 299) {
		return page{}, statusError(u.String(), rendered.Meta.Status)
	}
	final := u
	if rendered.Meta.FinalURL != "" {
		final, err = url.Parse(rendered.Meta.FinalURL)
		if err != nil || !isHTTP(final) {
			return page{}, fmt.Errorf("kitesurf returned an invalid final URL")
		}
	}
	title, text := HTMLToMarkdown(rendered.Result, final.String())
	if tctx.Err() != nil {
		return page{}, requestError(ctx, tctx, fetchTimeout, tctx.Err())
	}
	if text == "" {
		return page{}, fmt.Errorf("kitesurf rendered the page, but it has no readable text")
	}
	if title == "" {
		title = final.Hostname()
	}
	p := page{url: final.String(), title: title, text: text, rendered: true}
	cache.put(cacheKey, p)
	return p, nil
}
