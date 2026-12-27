//go:build darwin || linux

package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	hostwire "github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const sampleKey = "fixture-only-key-12345678"

func sendBuildWebhook(t *testing.T, addr, want string) {
	t.Helper()
	const body = `{"subject":"main","kind":"build.failed","key":"release-23","summary":"private-summary"}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(sampleKey))
	_, _ = io.WriteString(mac, stamp+"."+body)
	ctx, stop := context.WithTimeout(t.Context(), sessionWait)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/events/ci", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Callosum-Timestamp", stamp)
	req.Header.Set("X-Callosum-Signature", hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"dispositions":["`+want+`"]}` {
		t.Fatalf("response %s %s: %v", res.Status, got, err)
	}
}

func runBuildListener(t *testing.T, env []string, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), sessionWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, sessionBinary(t), "assistant", "listen-events", "--listen", "127.0.0.1:0", "--sources-stdin") //nolint:gosec // Built test binary, fixed arguments.
	cmd.Env = env
	cmd.Stdin = strings.NewReader(`[{"name":"ci","secret":"` + sampleKey + `"}]`)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Errorf("listener exit: %v", waitErr)
		}
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "listening=127.0.0.1:") {
		t.Fatalf("listener: %q %v", line, err)
	}
	sendBuildWebhook(t, strings.TrimSpace(strings.TrimPrefix(line, "listening=")), want)
}

func TestAssistantEventSourcesSurviveRestart(t *testing.T) {
	dir, home := workspace(t)
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("private-answer", "") })
	env := append(gateway.env(), "CALLOSUM_HOME="+home, "HOME="+t.TempDir(), "PATH="+os.Getenv("PATH"))
	assistantOK(t, "create", "ada")
	id := field(t, assistantOK(t, "assign", "ada", "Check failed builds"), "responsibility=")
	assistantOK(t, "on-event", "--source", "job", "--source", "ci", "--kind", "build.failed", id)
	runBuildListener(t, env, "started")
	runBuildListener(t, env, "duplicate")
	runCLI := func(t *testing.T, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), sessionBinary(t), args...) //nolint:gosec // Fixture arguments to our own test binary.
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", args, err, out)
		}
		return string(out)
	}
	t.Run("registered job", func(t *testing.T) {
		startSessionHost(t, dir, env)
		c, _, err := client.ForConversation(t.Context(), hostRuntime(), home, "")
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseIdleConnections()
		start, err := c.StartJob(t.Context(), hostwire.StartJobRequest{RequestID: "build-main", Command: []string{"/bin/sh", "-c", "exit 7"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"started", "duplicate"} {
			got := runCLI(t, "assistant", "watch-build", start.Job.ID)
			if !strings.Contains(got, `"Disposition":"`+want+`"`) {
				t.Fatalf("delivery: %s", got)
			}
		}
	})
	list := runCLI(t, "assistant", "events")
	var events []runtime.EventDelivery
	if err := json.Unmarshal([]byte(list), &events); err != nil || len(events) != 4 || strings.Contains(list, "private-") || strings.Contains(list, sampleKey) {
		t.Fatalf("events %q %v", list, err)
	}
	for i, source := range []string{"job", "ci"} {
		duplicate, first := events[2*i], events[2*i+1]
		if first.Source != source || first.ResponsibilityID != id || first.RunID == "" || first.RunID != duplicate.RunID || first.Disposition != "started" || duplicate.Disposition != "duplicate" {
			t.Fatalf("wrong receipts: %+v", events)
		}
		if turn := runCLI(t, "read", "conversation", first.ConversationID); !strings.Contains(turn, "private-answer") || !strings.Contains(turn, first.RunID) {
			t.Fatalf("saved answer: %s", turn)
		}
	}
	if len(gateway.requests()) != 2 {
		t.Fatalf("%d model calls, want 2", len(gateway.requests()))
	}
}
