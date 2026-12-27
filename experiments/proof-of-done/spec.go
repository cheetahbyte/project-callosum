package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	testLink   = regexp.MustCompile("\\[`Test\\w+`\\]\\([^)]*\\)")
	testPrefix = regexp.MustCompile("^`Test\\w+`: ")
)

// criterionOf reads an acceptance case and removes the names of its tests.
func criterionOf(base string, d definition) (string, error) {
	text, err := os.ReadFile(filepath.Join(base, "docs/specs", d.spec)) //nolint:gosec // G304: a file of the pinned revision
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(text)) {
		if strings.HasPrefix(line, "- ") && strings.Contains(line, d.phrase) {
			line = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(line), "- "), "[x] ")
			line = testPrefix.ReplaceAllString(testLink.ReplaceAllString(line, ""), "")
			line = strings.ReplaceAll(line, ". ;", ";")
			return d.lead + strings.TrimRight(strings.TrimSpace(line), " ,;"), nil
		}
	}
	return "", errors.New("no acceptance case for " + d.id)
}
