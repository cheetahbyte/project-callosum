package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	callosum "github.com/cheetahbyte/project-callosum"
)

const (
	defaultEndpoint = "https://api.github.com/repos/cheetahbyte/project-callosum/releases/latest"
	defaultTTL      = 6 * time.Hour
	fetchTimeout    = 3 * time.Second
	maxBodyBytes    = 64 << 10
	cacheFilename   = "update-check.json"
)

type Status struct {
	Version         string    `json:"version"`
	Revision        string    `json:"revision,omitempty"`
	LatestVersion   string    `json:"latest_version,omitempty"`
	ReleaseURL      string    `json:"release_url,omitempty"`
	UpdateAvailable bool      `json:"update_available,omitempty"`
	UpdatePending   bool      `json:"update_pending,omitempty"`
	CheckedAt       time.Time `json:"checked_at,omitempty"`
}

type Options struct {
	DataDir  string
	Current  string
	Revision string
	Endpoint string
	TTL      time.Duration
	Client   *http.Client
	Now      func() time.Time
	Disabled bool
}

type cacheEntry struct {
	LatestVersion string    `json:"latest_version"`
	ReleaseURL    string    `json:"release_url,omitempty"`
	CheckedAt     time.Time `json:"checked_at"`
}

type Checker struct {
	dataDir  string
	current  string
	revision string
	endpoint string
	ttl      time.Duration
	client   *http.Client
	now      func() time.Time
	disabled bool

	bgCtx    context.Context
	bgCancel context.CancelFunc
	wg       sync.WaitGroup

	mu         sync.Mutex
	loaded     bool
	cached     cacheEntry
	refreshing bool
}

func New(opts Options) *Checker {
	if opts.Current == "" {
		opts.Current = callosum.Version()
	}
	if opts.Revision == "" {
		opts.Revision = callosum.Revision()
	}
	if opts.Endpoint == "" {
		if env := strings.TrimSpace(os.Getenv("CALLOSUM_UPDATE_URL")); env != "" {
			opts.Endpoint = env
		} else {
			opts.Endpoint = defaultEndpoint
		}
	}
	if opts.TTL <= 0 {
		opts.TTL = defaultTTL
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: fetchTimeout}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if !opts.Disabled && strings.TrimSpace(os.Getenv("CALLOSUM_NO_UPDATE_CHECK")) == "1" {
		opts.Disabled = true
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Checker{
		dataDir:  opts.DataDir,
		current:  opts.Current,
		revision: opts.Revision,
		endpoint: opts.Endpoint,
		ttl:      opts.TTL,
		client:   opts.Client,
		now:      opts.Now,
		disabled: opts.Disabled,
		bgCtx:    bgCtx,
		bgCancel: bgCancel,
	}
}

func (c *Checker) Close() {
	c.bgCancel()
	c.wg.Wait()
}

func (c *Checker) Cached() Status {
	c.mu.Lock()
	c.loadLocked()
	entry := c.cached
	stale := c.isStaleLocked(entry)
	if stale && !c.disabled && !c.refreshing {
		c.refreshing = true
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			defer func() {
				c.mu.Lock()
				c.refreshing = false
				c.mu.Unlock()
			}()
			_, _ = c.Refresh(c.bgCtx)
		}()
	}
	c.mu.Unlock()
	return c.statusFrom(entry)
}

func (c *Checker) Check(ctx context.Context) (Status, error) {
	c.mu.Lock()
	c.loadLocked()
	entry := c.cached
	stale := c.isStaleLocked(entry)
	c.mu.Unlock()
	if !stale || c.disabled {
		return c.statusFrom(entry), nil
	}
	return c.Refresh(ctx)
}

func (c *Checker) Refresh(ctx context.Context) (Status, error) {
	if c.disabled {
		c.mu.Lock()
		c.loadLocked()
		entry := c.cached
		c.mu.Unlock()
		return c.statusFrom(entry), nil
	}
	entry, err := c.fetch(ctx)
	if err != nil {
		c.mu.Lock()
		c.loadLocked()
		fallback := c.cached
		c.mu.Unlock()
		return c.statusFrom(fallback), err
	}
	c.mu.Lock()
	c.loaded = true
	c.cached = entry
	c.mu.Unlock()
	c.save(entry)
	return c.statusFrom(entry), nil
}

func (c *Checker) statusFrom(entry cacheEntry) Status {
	st := Status{
		Version:  c.current,
		Revision: c.revision,
	}
	if entry.LatestVersion != "" {
		st.LatestVersion = entry.LatestVersion
		st.ReleaseURL = entry.ReleaseURL
		st.CheckedAt = entry.CheckedAt
		st.UpdateAvailable = IsNewer(c.current, entry.LatestVersion)
	}
	return st
}

func (c *Checker) isStaleLocked(entry cacheEntry) bool {
	if entry.CheckedAt.IsZero() {
		return true
	}
	return c.now().Sub(entry.CheckedAt) >= c.ttl
}

func (c *Checker) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.dataDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(c.dataDir, cacheFilename))
	if err != nil {
		return
	}
	var entry cacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return
	}
	c.cached = entry
}

func (c *Checker) save(entry cacheEntry) {
	if c.dataDir == "" {
		return
	}
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(c.dataDir, ".update-check-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, filepath.Join(c.dataDir, cacheFilename)); err != nil {
		_ = os.Remove(tmpPath)
	}
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

func (c *Checker) fetch(ctx context.Context) (cacheEntry, error) {
	reqCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return cacheEntry{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "callosum/"+c.current)
	resp, err := c.client.Do(req)
	if err != nil {
		return cacheEntry{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return cacheEntry{}, &statusError{code: resp.StatusCode}
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&rel); err != nil {
		return cacheEntry{}, err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if _, ok := parseSemver(latest); !ok {
		return cacheEntry{}, errInvalidVersion
	}
	url := strings.TrimSpace(rel.HTMLURL)
	if !strings.HasPrefix(url, "https://") {
		url = ""
	}
	return cacheEntry{
		LatestVersion: latest,
		ReleaseURL:    url,
		CheckedAt:     c.now().UTC(),
	}, nil
}

type statusError struct{ code int }

func (e *statusError) Error() string { return "update check failed with HTTP " + strconv.Itoa(e.code) }

var errInvalidVersion = os.ErrInvalid

type semver struct {
	major, minor, patch int
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if s == "" || strings.ContainsAny(s, "-+") {
		return semver{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || major < 0 || minor < 0 || patch < 0 {
		return semver{}, false
	}
	return semver{major: major, minor: minor, patch: patch}, true
}

func IsNewer(current, latest string) bool {
	c, ok1 := parseSemver(current)
	l, ok2 := parseSemver(latest)
	if !ok1 || !ok2 {
		return false
	}
	if l.major != c.major {
		return l.major > c.major
	}
	if l.minor != c.minor {
		return l.minor > c.minor
	}
	return l.patch > c.patch
}
