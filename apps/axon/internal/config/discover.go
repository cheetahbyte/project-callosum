package config

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	_ "github.com/cheetahbyte/soma/pkg/client" // registers the Soma model lister
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/provider"
	httpwire "github.com/cheetahbyte/soma/pkg/provider/wire"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const (
	discoveryTimeout  = 30 * time.Second
	restartTimeout    = 5 * time.Minute
	discoveryCacheTTL = 5 * time.Minute
)

type upstreamsCache struct {
	Upstreams []string  `json:"upstreams"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func connectionCacheRoot(root, base, token string) string {
	key := sha256.Sum256([]byte(base + "\x00" + token))
	return filepath.Join(root, "connections", fmt.Sprintf("%x", key))
}

func loadCachedDiscovery(root string, c connection) (*Config, bool) {
	if err := c.validate(); err != nil {
		return nil, false
	}
	base := strings.TrimRight(c.URL, "/")
	connRoot := connectionCacheRoot(root, base, c.Token)
	data, err := os.ReadFile(filepath.Join(connRoot, "upstreams.json")) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, false
	}
	var cached upstreamsCache
	if err := json.Unmarshal(data, &cached); err != nil || cached.Upstreams == nil {
		return nil, false
	}
	if time.Since(cached.UpdatedAt) > discoveryCacheTTL {
		return nil, false
	}
	sc := &somaconfig.Config{Root: connRoot, Providers: make(map[string]ProviderConfig, len(cached.Upstreams))}
	for _, name := range cached.Upstreams {
		cat, ok := LoadCatalog(connRoot, name)
		if !ok {
			return nil, false
		}
		sc.Providers[name] = ProviderConfig{
			Name:     name,
			API:      "soma",
			Upstream: name,
			BaseURL:  base,
			APIKey:   c.Token,
			Models:   cat.Models,
		}
	}
	return &Config{Root: root, Config: sc, discovered: true}, true
}

func saveUpstreamsCache(connRoot string, names []string) {
	data, err := json.Marshal(upstreamsCache{Upstreams: names, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return
	}
	_ = os.MkdirAll(connRoot, 0o700)
	_ = os.WriteFile(filepath.Join(connRoot, "upstreams.json"), data, 0o600)
}

// Discover queries the server without changing the saved connection or settings.
func Discover(ctx context.Context, url, token string) (*Config, error) {
	return discover(ctx, Root(), connection{URL: url, Token: token})
}

func discover(ctx context.Context, root string, c connection) (*Config, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	// Only a confirmed drain warrants waiting through a full redeploy.
	ctx, cancel := context.WithTimeout(ctx, restartTimeout)
	defer cancel()
	ordinary := time.AfterFunc(discoveryTimeout, cancel)
	defer ordinary.Stop()
	base := strings.TrimRight(c.URL, "/")
	names, err := listUpstreams(ctx, base, c.Token, ordinary)
	if err != nil {
		return nil, err
	}
	allNames := names
	sc := &somaconfig.Config{Root: connectionCacheRoot(root, base, c.Token), Providers: make(map[string]ProviderConfig, len(names))}
	// The catalogs are independent network round trips. Bound the fan-out
	// and publish results in server order so errors remain deterministic.
	for len(names) > 0 {
		batch := names[:min(4, len(names))]
		configs := make([]ProviderConfig, len(batch))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		for i, name := range batch {
			wg.Go(func() {
				pc := ProviderConfig{Name: name, API: "soma", Upstream: name, BaseURL: base, APIKey: c.Token}
				pc.Models, errs[i] = provider.FetchModels(ctx, sc, pc)
				configs[i] = pc
			})
		}
		wg.Wait()
		for i, pc := range configs {
			if errs[i] != nil {
				return nil, errs[i]
			}
			sc.Providers[pc.Name] = pc
		}
		names = names[len(batch):]
	}
	saveUpstreamsCache(sc.Root, allNames)
	return &Config{Root: root, Config: sc, discovered: true}, nil
}

func listUpstreams(ctx context.Context, base, token string, ordinary *time.Timer) ([]string, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/upstreams", nil)
	if err != nil {
		return nil, err
	}
	version := strconv.Itoa(wire.Version)
	req.Header.Set(wire.HeaderProtocol, version)
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// This GET bypasses the Soma client. Ride out restarts within the
	// discovery deadline, including proxy errors while Soma is offline.
	var res *http.Response
poll:
	for delay := 250 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
		res, err = client.Do(req)
		var hint time.Duration
		switch {
		case err != nil:
			if !errors.Is(err, syscall.ECONNREFUSED) {
				return nil, err
			}
		case res.StatusCode == http.StatusOK:
			break poll
		default:
			err = fmt.Errorf("list Soma upstreams: HTTP %d", res.StatusCode)
			var retry bool
			hint, retry = upstreamRetry(res, version)
			_ = res.Body.Close()
			if !retry {
				return nil, err
			}
			if res.Header.Get(wire.HeaderProtocol) == version {
				ordinary.Stop()
			}
		}
		wait := max(hint, delay/2) + rand.N(delay/2) // #nosec G404 -- randomness is jitter, not a secret
		if deadline, ok := ctx.Deadline(); ok && wait >= time.Until(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	defer func() { _ = res.Body.Close() }()
	if res.Header.Get(wire.HeaderProtocol) != version {
		return nil, errors.New("list Soma upstreams: incompatible Soma protocol")
	}
	var list wire.Upstreams
	body := &io.LimitedReader{R: res.Body, N: 1 << 20}
	dec := json.NewDecoder(body)
	if err := dec.Decode(&list); err != nil {
		return nil, fmt.Errorf("list Soma upstreams: %w", err)
	}
	if list.Upstreams == nil || dec.Decode(new(any)) != io.EOF || body.N == 0 {
		return nil, errors.New("invalid Soma upstream list")
	}
	seen := map[string]bool{}
	for _, name := range list.Upstreams {
		if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, `/\`) || strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.TrimSpace(name) != name {
			return nil, errors.New("invalid Soma upstream name")
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return nil, errors.New("duplicate Soma upstream name")
		}
		seen[lower] = true
	}
	return list.Upstreams, nil
}

func upstreamRetry(res *http.Response, version string) (time.Duration, bool) {
	protocol := res.Header.Get(wire.HeaderProtocol)
	if protocol == "" {
		return httpwire.RetryAfter(res.Header), res.StatusCode == 502 || res.StatusCode == 503 || res.StatusCode == 504
	}
	if protocol != version || res.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	var rejection struct {
		wire.Error
		Provider *bool `json:"provider"`
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if dec.Decode(&rejection) != nil || dec.Decode(new(any)) != io.EOF ||
		rejection.Provider == nil || *rejection.Provider || rejection.Kind != string(soma.ErrDraining) ||
		(rejection.Status != 0 && rejection.Status != res.StatusCode) ||
		rejection.RetryAfterMS < 0 || rejection.RetryAfterMS > restartTimeout.Milliseconds() {
		return 0, false
	}
	return max(httpwire.RetryAfter(res.Header), time.Duration(rejection.RetryAfterMS)*time.Millisecond), true
}

// Model looks up a provider and model by reference, requiring an advertised model after discovery.
func (c *Config) Model(ref string) (ProviderConfig, ModelInfo, error) {
	if c.discovered {
		name, id, _ := strings.Cut(ref, "/")
		for _, model := range c.Providers[name].Models {
			if model.ID == id && id != "" {
				return c.Config.Model(ref)
			}
		}
		return ProviderConfig{}, ModelInfo{}, fmt.Errorf("model %q was not advertised by the Soma server", ref)
	}
	return c.Config.Model(ref)
}
