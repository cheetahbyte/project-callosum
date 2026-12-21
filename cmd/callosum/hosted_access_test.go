//go:build darwin || linux

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

func TestHostAccessCommands(t *testing.T) {
	ws := t.TempDir()
	env := []string{"CALLOSUM_HOME=" + shortHome(t)}
	server := spawn(t, ws, env, "host", "serve", "--listen", "127.0.0.1:0")
	server.await(t, "host remote serving https://127.0.0.1:")
	out, pairErr, code := runChild(t, ws, env, "host", "pair", "browser")
	if code != 0 {
		t.Fatalf("pair: %d, %s", code, pairErr)
	}
	var enrolled remote.Enrollment
	if err := json.Unmarshal([]byte(out), &enrolled); err != nil || enrolled.Token == "" || enrolled.Name != "browser" || enrolled.Fingerprint == "" {
		t.Fatal("pair should write one enrollment to stdout")
	}
	list, listErr, code := runChild(t, ws, env, "host", "list")
	if code != 0 || !strings.Contains(list, "browser") || !strings.Contains(list, "active") {
		t.Fatal("list did not report active client")
	}
	revoke, revokeErr, code := runChild(t, ws, env, "host", "revoke", "browser")
	if code != 0 {
		t.Fatalf("revoke: %d, %s", code, revokeErr)
	}
	revokedList, revokedErr, code := runChild(t, ws, env, "host", "list")
	if code != 0 || !strings.Contains(revokedList, "revoked") {
		t.Fatal("list did not report the revocation")
	}
	stopped := stopHost(t, server)
	for _, output := range []string{pairErr, list, listErr, revoke, revokeErr, revokedList, revokedErr, stopped} {
		if strings.Contains(output, enrolled.Token) {
			t.Fatal("enrollment leaked outside the pair response")
		}
	}
}

func TestHostAccessRejectsCredentialArgument(t *testing.T) {
	const sentinel = "cal1.synthetic.credential-sentinel"
	out, errOut, code := runChild(t, t.TempDir(), nil, "host", "pair", "--token", sentinel, "browser")
	if code != 2 || strings.Contains(out+errOut, sentinel) {
		t.Fatal("credential option was accepted or echoed")
	}
}
