package web

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	searchTimeout = 15 * time.Second
	searchBase    = "https://html.duckduckgo.com/html/"
)

type searchResult struct {
	title, url, snippet string
}

var (
	resultAnchor = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?s)class="result__a"[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)
	})
	resultSnippet = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?s)class="result__snippet"[^>]*>(.*?)</a>`) })
	adClass       = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[^"]*\bresult--ad\b`) })
)

// resultURL unwraps DuckDuckGo's redirect links, which carry the page in uddg.
func resultURL(href string) string {
	base, _ := url.Parse(searchBase)
	u, err := base.Parse(decode(href))
	if err != nil {
		return ""
	}
	target := u.String()
	if strings.HasSuffix(u.Hostname(), "duckduckgo.com") {
		target = u.Query().Get("uddg")
	}
	if !strings.HasPrefix(target, "http:") && !strings.HasPrefix(target, "https:") {
		return ""
	}
	return target
}

func parseResults(page string, limit int) []searchResult {
	var results []searchResult
	for _, block := range strings.Split(page, `<div class="result `)[1:] {
		if adClass().MatchString(block) {
			continue
		}
		anchor := resultAnchor().FindStringSubmatch(block)
		if anchor == nil {
			continue
		}
		target := resultURL(anchor[1])
		if target == "" {
			continue
		}
		snippet := ""
		if m := resultSnippet().FindStringSubmatch(block); m != nil {
			snippet = stripTags(m[1])
		}
		results = append(results, searchResult{title: stripTags(anchor[2]), url: target, snippet: snippet})
		if len(results) >= limit {
			break
		}
	}
	return results
}

func search(ctx context.Context, query string, limit int) ([]searchResult, error) {
	u, err := url.Parse(SearchURL)
	if err != nil {
		return nil, errors.New("invalid search URL")
	}
	q := u.Query()
	q.Set("q", query)
	u.RawQuery = q.Encode()
	resp, err := get(ctx, u.String(), map[string]string{"Accept": "text/html"}, "", searchTimeout)
	if err != nil {
		return nil, err
	}
	if resp.status == 202 {
		return nil, errors.New("duckduckgo asked for a bot check instead of returning results. Wait a minute and search again")
	}
	if resp.status < 200 || resp.status > 299 {
		return nil, fmt.Errorf("DuckDuckGo search failed with status %d", resp.status)
	}
	return parseResults(string(resp.body), limit), nil
}
