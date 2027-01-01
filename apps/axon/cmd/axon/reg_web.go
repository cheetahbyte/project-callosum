package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/tools/web"
)

func init() {
	commands["search"] = func(args []string) int {
		return webCommand("search", args, os.Stdout, os.Stderr)
	}
	commands["fetch"] = func(args []string) int {
		return webCommand("fetch", args, os.Stdout, os.Stderr)
	}
	usageArgs["search"] = "[--limit N] QUERY [QUERY...]"
	usageArgs["fetch"] = "[--render] [--offset N] URL [URL...]"
}

func webCommand(name string, args []string, stdout, stderr io.Writer) int { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {} // Select stdout for help and stderr for usage errors.
	usage := func(w io.Writer) {
		_, _ = fmt.Fprintf(w, "usage: axon %s %s\n", name, usageArgs[name])
		fs.SetOutput(w)
		fs.PrintDefaults()
	}
	var limit, offset int
	var rendered bool
	operand := "query"
	if name == "search" {
		fs.IntVar(&limit, "limit", web.DefaultResults, fmt.Sprintf("results per query (1–%d)", web.MaxResults))
	} else {
		operand = "URL"
		fs.BoolVar(&rendered, "render", false, "render JavaScript via Cloudflare Kitesurf (requires AXON_KITESURF_ACCOUNT_ID and AXON_KITESURF_API_TOKEN)")
		fs.IntVar(&offset, "offset", 1, "line to start from in each page (1-based)")
	}
	switch err := fs.Parse(args); err {
	case flag.ErrHelp:
		usage(stdout)
		return 0
	case nil:
	default:
		usage(stderr)
		return 2
	}
	if fs.NArg() == 0 {
		_, _ = fmt.Fprintf(stderr, "axon %s: pass at least one %s\n", name, operand)
		usage(stderr)
		return 2
	}
	for _, item := range fs.Args() {
		if strings.TrimSpace(item) == "" {
			_, _ = fmt.Fprintf(stderr, "axon %s: %s must not be empty\n", name, operand)
			return 2
		}
	}

	ctx := context.Background()
	var results []web.Result
	var err error
	separator := "\n\n"
	if name == "search" {
		if limit < 1 || limit > web.MaxResults {
			_, _ = fmt.Fprintf(stderr, "axon search: --limit must be between 1 and %d\n", web.MaxResults)
			return 2
		}
		results, err = web.Search(ctx, fs.Args(), limit)
	} else {
		separator = "\n\n---\n\n"
		renderFlag := ""
		if rendered {
			renderFlag = " --render"
		}
		results, err = web.Fetch(ctx, fs.Args(), offset, rendered, func(next int) string {
			return fmt.Sprintf("Run axon fetch%s --offset %d with the original URL to continue.", renderFlag, next)
		})
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "axon %s: %s\n", name, err)
		return 2
	}
	var sections []string
	status := 0
	for i, result := range results {
		if result.Err != nil {
			_, _ = fmt.Fprintf(stderr, "axon %s: %q: %s\n", name, fs.Arg(i), result.Err)
			status = 1
			continue
		}
		sections = append(sections, result.Text)
	}
	if len(sections) > 0 {
		if _, err := fmt.Fprintln(stdout, strings.Join(sections, separator)); err != nil {
			_, _ = fmt.Fprintf(stderr, "axon %s: writing output: %s\n", name, err)
			return 1
		}
	}
	return status
}
