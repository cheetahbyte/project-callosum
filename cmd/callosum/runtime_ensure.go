package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
)

func prepareDesktopRuntime(ctx context.Context, c *client.Client, workspace string) error {
	if os.Getenv("CALLOSUM_DESKTOP_RUNTIME") != "1" {
		return nil
	}
	canonical, err := canonicalPath(workspace)
	if err != nil {
		return err
	}
	return ensureRuntime(ctx, c, canonical)
}

// A desktop launch can race the first send. The host's existing socket lock
// elects one owner. Only a successful handshake allows submission.
func ensureRuntime(ctx context.Context, c *client.Client, workspace string) error {
	ctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	defer cancel()
	_, err := hostInstance(ctx, c, workspace)
	if !errors.Is(err, client.ErrUnavailable) {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The private host outlives this short-lived client and inherits none of
	// its streams. In particular it must not hold the bridge output pipe open.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), exe, "host", "serve") //nolint:gosec // Re-executes only this executable with fixed arguments.
	cmd.Dir = workspace
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{"CALLOSUM_HOME=" + dataDir()}
	for _, key := range []string{"HOME", "USER", "PATH", "TMPDIR", "LANG"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start local runtime: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	tick := time.NewTicker(servicePoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("local runtime did not become ready: %w", ctx.Err())
		case <-tick.C:
			_, err = hostInstance(ctx, c, workspace)
			if !errors.Is(err, client.ErrUnavailable) {
				return err
			}
		}
	}
}
