package main

import (
	"strings"

	"github.com/alecthomas/kong"
)

func hostBlankFlag(ctx *kong.Context) bool {
	for _, step := range ctx.Path {
		if step.Flag != nil {
			if value, ok := ctx.FlagValue(step.Flag).(string); ok && strings.TrimSpace(value) == "" {
				return true
			}
		}
	}
	return false
}
