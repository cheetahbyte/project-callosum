package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const usageToken = "fixture-usage-token"

func TestProviderUsageReturnsFreshWindowsWithoutTarget(t *testing.T) {
	now := time.Now().Unix()
	var calls atomic.Int32
	rt, _, dataDir := usageRuntime(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/limits" || r.Header.Get("Authorization") != "Bearer "+usageToken || r.Header.Get("Soma-Protocol") != "2" {
			t.Error("wanted only the authenticated Soma v2 limits read")
		}
		w.Header().Set("Soma-Protocol", "2")
		_, _ = fmt.Fprintf(w, `{"limits":[
			{"api":"codex","name":"primary","usedPercent":0,"windowMinutes":300,"observedAt":%d,"resetsAt":%d},
			{"api":"future-api","name":"weekly_opus","usedPercent":78.5,"windowMinutes":10080,"observedAt":%d,"resetsAt":%d,"accountId":"ignored@example.test"},
			{"api":"codex","name":"reset","usedPercent":35,"windowMinutes":60,"observedAt":%d,"resetsAt":%d},
			{"api":"codex","name":"old","usedPercent":91,"windowMinutes":1440,"observedAt":%d,"resetsAt":%d}
		]}`, now, now+3600, now, now+7200, now-60, now, now-900, now+3600)
	})
	got := usageJSON(t, rt.ProviderUsage(t.Context()))
	want := fmt.Sprintf(`{"version":1,"windows":[{"api":"codex","name":"primary","usedPercent":0,"windowMinutes":300,"observedAt":%d,"resetsAt":%d},{"api":"future-api","name":"weekly_opus","usedPercent":78.5,"windowMinutes":10080,"observedAt":%d,"resetsAt":%d}]}`, now, now+3600, now, now+7200)
	if got != want || calls.Load() != 1 {
		t.Fatalf("result %s, calls %d; want %s and one call", got, calls.Load(), want)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatal("usage read created a data directory")
	}
}

func usageRuntime(t *testing.T, handler http.HandlerFunc) (*runtime.Runtime, string, string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	env := map[string]string{"SOMA_URL": srv.URL, "SOMA_TOKEN": usageToken}
	return runtime.New(runtime.Options{DataDir: dataDir, Workspace: dir, Environment: func(key string) string { return env[key] }}), srv.URL, dataDir
}

func usageJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestProviderUsageAcceptsEmptyArray(t *testing.T) {
	rt, _, _ := usageRuntime(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		_, _ = fmt.Fprint(w, `{"limits":[]}`)
	})
	if got := usageJSON(t, rt.ProviderUsage(t.Context())); got != `{"version":1,"windows":[]}` {
		t.Fatalf("empty result: %s", got)
	}
}

func TestProviderUsageRejectsInvalidSomaReplies(t *testing.T) {
	now := time.Now().Unix()
	valid := fmt.Sprintf(`{"api":"codex","name":"primary","usedPercent":0,"windowMinutes":300,"observedAt":%d,"resetsAt":%d}`, now, now+3600)
	tests := []struct{ name, body string }{
		{"broken JSON", `{"limits":[`},
		{"second JSON value", `{"limits":[]} {}`},
		{"missing array", `{}`},
		{"wrongly cased envelope", `{"Limits":[]}`},
		{"duplicate envelope key", `{"limits":null,"limits":[]}`},
		{"wrongly cased field", usageEnvelope(strings.Replace(valid, `"usedPercent"`, `"UsedPercent"`, 1))},
		{"duplicate field", usageEnvelope(strings.Replace(valid, `"usedPercent":0`, `"usedPercent":1,"usedPercent":0`, 1))},
		{"null array", `{"limits":null}`},
		{"not an array", `{"limits":{}}`},
		{"oversized", `{"limits":[]}` + strings.Repeat(" ", 4<<20)},
		{"duplicate window", `{"limits":[` + valid + `,` + valid + `]}`},
		{"null window", `{"limits":[null]}`},
		{"wrong window name", usageEnvelope(strings.Replace(valid, `"primary"`, `"private@example.test"`, 1))},
		{"wrong API identifier", usageEnvelope(strings.Replace(valid, `"codex"`, `"https://private.example.test"`, 1))},
		{"echoed token in API", usageEnvelope(strings.Replace(valid, `"codex"`, `"`+usageToken+`"`, 1))},
		{"negative percentage", usageEnvelope(strings.Replace(valid, `"usedPercent":0`, `"usedPercent":-1`, 1))},
		{"high percentage", usageEnvelope(strings.Replace(valid, `"usedPercent":0`, `"usedPercent":101`, 1))},
		{"nonfinite percentage", usageEnvelope(strings.Replace(valid, `"usedPercent":0`, `"usedPercent":1e999`, 1))},
		{"null percentage", usageEnvelope(strings.Replace(valid, `"usedPercent":0`, `"usedPercent":null`, 1))},
		{"zero duration", usageEnvelope(strings.Replace(valid, `"windowMinutes":300`, `"windowMinutes":0`, 1))},
		{"fractional duration", usageEnvelope(strings.Replace(valid, `"windowMinutes":300`, `"windowMinutes":300.5`, 1))},
		{"invalid reset ordering", usageEnvelope(strings.Replace(valid, fmt.Sprint(now+3600), fmt.Sprint(now), 1))},
		{"millisecond reset", usageEnvelope(strings.Replace(valid, fmt.Sprint(now+3600), fmt.Sprint((now+3600)*1000), 1))},
		{"millisecond observation", usageEnvelope(strings.Replace(valid, fmt.Sprint(now), fmt.Sprint(now*1000), 1))},
		{"string timestamp", usageEnvelope(strings.Replace(valid, fmt.Sprint(now+3600), fmt.Sprintf(`"%d"`, now+3600), 1))},
	}
	for _, field := range []string{"api", "name", "usedPercent", "windowMinutes", "observedAt", "resetsAt"} {
		var window map[string]json.RawMessage
		if err := json.Unmarshal([]byte(valid), &window); err != nil {
			t.Fatal(err)
		}
		delete(window, field)
		tests = append(tests, struct{ name, body string }{"missing " + field, usageEnvelope(usageJSON(t, window))})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt, endpoint, _ := usageRuntime(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Soma-Protocol", "2")
				_, _ = fmt.Fprint(w, tt.body)
			})
			assertUsageFailure(t, rt.ProviderUsage(t.Context()), endpoint)
		})
	}
}

func TestProviderUsageRejectsUnsupportedAndUntrustedHTTPReplies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		protocol []string
	}{
		{"unsupported", http.StatusNotFound, []string{"2"}},
		{"auth rejected", http.StatusUnauthorized, []string{"2"}},
		{"missing header", http.StatusOK, nil},
		{"wrong version", http.StatusOK, []string{"3"}},
		{"not exact version", http.StatusOK, []string{"02"}},
		{"ambiguous version", http.StatusOK, []string{"2", "3"}},
		{"incomplete body", http.StatusOK, []string{"2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, endpoint, _ := usageRuntime(t, func(w http.ResponseWriter, _ *http.Request) {
				for _, v := range tc.protocol {
					w.Header().Add("Soma-Protocol", v)
				}
				body := `{"limits":[]}`
				if tc.status != http.StatusOK {
					body = "private fixture.invalid Bearer " + usageToken
				} else if tc.name == "incomplete body" {
					w.Header().Set("Content-Length", "512")
				}
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, body)
			})
			assertUsageFailure(t, rt.ProviderUsage(t.Context()), endpoint)
		})
	}
}

func TestProviderUsageDoesNotFollowRedirects(t *testing.T) {
	rt, endpoint, _ := usageRuntime(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/limits" {
			t.Error("redirect destination received a request")
			return
		}
		http.Redirect(w, r, "/private/"+usageToken, http.StatusTemporaryRedirect)
	})
	assertUsageFailure(t, rt.ProviderUsage(t.Context()), endpoint)
}

func TestProviderUsageSanitizesConnectionAndSettingsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("closed fixture received a request")
	}))
	srv.Close()
	env := map[string]string{"SOMA_URL": srv.URL + "/private", "SOMA_TOKEN": usageToken}
	rt := runtime.New(runtime.Options{DataDir: t.TempDir(), Environment: func(key string) string { return env[key] }})
	assertUsageFailure(t, rt.ProviderUsage(t.Context()), srv.URL)

	h := newSettingsHost(t, nil, map[string]string{"SOMA_URL": srv.URL})
	h.user(`private = "` + usageToken + `"`)
	assertUsageFailure(t, h.rt.ProviderUsage(t.Context()), srv.URL)
}

func TestProviderUsageCancelsAnInFlightBodyRead(t *testing.T) {
	entered, aborted := make(chan struct{}), make(chan struct{})
	rt, endpoint, _ := usageRuntime(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		w.WriteHeader(http.StatusOK)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error("could not flush fixture headers")
		}
		close(entered)
		select {
		case <-r.Context().Done():
			close(aborted)
		case <-t.Context().Done():
		}
	})
	guard, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(guard)
	defer cancel()
	result := make(chan runtime.ProviderUsage, 1)
	go func() { result <- rt.ProviderUsage(ctx) }()
	select {
	case <-entered:
	case <-guard.Done():
		t.Fatal("Soma never started the read")
	}
	cancel()
	select {
	case got := <-result:
		assertUsageFailure(t, got, endpoint)
		if !strings.Contains(got.Error, "cancelled") {
			t.Fatal("missing cancellation diagnosis")
		}
	case <-guard.Done():
		t.Fatal("usage read did not return after cancellation")
	}
	select {
	case <-aborted:
	case <-guard.Done():
		t.Fatal("Soma never observed cancellation")
	}
}

func TestProviderUsageWithExpiredDeadlineSendsNothing(t *testing.T) {
	rt, endpoint, _ := usageRuntime(t, func(http.ResponseWriter, *http.Request) {
		t.Error("expired usage request reached Soma")
	})
	expired, stopDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stopDeadline()
	assertUsageFailure(t, rt.ProviderUsage(expired), endpoint)
}

func usageEnvelope(window string) string { return `{"limits":[` + window + `]}` }

func assertUsageFailure(t *testing.T, got runtime.ProviderUsage, endpoint string) {
	t.Helper()
	if got.Version != 1 || got.Windows == nil || len(got.Windows) != 0 || got.Error == "" {
		t.Fatalf("wanted an empty failure result: %+v", got)
	}
	for _, private := range []string{usageToken, endpoint, "private"} {
		if strings.Contains(got.Error, private) {
			t.Fatal("failure exposed untrusted details")
		}
	}
}
