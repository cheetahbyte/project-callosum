package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		want      bool
	}{
		{"0.2.0", "0.1.0", true},
		{"v0.1.1", "0.1.0", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false},
		{"0.0.9", "0.1.0", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.candidate, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tc.candidate, tc.current, got, tc.want)
		}
	}
}

func TestUpdaterCheckAndInstallVerifiesSHA256(t *testing.T) {
	payload := []byte("fake-apk-binary-content")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update.json":
			_ = json.NewEncoder(w).Encode(updateManifest{
				Version: "0.2.0",
				URL:     server.URL + "/callosum-0.2.0.apk",
				SHA256:  hexSum,
				Notes:   "Real avatars and updates",
			})
		case "/callosum-0.2.0.apk":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	var installedPath string
	var last updateState
	cacheDir := t.TempDir()
	u := newAppUpdater(
		"0.1.0",
		server.URL+"/update.json",
		cacheDir,
		func(st updateState) { last = st },
		func(path string) error {
			installedPath = path
			return nil
		},
	)

	u.Check(context.Background(), false)
	if last.Status != "available" || last.Version != "0.2.0" {
		t.Fatalf("expected available 0.2.0, got %+v", last)
	}

	u.Install(context.Background())
	if installedPath == "" {
		t.Fatal("expected install callback to be called with APK path")
	}
	data, err := os.ReadFile(installedPath) //nolint:gosec // temp file path created inside t.TempDir()
	if err != nil {
		t.Fatalf("read downloaded APK: %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("downloaded payload mismatch: got %q", string(data))
	}
}

func TestUpdaterRejectsBadSHA256(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update.json":
			_ = json.NewEncoder(w).Encode(updateManifest{
				Version: "0.2.0",
				URL:     server.URL + "/callosum-0.2.0.apk",
				SHA256:  "0000000000000000000000000000000000000000000000000000000000000000",
			})
		case "/callosum-0.2.0.apk":
			_, _ = w.Write([]byte("tampered"))
		}
	}))
	defer server.Close()

	installed := false
	var last updateState
	u := newAppUpdater(
		"0.1.0",
		server.URL+"/update.json",
		t.TempDir(),
		func(st updateState) { last = st },
		func(string) error {
			installed = true
			return nil
		},
	)

	u.Check(context.Background(), false)
	u.Install(context.Background())
	if installed {
		t.Fatal("must not install APK when SHA-256 fails")
	}
	if last.Problem == "" {
		t.Fatalf("expected SHA-256 verification error, got %+v", last)
	}
}

func TestParseGitHubReleaseManifest(t *testing.T) {
	raw := []byte(`{
		"tag_name": "android-v0.3.0",
		"body": "Bug fixes",
		"assets": [
			{"name": "checksums.txt", "browser_download_url": "https://example.com/checksums.txt"},
			{"name": "callosum-0.3.0.apk", "browser_download_url": "https://example.com/callosum-0.3.0.apk"}
		]
	}`)
	m, err := parseUpdateManifest(raw)
	if err != nil {
		t.Fatalf("parseUpdateManifest: %v", err)
	}
	if m.Version != "0.3.0" || m.URL != "https://example.com/callosum-0.3.0.apk" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
}
