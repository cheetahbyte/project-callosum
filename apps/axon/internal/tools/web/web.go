package web

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

// DefaultResults and MaxResults set the default and maximum search result counts.
const (
	DefaultResults = 8
	MaxResults     = 20
	// MaxURLs limits how many pages one call fetches in parallel.
	MaxURLs = 10
)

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
