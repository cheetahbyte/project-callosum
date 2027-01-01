package main

import (
	"io"
	"testing"
)

func TestRPCStdioAndDefaultTransportAcceptSessionOptions(t *testing.T) {
	for _, prefix := range [][]string{nil, {"stdio"}} {
		args := append([]string{}, prefix...)
		args = append(args, "--model", "demo/model", "--resume", "last", "--ro=false", "--effort", "high")
		o, err := parseRPC(args, io.Discard)
		if err != nil || o.Model != "demo/model" || o.Resume != "last" || o.ReadOnly == nil || *o.ReadOnly || o.Thinking != "high" {
			t.Errorf("session options not preserved for %q: %v", args, err)
		}
	}
}

func TestRPCRejectsUnknownTransportAndPositionalPrompts(t *testing.T) {
	for _, args := range [][]string{{"http"}, {"stdio", "hello"}, {"stdio", "stdio"}, {"--ro", "stdio"}} {
		if _, err := parseRPC(args, io.Discard); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
