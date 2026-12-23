package computercli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func TestComputerConnectAndSend(t *testing.T) {
	target, state := pairComputer(t)
	workspace := t.TempDir()
	guest := child(t, "computer", "connect", "--state", state, "--workspace", "shared="+workspace)
	guest.Env = []string{"HOME=" + shortTempDir(t), "PATH=/usr/bin:/bin", "GORACE=atexit_sleep_ms=0"}
	startChild(t, guest)
	client, err := controlFor(target.State)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(4 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		peers, e := client.Computers(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		if len(peers) == 1 && peers[0].Connected {
			seen := map[string]bool{}
			for _, capability := range peers[0].Capabilities {
				seen[capability.Name] = true
			}
			if !seen[computer.CapTransfer] || !seen[computer.CapShell] || seen[computer.CapDesktop] {
				t.Fatalf("unexpected inventory without driver: %v", seen)
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("Computer not connected")
		}
	}
	src := t.TempDir()
	data := strings.Repeat("sample", 190000)
	if err = os.WriteFile(filepath.Join(src, "asset"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"runtime", "send", "--state", target.State, "--computer", target.Computer, "--workspace", "shared", "--source", src, "--destination", "Example.app"}
	combined(t, "", args...)
	if b, err := fs.ReadFile(os.DirFS(workspace), "Example.app/asset"); err != nil || string(b) != data {
		t.Fatalf("transfer: %d bytes, %v", len(b), err)
	}
	if _, _, code := call(t, "", args...); code == 0 {
		t.Fatal("overwrote a destination")
	}
}
