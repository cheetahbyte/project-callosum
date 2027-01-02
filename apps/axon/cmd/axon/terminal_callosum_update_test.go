package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"
)

func TestCallosumUpdateWarnings(t *testing.T) {
	if got := callosumUpdateWarnings(client.HostInfo{Version: "0.3.1"}); len(got) != 0 {
		t.Fatalf("expected no warnings, got %v", got)
	}
	pending := callosumUpdateWarnings(client.HostInfo{Version: "0.3.1", UpdatePending: true, UpdateAvailable: true, LatestVersion: "0.4.0"})
	if len(pending) != 1 || !strings.Contains(pending[0], "restart when idle") {
		t.Fatalf("unexpected pending warning: %v", pending)
	}
	avail := callosumUpdateWarnings(client.HostInfo{Version: "0.3.1", UpdateAvailable: true, LatestVersion: "0.4.0"})
	if len(avail) != 1 || !strings.Contains(avail[0], "v0.4.0") || !strings.Contains(avail[0], "v0.3.1") {
		t.Fatalf("unexpected available warning: %v", avail)
	}
}
