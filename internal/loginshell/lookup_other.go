//go:build !unix

package loginshell

import "context"

func UserShell(context.Context) string { return "" }

func (*Source) lookup(context.Context) []string { return nil }
