package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tools/web"
)

func TestWebHelpPrintsUsageToStdout(t *testing.T) {
	for _, tc := range []struct{ name, flag, syntax string }{
		{"search", "--help", "[--limit N] QUERY [QUERY...]"},
		{"fetch", "-h", "[--render] [--offset N] URL [URL...]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := webCommand(tc.name, []string{tc.flag}, &stdout, &stderr)
			if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "usage: axon "+tc.name+" "+tc.syntax) {
				t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
			}
		})
	}
}

func TestWebUsageErrorsLeaveStdoutEmpty(t *testing.T) {
	for _, tc := range []struct {
		label, command string
		args           []string
		message        string
	}{
		{"no query", "search", nil, "at least one query"},
		{"blank query", "search", []string{" "}, "query must not be empty"},
		{"limit out of range", "search", []string{"--limit=21", "irrelevant"}, "--limit must be between 1 and 20"},
		{"unknown flag", "search", []string{"--unknown"}, "flag provided but not defined"},
		{"no URL", "fetch", nil, "at least one URL"},
		{"offset zero", "fetch", []string{"--offset", "0", "http://localhost"}, "offset: must be at least 1"},
		{"too many URLs", "fetch", strings.Fields(strings.Repeat("http://localhost ", 11)), "pass at most 10"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := webCommand(tc.command, tc.args, &stdout, &stderr)
			if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.message) {
				t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
			}
		})
	}
}

func TestWebSearchKeepsSeparateQueriesAndLimitsEach(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("q")
		if query != "two words" && query != "another query" {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		const body = `<div class="result organic"><a class="result__a" href="http://localhost/one">Result for %s</a></div>
<div class="result organic"><a class="result__a" href="http://localhost/two">Extra result</a></div>`
		_, _ = fmt.Fprintf(w, body, query)
	}))
	defer srv.Close()
	original := web.SearchURL
	web.SearchURL = srv.URL
	t.Cleanup(func() { web.SearchURL = original })

	var stdout, stderr bytes.Buffer
	code := webCommand("search", []string{"--limit", "1", "two words", "another query"}, &stdout, &stderr)
	out := stdout.String()
	first := strings.Index(out, "Result for two words")
	second := strings.Index(out, "Result for another query")
	if code != 0 || stderr.Len() != 0 || first < 0 || second <= first || strings.Contains(out, "Extra result") {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
	}
}

func TestWebFetchAppliesOffsetToEveryPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "skipped line\nbody for %s", r.URL.Path)
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	code := webCommand("fetch", []string{"--offset=2", srv.URL + "/a", srv.URL + "/b"}, &stdout, &stderr)
	sections := strings.Split(stdout.String(), "\n\n---\n\n")
	if code != 0 || stderr.Len() != 0 || len(sections) != 2 || !strings.Contains(sections[0], "body for /a") || !strings.Contains(sections[1], "body for /b") || strings.Contains(stdout.String(), "skipped line") {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
	}
}

func TestWebFetchReportsTheNextOffsetWhenTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("body line\n", 2000)+"last line")
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	code := webCommand("fetch", []string{srv.URL}, &stdout, &stderr)
	out := stdout.String()
	if code != 0 || stderr.Len() != 0 || strings.Contains(out, "last line") || !strings.Contains(out, "axon fetch --offset 2001") {
		t.Fatalf("exit %d, continuation hint missing or wrong, stderr=%q", code, &stderr)
	}
}

func TestWebFetchKeepsSuccessfulOutputWhenOneURLFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, "usable text")
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	code := webCommand("fetch", []string{srv.URL + "/missing", srv.URL + "/ok"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stdout.String(), "usable text") || strings.Contains(stdout.String(), "/missing") || !strings.Contains(stderr.String(), "status 404") {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
	}
}

func TestWebFetchRenderRequiresCredentials(t *testing.T) {
	t.Setenv("AXON_KITESURF_ACCOUNT_ID", "")
	t.Setenv("AXON_KITESURF_API_TOKEN", "")
	var stdout, stderr bytes.Buffer
	code := webCommand("fetch", []string{"--render", "http://localhost"}, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "requires both AXON_KITESURF_ACCOUNT_ID and AXON_KITESURF_API_TOKEN") {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, &stdout, &stderr)
	}
}
