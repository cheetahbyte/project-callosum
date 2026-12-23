package inference

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

const (
	usageTimeout  = 10 * time.Second
	maxUsageBytes = 4 << 20
	usageTTL      = 900          // seconds
	maxUsageUnix  = 253402300799 // end of year 9999 in seconds, not milliseconds

	usageCancelled  = "the provider usage request was cancelled or timed out"
	usageUnreadable = "Soma returned unreadable provider usage"
)

var (
	usageAPI  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	usageName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`) // Soma's limitName
)

// UsageWindow is one reported subscription window. Both timestamps are Unix seconds.
type UsageWindow struct {
	API           string  `json:"api"`
	Name          string  `json:"name"`
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes"`
	ObservedAt    int64   `json:"observedAt"`
	ResetsAt      int64   `json:"resetsAt"`
}

// Keep absent/null fields distinct from an actual reported zero.
type somaUsageWindow struct {
	API           *string  `json:"api"`
	Name          *string  `json:"name"`
	UsedPercent   *float64 `json:"usedPercent"`
	WindowMinutes *int     `json:"windowMinutes"`
	ObservedAt    *int64   `json:"observedAt"`
	ResetsAt      *int64   `json:"resetsAt"`
}

// ReadUsage fetches only Soma limits. Failure returns no windows and a reason
// safe for public output; success can return an empty array.
func ReadUsage(ctx context.Context, cfg Config) ([]UsageWindow, string) {
	if err := ValidateConnection(cfg); err != nil {
		return nil, err.Error() // ValidateConnection uses fixed messages
	}
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	data, reason := fetchUsage(ctx, cfg)
	if reason != "" {
		return nil, reason
	}
	windows, valid := projectUsage(data, time.Now().Unix(), cfg.Token)
	if ctx.Err() != nil {
		return nil, usageCancelled
	}
	if !valid {
		return nil, usageUnreadable
	}
	return windows, ""
}

func fetchUsage(ctx context.Context, cfg Config) ([]byte, string) {
	version := strconv.Itoa(wire.Version)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Endpoint, "/")+"/v1/limits", nil)
	if err != nil {
		return nil, "the Soma endpoint is not a usable URL"
	}
	setSomaHeaders(req, cfg)
	// Use a fresh connection so a stale pooled connection cannot trigger
	// a retry. No redirect may select another destination or operation.
	client := &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if cfg.Identity != nil {
		t, transportErr := cfg.Identity.transport() // never pooled: keep-alives are off
		if transportErr != nil {
			return nil, "the registered Soma key is unavailable"
		}
		client.Transport = t
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, usageCancelled
		}
		return nil, "the connection to Soma failed"
	}
	defer func() { _ = res.Body.Close() }()
	protocol := res.Header.Values(wire.HeaderProtocol)
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return nil, credentialRejected
	case http.StatusForbidden:
		return nil, "this Soma connection is limited to inference and cannot read provider usage"
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return nil, "the Soma server does not support provider usage"
	case http.StatusOK:
		if len(protocol) != 1 || protocol[0] != version {
			return nil, "the endpoint did not answer as a compatible Soma server"
		}
	default:
		return nil, "Soma did not return provider usage"
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxUsageBytes+1))
	if ctx.Err() != nil {
		return nil, usageCancelled
	}
	if err != nil || len(data) > maxUsageBytes {
		return nil, usageUnreadable
	}
	return data, ""
}

func projectUsage(data []byte, now int64, token string) ([]UsageWindow, bool) {
	var reply struct {
		Limits []somaUsageWindow `json:"limits"`
	}
	if err := json.Unmarshal(data, &reply); err != nil || reply.Limits == nil {
		return nil, false
	}
	out := make([]UsageWindow, 0, len(reply.Limits))
	seen := make(map[[2]string]bool, len(reply.Limits))
	for _, raw := range reply.Limits {
		window, ok := raw.window(now, token)
		if !ok {
			return nil, false
		}
		key := [2]string{window.API, window.Name}
		if seen[key] {
			return nil, false
		}
		seen[key] = true
		if window.ResetsAt > now && now-window.ObservedAt < usageTTL {
			out = append(out, window)
		}
	}
	return out, true
}

func (raw somaUsageWindow) window(now int64, token string) (UsageWindow, bool) {
	if raw.API == nil || raw.Name == nil || raw.UsedPercent == nil || raw.WindowMinutes == nil || raw.ObservedAt == nil || raw.ResetsAt == nil {
		return UsageWindow{}, false
	}
	w := UsageWindow{
		API: *raw.API, Name: *raw.Name, UsedPercent: *raw.UsedPercent,
		WindowMinutes: *raw.WindowMinutes, ObservedAt: *raw.ObservedAt, ResetsAt: *raw.ResetsAt,
	}
	if !usageAPI.MatchString(w.API) || !usageName.MatchString(w.Name) || strings.Contains(w.API, token) || strings.Contains(w.Name, token) {
		return UsageWindow{}, false
	}
	if !(0 <= w.UsedPercent && w.UsedPercent <= 100) || w.WindowMinutes <= 0 || w.ObservedAt <= 0 || w.ObservedAt > now || w.ResetsAt <= w.ObservedAt || w.ResetsAt > maxUsageUnix {
		return UsageWindow{}, false
	}
	return w, true
}
