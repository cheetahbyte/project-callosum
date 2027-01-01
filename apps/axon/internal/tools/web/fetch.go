package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	fetchTimeout = 30 * time.Second
	maxCached    = 20
)

type page struct {
	url, title, text string
	rendered         bool
}

type pageCache struct {
	mu    sync.Mutex
	order []string
	pages map[string]page
}

var cache = &pageCache{pages: map[string]page{}}

func (c *pageCache) get(key string) (page, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.pages[key]
	return p, ok
}

func (c *pageCache) put(key string, p page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.pages[key]; !ok {
		if len(c.order) >= maxCached {
			delete(c.pages, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.pages[key] = p
}

func statusError(rawURL string, status int) error {
	return fmt.Errorf("%s returned status %d", rawURL, status)
}

func fetchText(ctx context.Context, rawURL, accept, token string) ([]byte, error) {
	resp, err := get(ctx, rawURL, map[string]string{"Accept": accept}, token, fetchTimeout)
	if err != nil {
		return nil, err
	}
	if resp.status < 200 || resp.status > 299 {
		return nil, statusError(rawURL, resp.status)
	}
	return resp.body, nil
}

type issue struct {
	Title string  `json:"title"`
	State string  `json:"state"`
	Body  *string `json:"body"`
	User  *struct {
		Login string `json:"login"`
	} `json:"user"`
	Comments int `json:"comments"`
}

type comment struct {
	Body *string `json:"body"`
	User *struct {
		Login string `json:"login"`
	} `json:"user"`
}

func login(u *struct {
	Login string `json:"login"`
}) string {
	if u == nil {
		return "ghost"
	}
	return u.Login
}

func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// fetchGitHub reads repository files and issues from the raw and API hosts,
// since github.com pages need JavaScript. The token goes only to API requests
// built here, never to a page, a raw file, or a redirect target.
func fetchGitHub(ctx context.Context, u *url.URL) (*page, error) {
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if strings.ToLower(u.Hostname()) != "github.com" || len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return nil, nil
	}
	owner, repo := parts[0], parts[1]
	kind := ""
	var rest []string
	if len(parts) > 2 {
		kind, rest = parts[2], parts[3:]
	}
	raw := func(path string) string {
		return strings.TrimRight(GitHubRawURL, "/") + "/" + owner + "/" + repo + "/" + path
	}
	switch {
	case kind == "":
		body, err := fetchText(ctx, raw("HEAD/README.md"), "text/plain", "")
		if err != nil {
			return nil, err
		}
		return &page{url: u.String(), title: owner + "/" + repo, text: string(body)}, nil
	case kind == "blob" && len(rest) > 1:
		body, err := fetchText(ctx, raw(strings.Join(rest, "/")), "text/plain", "")
		if err != nil {
			return nil, err
		}
		return &page{url: u.String(), title: strings.Join(rest[1:], "/"), text: string(body)}, nil
	case (kind == "issues" || kind == "pull") && len(rest) > 0 && isDigits(rest[0]):
		return fetchIssue(ctx, u, owner, repo, rest[0])
	}
	return nil, nil
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func fetchIssue(ctx context.Context, u *url.URL, owner, repo, number string) (*page, error) {
	const accept = "application/vnd.github+json"
	token := os.Getenv("GITHUB_TOKEN")
	api := strings.TrimRight(GitHubAPIURL, "/") + "/repos/" + owner + "/" + repo + "/issues/" + number
	body, err := fetchText(ctx, api, accept, token)
	if err != nil {
		return nil, err
	}
	var is issue
	if err := json.Unmarshal(body, &is); err != nil {
		return nil, fmt.Errorf("%s returned an unexpected response", api)
	}
	var comments []comment
	if is.Comments > 0 {
		body, err := fetchText(ctx, api+"/comments?per_page=100", accept, token)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, &comments); err != nil {
			return nil, fmt.Errorf("%s/comments returned an unexpected response", api)
		}
	}
	sections := []string{"State: " + is.State, "**" + login(is.User) + "** wrote:\n\n" + orEmpty(is.Body)}
	for _, c := range comments {
		sections = append(sections, "**"+login(c.User)+"** commented:\n\n"+orEmpty(c.Body))
	}
	return &page{url: u.String(), title: is.Title, text: strings.Join(sections, "\n\n---\n\n")}, nil
}

func supportedType(contentType string) bool {
	t := strings.ToLower(contentType)
	if strings.HasPrefix(t, "text/") {
		return true
	}
	for _, p := range []string{"application/json", "application/xml", "application/xhtml+xml", "application/javascript"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func fetchPage(ctx context.Context, address string, rendered bool) (page, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	u, err := url.Parse(address)
	if err != nil {
		return page{}, fmt.Errorf("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return page{}, fmt.Errorf("%s is not an http or https URL", address)
	}
	if !isHTTP(u) {
		return page{}, fmt.Errorf("invalid URL")
	}
	if rendered {
		return fetchRenderedPage(ctx, u)
	}
	key := *u
	key.Fragment = ""
	if p, ok := cache.get(key.String()); ok {
		return p, nil
	}

	p, err := fetchGitHub(ctx, u)
	if err != nil {
		return page{}, err
	}
	if p == nil {
		resp, err := get(ctx, u.String(), map[string]string{"Accept": "text/markdown, text/html;q=0.9, text/plain;q=0.8, application/json;q=0.7"}, "", fetchTimeout)
		if err != nil {
			return page{}, err
		}
		if resp.status < 200 || resp.status > 299 {
			return page{}, statusError(u.String(), resp.status)
		}
		contentType := resp.header.Get("Content-Type")
		if !supportedType(contentType) {
			if contentType == "" {
				contentType = "unknown"
			}
			return page{}, fmt.Errorf("%s has unsupported content type %s", address, contentType)
		}
		body := strings.ToValidUTF8(string(resp.body), "�")
		title, text := "", body
		if strings.Contains(strings.ToLower(contentType), "html") {
			title, text = HTMLToMarkdown(body, resp.final.String())
		}
		if text == "" {
			return page{}, fmt.Errorf("%s has no readable text. The page probably needs JavaScript to render", address)
		}
		if title == "" {
			title = u.Hostname()
		}
		p = &page{url: resp.final.String(), title: title, text: text}
	}
	cache.put(key.String(), *p)
	return *p, nil
}
