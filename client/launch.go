//go:build darwin || linux

package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	launchPoll      = 50 * time.Millisecond
	launchLimit     = 45 * time.Second
	launchGrace     = 2 * time.Second
	maxLaunchOutput = 4 << 10
)

type LaunchOptions struct {
	Options
	Executable string
	Env        []string
}

func OpenOrStart(ctx context.Context, opts LaunchOptions) (c *Client, started bool, err error) {
	if err = opts.check(); err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, launchLimit)
	defer cancel()
	if c, err = Open(ctx, opts.Options); !errors.Is(err, ErrUnavailable) {
		return c, false, err
	}
	p, err := launch(opts)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = p.output.Close() }()
	return p.await(ctx, opts.Options)
}

func (o LaunchOptions) check() error {
	if o.Workspace == "" || o.Socket != "" {
		return errors.New("starting a host needs a workspace and its default socket")
	}
	if !filepath.IsAbs(o.Executable) {
		return fmt.Errorf("the host executable %q must be an absolute path", o.Executable)
	}
	info, err := os.Stat(o.Executable)
	if err != nil {
		return fmt.Errorf("find the host executable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("the host executable %q is not an executable file", o.Executable)
	}
	return nil
}

type launched struct {
	pid    int
	exited chan struct{}
	output *os.File
}

func launch(opts LaunchOptions) (*launched, error) {
	dataDir, err := resolveDataDir(opts.DataDir)
	if err != nil {
		return nil, err
	}
	workspace, err := resolveWorkspace(opts.Workspace)
	if err != nil {
		return nil, err
	}
	output, err := os.CreateTemp("", "callosum-host-")
	if err != nil {
		return nil, fmt.Errorf("start the host: %w", err)
	}
	_ = os.Remove(output.Name())
	cmd := exec.Command(opts.Executable, "host", "serve") //nolint:gosec,noctx // The caller names the executable, and the host must outlive ctx.
	cmd.Dir, cmd.Stdout, cmd.Stderr = workspace, output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, key := range []string{"HOME", "USER", "PATH", "TMPDIR", "LANG"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = slices.Concat(cmd.Env, opts.Env, []string{"CALLOSUM_HOME=" + dataDir})
	if err = cmd.Start(); err != nil {
		_ = output.Close()
		return nil, fmt.Errorf("start the host: %w", err)
	}
	p := &launched{pid: cmd.Process.Pid, exited: make(chan struct{}), output: output}
	go func() {
		_ = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

func (p *launched) await(ctx context.Context, opts Options) (*Client, bool, error) {
	tick := time.NewTicker(launchPoll)
	defer tick.Stop()
	exited, gaveUp := p.exited, (<-chan time.Time)(nil)
	for {
		c, err := Open(ctx, opts)
		if err == nil {
			if c.host.PID == p.pid || exited == nil {
				return c, c.host.PID == p.pid, nil
			}
			c.Close()
		} else if ctx.Err() == nil && !errors.Is(err, ErrUnavailable) {
			return nil, false, err
		}
		select {
		case <-ctx.Done():
			return nil, false, fmt.Errorf("the started host (process %d) does not answer yet; nothing was sent: %w%s", p.pid, ctx.Err(), p.printed())
		case <-exited:
			exited, gaveUp = nil, time.After(launchGrace)
		case <-gaveUp:
			return nil, false, fmt.Errorf("%w: the started host exited; nothing was sent%s", ErrUnavailable, p.printed())
		case <-tick.C:
		}
	}
}

func (p *launched) printed() string {
	info, err := p.output.Stat()
	if err != nil {
		return ""
	}
	size := min(info.Size(), maxLaunchOutput)
	text, _ := io.ReadAll(io.NewSectionReader(p.output, info.Size()-size, size))
	if out := strings.TrimSpace(strings.ToValidUTF8(string(text), "")); out != "" {
		return "; it printed: " + out
	}
	return ""
}
