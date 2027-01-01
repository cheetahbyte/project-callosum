//go:build darwin || linux

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type axonHome struct{ shared, root, workspace string }

func newAxonHome(t *testing.T) axonHome {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := axonHome{filepath.Join(home, ".agents"), filepath.Join(home, ".axon"), t.TempDir()}
	for _, dir := range []string{h.shared, h.root} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h axonHome) load(t *testing.T) (map[string]Definition, []string) {
	t.Helper()
	defs, problems := LoadAxon(h.root, h.workspace)
	byName := map[string]Definition{}
	for _, def := range defs {
		byName[def.Name] = def
	}
	return byName, problems
}

func TestAxonConfigurationKeepsItsPrecedence(t *testing.T) {
	h := newAxonHome(t)
	put(t, filepath.Join(h.shared, "mcp.json"), `{"mcpServers":{
		"both":{"command":"/shared"},"off":{"command":"/shared"},"only":{"command":"tool","args":["~/file","-v"],"env":{"KEY":"value"}}}}`)
	put(t, filepath.Join(h.root, "mcp.json"), `{"mcpServers":{
		"both":{"command":"/own","exposure":"deferred"},"off":{"command":"/own","enabled":false},
		"web":{"type":"http","url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer x"}}}}`)
	defs, problems := h.load(t)
	if len(problems) != 0 || len(defs) != 3 {
		t.Fatalf("definitions = %d, problems = %q", len(defs), problems)
	}
	if got := defs["both"].Command; !slices.Equal(got, []string{"/own"}) {
		t.Errorf("both = %q", got)
	}
	if got := defs["only"]; !slices.Equal(got.Command, []string{"tool", filepath.Join(filepath.Dir(h.root), "file"), "-v"}) ||
		!slices.Contains(got.Env, "KEY=value") || !slices.Contains(got.Env, "HOME="+filepath.Dir(h.root)) {
		t.Errorf("only = %q %q", got.Command, got.Env)
	}
	if got := defs["web"]; got.Unavailable != "" || got.Headers.Get("Authorization") != "Bearer x" {
		t.Errorf("web = %+v", got)
	}
}

func TestUnsupportedAxonEntriesAreUnavailableWithoutTheirValues(t *testing.T) {
	h := newAxonHome(t)
	t.Setenv("TOKEN", "from-host")
	for name, entry := range map[string]string{
		"variable":  `{"url":"https://mcp.example.com","headers":{"Authorization":"private-value ${TOKEN}"}}`,
		"env":       `{"command":"tool","env":{"KEY":"private-value${TOKEN}"}}`,
		"hidden":    `{"command":"tool","exposure":"hidden"}`,
		"tools":     `{"command":"tool","toolExposure":{"delete_*":"hidden"}}`,
		"sse":       `{"url":"https://mcp.example.com/private-value","type":"sse"}`,
		"plaintext": `{"url":"http://mcp.example.com/private-value"}`,
		"malformed": `{"url":"https://mcp.example.com","headers":{"Authorization":["private-value"]}}`,
		"relative":  `{"command":"./private-value"}`,
	} {
		t.Run(name, func(t *testing.T) {
			put(t, filepath.Join(h.root, "mcp.json"), `{"mcpServers":{"bad":`+entry+`,"good":{"command":"/tool"}}}`)
			defs, problems := h.load(t)
			if defs["bad"].Unavailable == "" || defs["good"].Unavailable != "" || len(defs) != 2 || len(problems) != 0 {
				t.Fatalf("definitions = %+v, problems = %q", defs, problems)
			}
			client := New(defs["bad"])
			defer client.Close()
			out, err := client.Handle(t.Context(), ToolCall, json.RawMessage(echo))
			if err != nil || !strings.Contains(out, `"status":"unavailable"`) || strings.Contains(out, "private-value") || strings.Contains(out, "from-host") {
				t.Errorf("call = %s, %v", out, err)
			}
		})
	}
}

func TestUnsafeAxonConfigurationAttachesNothing(t *testing.T) {
	const config = `{"mcpServers":{"one":{"command":"/tool"}}}`
	for name, arrange := range map[string]func(*testing.T, *axonHome){
		"broken override": func(t *testing.T, h *axonHome) {
			t.Helper()
			put(t, filepath.Join(h.shared, "mcp.json"), config)
			put(t, filepath.Join(h.root, "mcp.json"), `{"mcpServers":`)
		},
		"writable by others": func(t *testing.T, h *axonHome) {
			t.Helper()
			put(t, filepath.Join(h.root, "mcp.json"), config)
			if err := os.Chmod(filepath.Join(h.root, "mcp.json"), 0o666); err != nil { //nolint:gosec // G302: the refused mode is the subject.
				t.Fatal(err)
			}
		},
		"home in the workspace": func(t *testing.T, h *axonHome) {
			t.Helper()
			h.root = h.workspace
			put(t, filepath.Join(h.root, "mcp.json"), config)
		},
		"file linked into the workspace": func(t *testing.T, h *axonHome) {
			t.Helper()
			put(t, filepath.Join(h.workspace, "mcp.json"), config)
			if err := os.Symlink(filepath.Join(h.workspace, "mcp.json"), filepath.Join(h.root, "mcp.json")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAxonHome(t)
			arrange(t, &h)
			if defs, problems := h.load(t); len(defs) != 0 || len(problems) != 1 {
				t.Errorf("definitions = %+v, problems = %q", defs, problems)
			}
		})
	}
}

type signInFixture struct {
	axonHome
	server *remote
	tokens *httptest.Server

	mu      sync.Mutex
	valid   string
	spent   []string
	refuse  bool
	hold    chan struct{}
	arrived chan struct{}
}

func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()
	f := &signInFixture{axonHome: newAxonHome(t), valid: "access-1", arrived: make(chan struct{}, 8)}
	f.server = serveRemote(t, func(w http.ResponseWriter, r *http.Request, _ string, _ json.RawMessage) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer "+f.valid {
			return false
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	f.tokens = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given := r.PostFormValue("refresh_token")
		f.arrived <- struct{}{}
		if f.hold != nil {
			<-f.hold
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.refuse || slices.Contains(f.spent, given) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.spent = append(f.spent, given)
		f.valid = fmt.Sprintf("access-%d", len(f.spent)+1)
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"refresh-%d","expires_in":3600}`, f.valid, len(f.spent)+1)
	}))
	t.Cleanup(f.tokens.Close)
	put(t, filepath.Join(f.root, "mcp.json"), `{"mcpServers":{"remote":{"url":"`+f.server.URL+`"}}}`)
	return f
}

func (f *signInFixture) store(t *testing.T, url, access string, expires time.Time) {
	t.Helper()
	put(t, filepath.Join(f.root, "mcp-auth.json"), fmt.Sprintf(`{"other":{"url":"https://other.example","access":"keep","future":1},
		"remote":{"url":%q,"tokenEndpoint":%q,"clientId":"client","access":%q,"refresh":"refresh-1","expires":%d}}`,
		url, f.tokens.URL, access, expires.UnixMilli()))
}

func (f *signInFixture) stored(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, "mcp-auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f *signInFixture) call(ctx context.Context, t *testing.T) Report {
	t.Helper()
	defs, problems := f.load(t)
	if len(problems) != 0 {
		t.Fatalf("problems = %q", problems)
	}
	client := New(defs["remote"])
	defer client.Close()
	out, err := client.Handle(ctx, ToolCall, json.RawMessage(echo))
	if err != nil || strings.Contains(out, "access-") || strings.Contains(out, "refresh-") {
		t.Errorf("call = %s, %v", out, err)
	}
	var r Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Error(err)
	}
	return r
}

func TestAxonSignInIsRefreshedAndSavedForAxon(t *testing.T) {
	for name, tc := range map[string]struct {
		access  string
		expires time.Time
	}{
		"expired":  {"access-1", time.Now().Add(-time.Minute)},
		"rejected": {"access-old", time.Now().Add(time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.store(t, f.server.URL, tc.access, tc.expires)
			if r := f.call(t.Context(), t); r.Status != StatusOK || r.Content != "called" {
				t.Fatalf("call = %+v", r)
			}
			saved := f.stored(t)
			for _, want := range []string{`"access-2"`, `"refresh-2"`, `"keep"`, `"future"`} {
				if !strings.Contains(saved, want) {
					t.Errorf("the saved sign-ins lack %s", want)
				}
			}
			if info, err := os.Stat(filepath.Join(f.root, "mcp-auth.json")); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, %v", info.Mode(), err)
			}
			if got := f.server.count("tools/call"); got != 1 {
				t.Errorf("the call was sent %d times", got)
			}
		})
	}
}

func TestConcurrentRefreshesSpendARotatingTokenOnce(t *testing.T) {
	f := newSignInFixture(t)
	f.store(t, f.server.URL, "access-1", time.Now().Add(-time.Minute))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if r := f.call(t.Context(), t); r.Status != StatusOK {
				t.Errorf("call = %+v", r)
			}
		})
	}
	wg.Wait()
	if !slices.Equal(f.spent, []string{"refresh-1"}) {
		t.Errorf("refresh tokens spent = %q", f.spent)
	}
}

func TestUnusableAxonSignInsSendNoCall(t *testing.T) {
	for name, arrange := range map[string]func(*testing.T, *signInFixture){
		"none stored": func(*testing.T, *signInFixture) {},
		"another address": func(t *testing.T, f *signInFixture) {
			t.Helper()
			f.store(t, f.server.URL+"/other", "access-1", time.Now().Add(time.Hour))
		},
		"refused refresh": func(t *testing.T, f *signInFixture) {
			t.Helper()
			f.refuse = true
			f.store(t, f.server.URL, "access-1", time.Now().Add(-time.Minute))
		},
		"unreadable": func(t *testing.T, f *signInFixture) {
			t.Helper()
			put(t, filepath.Join(f.root, "mcp-auth.json"), "{")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			arrange(t, f)
			if r := f.call(t.Context(), t); r.Status != StatusUnavailable || !strings.Contains(r.Message, "sign-in") {
				t.Errorf("call = %+v", r)
			}
			if f.server.count("tools/call") != 0 {
				t.Error("the call was sent")
			}
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			for _, r := range f.server.log {
				if r.header.Get("Authorization") != "" {
					t.Error("a token was sent")
				}
			}
		})
	}
}

func TestCancelledRefreshReturnsAndStillSavesTheRotatedToken(t *testing.T) {
	f := newSignInFixture(t)
	f.hold = make(chan struct{})
	f.store(t, f.server.URL, "access-1", time.Now().Add(-time.Minute))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan Report, 1)
	go func() { done <- f.call(ctx, t) }()
	<-f.arrived
	cancel()
	select {
	case r := <-done:
		if r.Status != StatusUnavailable {
			t.Errorf("call = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Error("cancellation waited for the refresh")
	}
	close(f.hold)
	for until := time.Now().Add(5 * time.Second); !strings.Contains(f.stored(t), "refresh-2"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the rotated token was lost")
		}
	}
}
