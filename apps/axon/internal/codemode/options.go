package codemode

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	defaultMaxOutputTokens = 10000
	minMaxOutputTokens     = 100
	maxMaxOutputTokens     = 100000
	minTimeoutMS           = 100
	optionsPrefix          = "# @options:"
)

// Options sets the output token budget and timeout for a script.
type Options struct {
	MaxOutputTokens int
	Timeout         time.Duration // 0: none
}

// ParseOptions reads the optional first line `# @options: {...}` of a script.
func ParseOptions(code string) (Options, error) {
	o := Options{MaxOutputTokens: defaultMaxOutputTokens}
	first, _, _ := strings.Cut(code, "\n")
	first = strings.TrimSpace(first)
	if !strings.HasPrefix(first, optionsPrefix) {
		return o, nil
	}
	var raw struct {
		MaxOutputTokens *int `json:"max_output_tokens"`
		TimeoutMS       *int `json:"timeout_ms"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(first, optionsPrefix)), &raw); err != nil {
		return Options{}, fmt.Errorf("invalid @options line: %v", err)
	}
	if v := raw.MaxOutputTokens; v != nil {
		if *v < minMaxOutputTokens || *v > maxMaxOutputTokens {
			return Options{}, fmt.Errorf("invalid @options line: max_output_tokens must be between %d and %d, got %d", minMaxOutputTokens, maxMaxOutputTokens, *v)
		}
		o.MaxOutputTokens = *v
	}
	if v := raw.TimeoutMS; v != nil {
		if *v < minTimeoutMS {
			return Options{}, fmt.Errorf("invalid @options line: timeout_ms must be at least %d, got %d", minTimeoutMS, *v)
		}
		o.Timeout = time.Duration(*v) * time.Millisecond
	}
	return o, nil
}
