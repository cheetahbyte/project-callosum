package update_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/update"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"0.3.1", "0.3.2", true},
		{"0.3.1", "v0.4.0", true},
		{"0.3.1", "1.0.0", true},
		{"0.3.1", "0.3.1", false},
		{"0.3.2", "0.3.1", false},
		{"0.10.0", "0.9.9", false},
		{"0.9.9", "0.10.0", true},
		{"dev", "0.3.2", false},
		{"0.3.1", "0.4.0-rc1", false},
		{"0.3.1", "", false},
	}
	for _, tc := range cases {
		if got := update.IsNewer(tc.current, tc.latest); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.current, tc.latest, got, tc.want)
		}
	}
}

func TestCheckerFetchesCachesAndRefreshes(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v0.4.0",
			"html_url": "https://github.com/cheetahbyte/project-callosum/releases/tag/v0.4.0",
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	c := update.New(update.Options{
		DataDir:  dir,
		Current:  "0.3.1",
		Revision: "abc1234",
		Endpoint: srv.URL,
		TTL:      time.Hour,
		Now:      func() time.Time { return now },
	})
	defer c.Close()

	st, err := c.Check(t.Context())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !st.UpdateAvailable || st.LatestVersion != "0.4.0" || st.Version != "0.3.1" || st.Revision != "abc1234" {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.ReleaseURL != "https://github.com/cheetahbyte/project-callosum/releases/tag/v0.4.0" {
		t.Fatalf("unexpected release url: %q", st.ReleaseURL)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}

	st2, err := c.Check(t.Context())
	if err != nil {
		t.Fatalf("second Check: %v", err)
	}
	if !st2.UpdateAvailable || hits.Load() != 1 {
		t.Fatalf("expected cached result with 1 hit, got %+v (hits=%d)", st2, hits.Load())
	}

	c2 := update.New(update.Options{
		DataDir:  dir,
		Current:  "0.3.1",
		Endpoint: srv.URL,
		TTL:      time.Hour,
		Now:      func() time.Time { return now.Add(30 * time.Minute) },
	})
	defer c2.Close()
	st3 := c2.Cached()
	if !st3.UpdateAvailable || st3.LatestVersion != "0.4.0" || hits.Load() != 1 {
		t.Fatalf("expected disk cache hit, got %+v (hits=%d)", st3, hits.Load())
	}

	now = now.Add(2 * time.Hour)
	if _, err := c.Check(t.Context()); err != nil {
		t.Fatalf("stale Check: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after TTL expiry = %d, want 2", hits.Load())
	}
}

func TestCheckerFallsBackToCacheOnError(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	cached := `{"latest_version":"0.4.0","release_url":"https://github.com/cheetahbyte/project-callosum/releases/tag/v0.4.0","checked_at":"2027-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "update-check.json"), []byte(cached), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := update.New(update.Options{
		DataDir:  dir,
		Current:  "0.3.1",
		Endpoint: srv.URL,
		TTL:      time.Hour,
		Now:      func() time.Time { return now },
	})
	defer c.Close()

	st, err := c.Check(t.Context())
	if err == nil {
		t.Fatal("expected error from 503 response")
	}
	if !st.UpdateAvailable || st.LatestVersion != "0.4.0" {
		t.Fatalf("expected fallback to cached status, got %+v", st)
	}
}

func TestCheckerDisabledMakesNoRequests(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	c := update.New(update.Options{
		DataDir:  t.TempDir(),
		Current:  "0.3.1",
		Endpoint: srv.URL,
		Disabled: true,
	})
	defer c.Close()

	st, err := c.Check(t.Context())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if st.UpdateAvailable || st.Version != "0.3.1" || hits.Load() != 0 {
		t.Fatalf("unexpected status=%+v hits=%d", st, hits.Load())
	}
}
