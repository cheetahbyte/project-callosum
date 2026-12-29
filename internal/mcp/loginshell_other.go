//go:build !unix

package mcp

import "context"

func loginPATH(context.Context) string { return "" }
