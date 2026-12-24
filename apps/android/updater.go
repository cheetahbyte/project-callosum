package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultUpdateFeedURL = "https://downloads.orbiq.one/callosum/android/update.json"
	updateFeedVariable   = "CALLOSUM_ANDROID_UPDATE_URL"
)

type updateManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256,omitempty"`
	Notes   string `json:"notes,omitempty"`
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type updateState struct {
	Current     string  `json:"current"`
	Status      string  `json:"status"`
	Version     string  `json:"version,omitempty"`
	Notes       string  `json:"notes,omitempty"`
	Progress    float64 `json:"progress,omitempty"`
	Problem     string  `json:"problem,omitempty"`
	PendingPath string  `json:"-"`
}

type appUpdater struct {
	mu       sync.Mutex
	current  string
	feedURL  string
	cacheDir string
	client   *http.Client
	onChange func(updateState)
	install  func(path string) error

	state    updateState
	manifest *updateManifest
	busy     bool
}

func newAppUpdater(current, feedURL, cacheDir string, onChange func(updateState), install func(path string) error) *appUpdater {
	if feedURL == "" {
		feedURL = defaultUpdateFeedURL
	}
	if current == "" {
		current = "0.1.0"
	}
	u := &appUpdater{
		current:  current,
		feedURL:  feedURL,
		cacheDir: cacheDir,
		client:   &http.Client{Timeout: 30 * time.Second},
		onChange: onChange,
		install:  install,
		state: updateState{
			Current: current,
			Status:  "idle",
		},
	}
	return u
}

func (u *appUpdater) snapshot() updateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

func (u *appUpdater) set(st updateState) {
	u.mu.Lock()
	u.state = st
	cb := u.onChange
	u.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

func (u *appUpdater) Check(ctx context.Context, silent bool) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return
	}
	u.busy = true
	prev := u.state
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	if !silent {
		u.set(updateState{Current: u.current, Status: "checking"})
	}

	m, err := u.fetchManifest(ctx)
	if err != nil {
		if silent {
			u.set(prev)
			return
		}
		u.set(updateState{
			Current: u.current,
			Status:  "error",
			Problem: err.Error(),
		})
		return
	}

	if !isNewerVersion(m.Version, u.current) {
		u.mu.Lock()
		u.manifest = nil
		u.mu.Unlock()
		status := "idle"
		if !silent {
			status = "up_to_date"
		}
		u.set(updateState{Current: u.current, Status: status})
		return
	}

	u.mu.Lock()
	u.manifest = &m
	u.mu.Unlock()
	u.set(updateState{
		Current: u.current,
		Status:  "available",
		Version: m.Version,
		Notes:   m.Notes,
	})
}

func (u *appUpdater) Install(ctx context.Context) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return
	}
	m := u.manifest
	pending := u.state.PendingPath
	if m == nil {
		u.mu.Unlock()
		u.Check(ctx, false)
		return
	}
	u.busy = true
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	path := pending
	if path == "" || !fileExists(path) {
		var err error
		path, err = u.downloadAPK(ctx, *m)
		if err != nil {
			u.set(updateState{
				Current: u.current,
				Status:  "available",
				Version: m.Version,
				Notes:   m.Notes,
				Problem: err.Error(),
			})
			return
		}
	}

	u.set(updateState{
		Current:     u.current,
		Status:      "ready",
		Version:     m.Version,
		Notes:       m.Notes,
		Progress:    1,
		PendingPath: path,
	})

	if u.install != nil {
		if err := u.install(path); err != nil {
			u.set(updateState{
				Current:     u.current,
				Status:      "ready",
				Version:     m.Version,
				Notes:       m.Notes,
				Progress:    1,
				Problem:     err.Error(),
				PendingPath: path,
			})
		}
	}
}

func (u *appUpdater) fetchManifest(ctx context.Context) (updateManifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.feedURL, nil) //nolint:gosec // feed URL is configured by the app or explicit env override
	if err != nil {
		return updateManifest{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := u.client.Do(req) //nolint:gosec // feed URL is configured by the app or explicit env override
	if err != nil {
		return updateManifest{}, fmt.Errorf("could not check for updates: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return updateManifest{}, fmt.Errorf("update server returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return updateManifest{}, err
	}
	return parseUpdateManifest(body)
}

func parseUpdateManifest(body []byte) (updateManifest, error) {
	var direct updateManifest
	if err := json.Unmarshal(body, &direct); err == nil && direct.Version != "" && direct.URL != "" {
		direct.Version = strings.TrimPrefix(strings.TrimSpace(direct.Version), "v")
		return direct, nil
	}
	var gh githubRelease
	if err := json.Unmarshal(body, &gh); err == nil && gh.TagName != "" {
		for _, a := range gh.Assets {
			if strings.HasSuffix(strings.ToLower(a.Name), ".apk") && a.BrowserDownloadURL != "" {
				ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(gh.TagName), "android-v"), "v")
				return updateManifest{
					Version: ver,
					URL:     a.BrowserDownloadURL,
					Notes:   strings.TrimSpace(gh.Body),
				}, nil
			}
		}
	}
	return updateManifest{}, errors.New("update manifest has no Android APK")
}

func (u *appUpdater) downloadAPK(ctx context.Context, m updateManifest) (string, error) {
	u.set(updateState{
		Current:  u.current,
		Status:   "downloading",
		Version:  m.Version,
		Notes:    m.Notes,
		Progress: 0,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return "", err
	}
	dlClient := &http.Client{Timeout: 5 * time.Minute}
	resp, err := dlClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned %s", resp.Status)
	}

	dir := u.cacheDir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "callosum-updates")
	}
	dir = filepath.Clean(dir)
	if err = os.MkdirAll(dir, 0o750); err != nil { //nolint:gosec // cache dir is provided by Android's Context.cacheDir or os.TempDir
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	name := fmt.Sprintf("callosum-%s.apk", sanitizeFilePart(m.Version))
	tmpName := name + ".part"
	f, err := root.Create(tmpName)
	if err != nil {
		return "", err
	}

	gotHash, err := u.copyWithProgress(f, resp.Body, resp.ContentLength, m)
	if err != nil {
		_ = f.Close()
		_ = root.Remove(tmpName)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	if expected := strings.TrimSpace(m.SHA256); expected != "" && !strings.EqualFold(gotHash, expected) {
		_ = root.Remove(tmpName)
		return "", errors.New("downloaded APK failed SHA-256 verification")
	}
	if err := root.Rename(tmpName, name); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func (u *appUpdater) copyWithProgress(dst io.Writer, src io.Reader, total int64, m updateManifest) (string, error) {
	hash := sha256.New()
	var written int64
	lastReport := time.Now()
	buf := make([]byte, 32*1024)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return "", werr
			}
			hash.Write(buf[:n])
			written += int64(n)
			if total > 0 && time.Since(lastReport) >= 120*time.Millisecond {
				lastReport = time.Now()
				u.set(updateState{
					Current:  u.current,
					Status:   "downloading",
					Version:  m.Version,
					Notes:    m.Notes,
					Progress: float64(written) / float64(total),
				})
			}
		}
		if errors.Is(rerr, io.EOF) {
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if rerr != nil {
			return "", fmt.Errorf("download interrupted: %w", rerr)
		}
	}
}

func isNewerVersion(candidate, current string) bool {
	a := parseSemver(candidate)
	b := parseSemver(current)
	for i := range 3 {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func parseSemver(raw string) [3]int {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		out[i], _ = strconv.Atoi(parts[i])
	}
	return out
}

func sanitizeFilePart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "latest"
	}
	return b.String()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
