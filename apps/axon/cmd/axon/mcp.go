package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/mcp"
	"github.com/cheetahbyte/soma/pkg/auth"
)

func init() {
	commands["mcp"] = mcpCommand
}

const mcpUsage = "usage: axon mcp list\n       axon mcp login <server>"

func mcpCommand(args []string) int {
	switch {
	case len(args) == 1 && args[0] == "list":
		return mcpList()
	case len(args) == 2 && args[0] == "login":
		return mcpLogin(args[1])
	}
	fmt.Fprintln(os.Stderr, mcpUsage)
	return 2
}

func mcpList() int {
	root := config.Root()
	servers, warnings := mcp.LoadConfig(root)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "axon:", w)
	}
	if len(servers) == 0 {
		fmt.Printf("No enabled MCP servers are configured in ~/.agents/mcp.json or %s/mcp.json.\n", root)
		return 0
	}
	for _, s := range servers {
		kind, status := "stdio", "-"
		if !s.Stdio() {
			kind = "http"
			auth, err := mcp.AuthOf(root, s)
			status = string(auth)
			if err != nil {
				status += ": " + err.Error()
			}
		}
		fmt.Printf("%s\t%s\t%s\t%s\n", s.Name, kind, status, s.Exposure)
	}
	return 0
}

func mcpLogin(name string) int {
	root := config.Root()
	servers, warnings := mcp.LoadConfig(root)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "axon:", w)
	}
	for _, s := range servers {
		if s.Name != name {
			continue
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err := mcp.Login(ctx, root, s, mcp.LoginOptions{OpenBrowser: auth.OpenBrowser, Out: os.Stderr})
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "axon: login cancelled")
			return 130
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "axon:", err)
			return 1
		}
		fmt.Printf("Logged in to %s.\n", name)
		return 0
	}
	fmt.Fprintf(os.Stderr, "axon: no enabled MCP server named %q in ~/.agents/mcp.json or %s/mcp.json\n", name, root)
	return 1
}
