package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

const kitesurfTestToken = "test-kitesurf-secret"

type kitesurfTransport func(*http.Request) (*http.Response, error)

func (f kitesurfTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func kitesurfSetup(t *testing.T, transport kitesurfTransport) {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("AXON_KITESURF_ACCOUNT_ID", "test-account")
	t.Setenv("AXON_KITESURF_API_TOKEN", kitesurfTestToken)
	oldClient, oldCache := client, cache
	copyClient := *client // Keep the production redirect policy.
	copyClient.Transport = transport
	client, cache = &copyClient, &pageCache{pages: map[string]page{}}
	t.Cleanup(func() { client, cache = oldClient, oldCache })
}

func kitesurfReply(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: r}
}

func kitesurfHTML(html, final string) string {
	payload := map[string]any{"success": true, "result": html}
	if final != "" {
		payload["meta"] = map[string]string{"finalUrl": final}
	}
	body, _ := json.Marshal(payload)
	return string(body)
}

func kitesurfRun(ctx context.Context, t *testing.T, args string) (string, bool) {
	t.Helper()
	r := (fetchTool{}).Run(ctx, core.ToolEnv{}, json.RawMessage(args))
	if len(r.Blocks) != 1 || r.Blocks[0].Type != core.BlockText {
		t.Fatalf("expected one text block, got %+v", r)
	}
	return r.Blocks[0].Text, r.IsError
}

func TestKitesurfRequestAndMarkdown(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	var schema struct {
		Properties map[string]struct{ Type string } `json:"properties"`
	}
	if err := json.Unmarshal((fetchTool{}).Spec().Schema, &schema); err != nil || schema.Properties["render"].Type != "boolean" {
		t.Fatalf("render must be declared as a boolean tool argument: %+v, %v", schema, err)
	}
	const address = "http://localhost/original/start?mode=js"
	for _, tc := range []struct{ name, titleHTML, final, title, source, link string }{
		{"final URL", "<title>Rendered &amp; Ready</title>", "https://localhost/moved/final", "Rendered & Ready", "https://localhost/moved/final", "https://localhost/moved/next"},
		{"original URL and hostname title", "", "", "localhost", address, "http://localhost/original/next"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			started := time.Now()
			var requestCtx context.Context
			kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				requestCtx = r.Context()
				if r.Method != http.MethodPost || r.URL.String() != "https://api.cloudflare.com/client/v4/accounts/test-account/browser-rendering/content?browser=kitesurf" {
					t.Errorf("unexpected render destination: %s %s", r.Method, r.URL)
				}
				if r.Header.Get("Authorization") != "Bearer "+kitesurfTestToken || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("unexpected request headers: %v", r.Header)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				var payload struct {
					URL         string `json:"url"`
					GotoOptions struct {
						WaitUntil string `json:"waitUntil"`
						Timeout   int    `json:"timeout"`
					} `json:"gotoOptions"`
				}
				if err := json.Unmarshal(body, &payload); err != nil || payload.URL != address || payload.GotoOptions.WaitUntil != "networkidle2" || payload.GotoOptions.Timeout != 30000 {
					t.Errorf("wrong render payload: %s (decode: %v)", body, err)
				}
				if strings.Contains(string(body)+r.URL.String(), kitesurfTestToken) {
					t.Error("credential escaped the Authorization header")
				}
				if deadline, ok := r.Context().Deadline(); !ok || deadline.Before(started.Add(30*time.Second)) || deadline.After(time.Now().Add(30*time.Second)) {
					t.Errorf("request must have a 30-second context deadline: %v, %v", deadline, ok)
				}
				return kitesurfReply(r, 200, kitesurfHTML(tc.titleHTML+`<p><strong>Loaded</strong> <a href="next">Next</a></p>`, tc.final)), nil
			})
			text, failed := kitesurfRun(context.Background(), t, `{"url":"`+address+`","render":true}`)
			want := "# " + tc.title + "\n\nSource: " + tc.source + "\n\n**Loaded** [Next](" + tc.link + ")"
			if failed || text != want || calls != 1 {
				t.Fatalf("got %q (error=%v, calls=%d), want %q", text, failed, calls, want)
			}
			if requestCtx == nil || requestCtx.Err() != context.Canceled {
				t.Error("successful fetch left its request context/deadline timer active")
			}
		})
	}
}

func TestKitesurfRequiresExplicitConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, account, token string }{
		{"both missing", "", ""}, {"account missing", "", kitesurfTestToken},
		{"token missing", "test-account", ""}, {"whitespace", " \t", " \n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			kitesurfSetup(t, func(_ *http.Request) (*http.Response, error) {
				calls++
				return nil, fmt.Errorf("unexpected network request")
			})
			t.Setenv("AXON_KITESURF_ACCOUNT_ID", tc.account)
			t.Setenv("AXON_KITESURF_API_TOKEN", tc.token)
			text, failed := kitesurfRun(context.Background(), t, `{"url":"http://localhost/page","render":true}`)
			if !failed || calls != 0 || !strings.Contains(text, "AXON_KITESURF_ACCOUNT_ID") || !strings.Contains(text, "AXON_KITESURF_API_TOKEN") || strings.Contains(text, kitesurfTestToken) {
				t.Fatalf("configuration error = %q, IsError=%v, requests=%d", text, failed, calls)
			}
		})
	}
}

func TestKitesurfDirectModesNeverRender(t *testing.T) {
	for _, option := range []string{"", `,"render":false`} {
		for _, tc := range []struct {
			name, body, want string
			status           int
		}{
			{"readable", "<title>Direct</title><p>Direct text</p>", "# Direct\n\nSource: http://localhost/page\n\nDirect text", 200},
			{"blocked", "denied", "status 403", 403},
			{"JavaScript only", "<script>loadContent()</script>", "no readable text", 200},
		} {
			t.Run(tc.name+option, func(t *testing.T) {
				calls := 0
				kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != http.MethodGet || r.URL.String() != "http://localhost/page" || r.Header.Get("Authorization") != "" {
						t.Errorf("direct fetch contacted wrong destination or sent credentials: %s %s", r.Method, r.URL)
					}
					resp := kitesurfReply(r, tc.status, tc.body)
					resp.Header.Set("Content-Type", "text/html")
					return resp, nil
				})
				if option != "" {
					t.Setenv("AXON_KITESURF_ACCOUNT_ID", "")
					t.Setenv("AXON_KITESURF_API_TOKEN", "")
				}
				text, failed := kitesurfRun(context.Background(), t, `{"url":"http://localhost/page"`+option+`}`)
				if failed || calls != 1 || !strings.Contains(text, tc.want) {
					t.Fatalf("direct result = %q, IsError=%v, requests=%d", text, failed, calls)
				}
			})
		}
	}
}

func TestKitesurfCacheSeparatesModesAndAccounts(t *testing.T) {
	gets, posts := 0, 0
	kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			gets++
			resp := kitesurfReply(r, 200, "Direct text")
			resp.Header.Set("Content-Type", "text/plain")
			return resp, nil
		}
		posts++
		html := "<p>Account A</p>"
		if strings.Contains(r.URL.Path, "/other-account/") {
			html = "<p>Account B</p>"
		}
		return kitesurfReply(r, 200, kitesurfHTML(html, "")), nil
	})
	for _, tc := range []struct {
		account  string
		rendered bool
		want     string
	}{
		{"test-account", false, "Direct text"}, {"test-account", true, "Account A"},
		{"test-account", false, "Direct text"}, {"test-account", true, "Account A"},
		{"other-account", true, "Account B"}, {"test-account", true, "Account A"},
	} {
		t.Setenv("AXON_KITESURF_ACCOUNT_ID", tc.account)
		p, err := fetchPage(context.Background(), "http://localhost/page", tc.rendered)
		if err != nil || p.text != tc.want || p.rendered != tc.rendered {
			t.Fatalf("account=%s render=%v: page=%+v, err=%v", tc.account, tc.rendered, p, err)
		}
	}
	if gets != 1 || posts != 2 {
		t.Fatalf("cache requests: GET=%d, POST=%d; want 1, 2", gets, posts)
	}
}

func TestKitesurfCachePreservesJavaScriptRoutes(t *testing.T) {
	calls := 0
	kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var payload struct{ URL string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		return kitesurfReply(r, 200, kitesurfHTML("<p>"+payload.URL+"</p>", "")), nil
	})
	for _, fragment := range []string{"first", "second", "first"} {
		address := "http://localhost/app#" + fragment
		p, err := fetchPage(context.Background(), address, true)
		if err != nil || p.text != address {
			t.Fatalf("hash route %q: page=%+v, error=%v", fragment, p, err)
		}
	}
	if calls != 2 {
		t.Fatalf("expected one render per distinct JavaScript hash route, got %d", calls)
	}
}

func TestKitesurfFailuresAreToolErrorsAndNotCached(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, tc := range []struct {
		name, body, want string
		status           int
		transportError   bool
	}{
		{"provider", `{"success":false,"errors":[{"code":1001,"message":"rejected ` + kitesurfTestToken + `"}]}`, "1001", 200, false},
		{"malformed JSON", "not JSON " + kitesurfTestToken, "unexpected response", 200, false},
		{"malformed result", `{"success":true,"result":{}}`, "unexpected response", 200, false},
		{"missing success", `{"result":"<p>content</p>"}`, "could not render", 200, false},
		{"missing HTML", `{"success":true}`, "no rendered HTML", 200, false},
		{"empty page", `{"success":true,"result":"<script>load()</script>"}`, "no readable text", 200, false},
		{"origin error", `{"success":true,"result":"<p>not found</p>","meta":{"status":404}}`, "status 404", 200, false},
		{"invalid final URL", `{"success":true,"result":"<p>content</p>","meta":{"finalUrl":"file:///tmp/page"}}`, "invalid final URL", 200, false},
		{"HTTP", "denied " + kitesurfTestToken, "status 429", 429, false},
		{"transport", "", "transport failed", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.Host != "api.cloudflare.com" {
					t.Errorf("unexpected fallback request: %s %s", r.Method, r.URL)
				}
				if calls >= 3 {
					return kitesurfReply(r, 200, kitesurfHTML("<p>Recovered</p>", "")), nil
				}
				if tc.transportError {
					return nil, fmt.Errorf("transport failed: %s", kitesurfTestToken)
				}
				return kitesurfReply(r, tc.status, tc.body), nil
			})
			for attempt := 1; attempt <= 2; attempt++ {
				text, failed := kitesurfRun(context.Background(), t, `{"url":"http://localhost/page","render":true}`)
				if !failed || !strings.Contains(text, tc.want) || strings.Contains(text, kitesurfTestToken) || calls != attempt {
					t.Fatalf("attempt %d: %q, IsError=%v, requests=%d", attempt, text, failed, calls)
				}
			}
			for range 2 {
				text, failed := kitesurfRun(context.Background(), t, `{"url":"http://localhost/page","render":true}`)
				if failed || !strings.Contains(text, "Recovered") || calls != 3 {
					t.Fatalf("recovery: %q, IsError=%v, requests=%d", text, failed, calls)
				}
			}
		})
	}
}

func TestKitesurfCancellationReachesRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		cancel()
		if r.Context().Err() != context.Canceled {
			t.Error("parent cancellation did not reach request context")
		}
		return nil, context.Canceled
	})
	text, failed := kitesurfRun(ctx, t, `{"url":"http://localhost/page","render":true}`)
	if !failed || calls != 1 || !strings.Contains(text, "cancelled") {
		t.Fatalf("cancelled render: %q, IsError=%v, requests=%d", text, failed, calls)
	}
}

func TestKitesurfResponseBodyLimit(t *testing.T) {
	for _, knownLength := range []bool{true, false} {
		t.Run(fmt.Sprintf("knownLength=%v", knownLength), func(t *testing.T) {
			calls := 0
			kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				resp := kitesurfReply(r, 200, kitesurfHTML("<p>"+strings.Repeat("x", maxBodyBytes)+"</p>", ""))
				if !knownLength {
					resp.ContentLength, resp.TransferEncoding = -1, []string{"chunked"}
				}
				return resp, nil
			})
			text, failed := kitesurfRun(context.Background(), t, `{"url":"http://localhost/page","render":true}`)
			if !failed || calls != 1 || !strings.Contains(text, "exceeds") {
				t.Fatalf("oversized render: %.300s, IsError=%v, requests=%d", text, failed, calls)
			}
		})
	}
}

func TestKitesurfBatchOrderingPartialErrorAndContinuation(t *testing.T) {
	var html strings.Builder
	html.WriteString("<pre>")
	for i := 1; i <= 1100; i++ {
		fmt.Fprintf(&html, "line-%04d\n", i)
	}
	html.WriteString("</pre>")
	var mu sync.Mutex
	calls := map[string]int{}
	kitesurfSetup(t, func(r *http.Request) (*http.Response, error) {
		var payload struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		mu.Lock()
		calls[payload.URL]++
		mu.Unlock()
		switch payload.URL {
		case "http://localhost/long":
			return kitesurfReply(r, 200, kitesurfHTML(html.String(), "http://localhost/redirected/long")), nil
		case "http://localhost/bad":
			return kitesurfReply(r, 200, `{"success":false,"errors":[{"code":1002,"message":"batch failure"}]}`), nil
		case "http://localhost/last":
			return kitesurfReply(r, 200, kitesurfHTML("<p>Last page</p>", "")), nil
		default:
			return nil, fmt.Errorf("unexpected requested URL %q", payload.URL)
		}
	})
	text, failed := kitesurfRun(context.Background(), t, `{"urls":["http://localhost/long","http://localhost/bad","http://localhost/last"],"render":true}`)
	sections := strings.Split(text, "\n\n---\n\n")
	if !failed || len(sections) != 3 || !strings.Contains(sections[0], "Source: http://localhost/redirected/long") || !strings.Contains(sections[1], "Could not fetch http://localhost/bad:") || !strings.Contains(sections[1], "batch failure") || !strings.Contains(sections[2], "Last page") {
		t.Fatalf("batch order/partial error: %.300s, IsError=%v", text, failed)
	}
	match := regexp.MustCompile(`offset ([0-9]+) to continue`).FindStringSubmatch(sections[0])
	if len(match) != 2 || !strings.Contains(sections[0], "render: true") || !strings.Contains(sections[0], "original url") || !strings.Contains(sections[0], "line-0001") || strings.Contains(sections[0], "line-1100") || strings.Count(sections[0], "line-") > 2000/3 {
		t.Fatal("batch truncation must retain render:true and an offset for the original URL")
	}
	text, failed = kitesurfRun(context.Background(), t, fmt.Sprintf(`{"url":"http://localhost/long","render":true,"offset":%s}`, match[1]))
	if failed || !strings.Contains(text, "line-1100") || strings.Contains(text, "line-0001") || strings.Contains(text, "Showing lines") || !strings.Contains(text, "Source: http://localhost/redirected/long") {
		t.Fatalf("offset continuation: %.300s, IsError=%v", text, failed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 || calls["http://localhost/long"] != 1 || calls["http://localhost/bad"] != 1 || calls["http://localhost/last"] != 1 {
		t.Fatalf("batch/continuation fetched unexpected pages: %v", calls)
	}
}
