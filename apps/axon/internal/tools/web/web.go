package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

// DefaultResults and MaxResults set the default and maximum search result counts.
const (
	DefaultResults = 8
	MaxResults     = 20
	// MaxURLs limits how many pages one call fetches in parallel.
	MaxURLs = 10
)

func init() {
	tools.Register(searchTool{})
	tools.Register(fetchTool{})
}

// inParallel runs f for every index and waits for all of them.
func inParallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(i)
		}()
	}
	wg.Wait()
}

type searchTool struct{}

func (searchTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "web_search",
		Description: "Search the web with DuckDuckGo. Returns a title, URL, and snippet for each result. Pass several queries to search different angles at once. Use fetch_content to read a result.",
		Schema: json.RawMessage(fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "queries": {"type": "array", "items": {"type": "string"}, "minItems": 1, "description": "One or more search queries."},
    "numResults": {"type": "integer", "minimum": 1, "maximum": %d, "description": "Results per query. Default %d."}
  },
  "required": ["queries"]
}`, MaxResults, DefaultResults)),
	}
}

func (searchTool) Run(ctx context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		Queries    []string `json:"queries"`
		NumResults *int     `json:"numResults"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	limit := DefaultResults
	if a.NumResults != nil {
		limit = *a.NumResults
	}
	results, err := Search(ctx, a.Queries, limit)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	sections := make([]string, len(results))
	for i, result := range results {
		sections[i] = result.Text
		if result.Err != nil {
			sections[i] = "## " + a.Queries[i] + "\n\nSearch failed: " + result.Err.Error()
		}
	}
	return core.TextResult(strings.Join(sections, "\n\n"))
}

// Result is the Markdown or error for one item in a web request.
type Result struct {
	Text string
	Err  error
}

// Search returns one result per query, in input order. A batch error indicates
// invalid arguments; a request failure is reported on its individual result.
func Search(ctx context.Context, queries []string, limit int) ([]Result, error) {
	if len(queries) == 0 {
		return nil, fmt.Errorf("invalid queries: pass at least one query")
	}
	if limit < 1 || limit > MaxResults {
		return nil, fmt.Errorf("invalid numResults: must be between 1 and %d", MaxResults)
	}
	sections := make([]Result, len(queries))
	inParallel(len(queries), func(i int) {
		query := queries[i]
		results, err := search(ctx, query, limit)
		if err != nil {
			sections[i].Err = err
			return
		}
		lines := make([]string, len(results))
		for j, r := range results {
			lines[j] = fmt.Sprintf("%d. [%s](%s)\n   %s", j+1, r.title, r.url, r.snippet)
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "No results."
		}
		sections[i].Text = "## " + query + "\n\n" + body
	})
	return sections, nil
}

type fetchTool struct{}

func (fetchTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "fetch_content",
		Description: "Fetch one or more web pages and return them as Markdown. GitHub repository, file, issue, and pull request URLs are supported. For pages that need JavaScript, render: true explicitly sends the URLs to Cloudflare Kitesurf; requires AXON_KITESURF_ACCOUNT_ID and AXON_KITESURF_API_TOKEN. Long pages are truncated: pass offset and the same render option to continue reading from a line number.",
		Schema: json.RawMessage(fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "url": {"type": "string", "description": "A single URL."},
    "urls": {"type": "array", "items": {"type": "string"}, "maxItems": %d, "description": "Several URLs to fetch at once, at most %d in all."},
    "offset": {"type": "integer", "minimum": 1, "description": "Line number to start from when continuing a truncated page."},
    "render": {"type": "boolean", "description": "Run page JavaScript through Cloudflare Kitesurf before returning Markdown. Applies to every URL. Default false; requires both AXON_KITESURF environment variables."}
  }
}`, MaxURLs, MaxURLs)),
	}
}

func (fetchTool) Run(ctx context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		URL    string   `json:"url"`
		URLs   []string `json:"urls"`
		Offset *int     `json:"offset"`
		Render bool     `json:"render"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	offset := 1
	if a.Offset != nil {
		offset = *a.Offset
	}
	var urls []string
	if a.URL != "" {
		urls = append(urls, a.URL)
	}
	urls = append(urls, a.URLs...)
	results, err := Fetch(ctx, urls, offset, a.Render, func(next int) string {
		continuation := "this url"
		if a.Render {
			continuation = "the original url, render: true,"
		}
		return fmt.Sprintf("Call fetch_content with %s and offset %d to continue.", continuation, next)
	})
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	sections := make([]string, len(results))
	failed := false
	for i, result := range results {
		sections[i] = result.Text
		if result.Err != nil {
			sections[i] = fmt.Sprintf("Could not fetch %s: %s", urls[i], result.Err)
			failed = true
		}
	}
	text := strings.Join(sections, "\n\n---\n\n")
	if a.Render && failed {
		return core.ErrorResult(text)
	}
	return core.TextResult(text)
}

// Fetch returns one result per URL, in input order. A batch error indicates
// invalid arguments; a request failure is reported on its individual result.
// continuation formats the hint for the next 1-based line if a page is truncated.
// It may be called concurrently.
func Fetch(ctx context.Context, urls []string, offset int, rendered bool, continuation func(int) string) ([]Result, error) {
	if offset < 1 {
		return nil, fmt.Errorf("invalid offset: must be at least 1")
	}
	if len(urls) == 0 {
		return nil, fmt.Errorf("pass url or urls")
	}
	if len(urls) > MaxURLs {
		return nil, fmt.Errorf("too many URLs: pass at most %d in one call, got %d", MaxURLs, len(urls))
	}
	maxLines, maxBytes := truncate.MaxLines/len(urls), truncate.MaxBytes/len(urls)
	sections := make([]Result, len(urls))
	inParallel(len(urls), func(i int) {
		p, err := fetchPage(ctx, urls[i], rendered)
		if err != nil {
			sections[i].Err = err
			return
		}
		sections[i].Text = render(p, offset-1, maxLines, maxBytes, continuation)
	})
	return sections, nil
}

func render(p page, start, maxLines, maxBytes int, continuation func(int) string) string {
	lines := strings.Split(p.text, "\n")
	start = min(start, len(lines))
	part := truncate.Head(strings.Join(lines[start:], "\n"), maxLines, maxBytes)
	content, shown := part.Text, part.LastLine
	if part.Truncated && shown == 0 {
		content, shown = cutBytes(lines[start], maxBytes), 1
	}
	end := start + shown
	note := ""
	if end < len(lines) {
		note = fmt.Sprintf("\n\n[Showing lines %d-%d of %d. %s]", start+1, end, len(lines), continuation(end+1))
	}
	return "# " + p.title + "\n\nSource: " + p.url + "\n\n" + content + note
}

// cutBytes keeps at most n bytes of s without splitting a character.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
