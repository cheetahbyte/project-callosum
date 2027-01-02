package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	sdk "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/update"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

const (
	webAddress   = "127.0.0.1:8787"
	webStartWait = 10 * time.Second
)

func webCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Serve struct {
			Listen string `default:"127.0.0.1:8787" placeholder:"IP:PORT"`
			Page   string `placeholder:"DIR"`
		} `cmd:"" default:"withargs"`
		Open struct{} `cmd:""`
	}
	parsed, code := parseCLI("callosum web", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home, err := webHome()
	switch {
	case err != nil:
	case parsed.Command() == "open":
		err = openWeb(ctx, home, out)
	default:
		page := cli.Serve.Page
		if page == "" {
			page = webPage(home)
		}
		checker := update.New(update.Options{DataDir: home})
		defer checker.Close()
		err = serveWeb(ctx, web.Options{Address: cli.Serve.Listen, DataDir: home, Page: page, Launch: launchHost(home), UpdateChecker: checker}, out)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	return 0
}

func launchHost(home string) web.Launch {
	return func(ctx context.Context, workspace string) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		c, _, err := sdk.OpenOrStart(ctx, sdk.LaunchOptions{Options: sdk.Options{Workspace: workspace, DataDir: home}, Executable: exe})
		if err != nil {
			return err
		}
		c.Close()
		return nil
	}
}

func webHome() (string, error) {
	dir := dataDir()
	if !filepath.IsAbs(dir) {
		return "", errors.New("CALLOSUM_HOME must be an absolute path")
	}
	return canonicalPath(dir)
}

func webPage(home string) string {
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			page := filepath.Join(filepath.Dir(exe), "..", "share", "callosum", "web")
			if _, err = os.Stat(filepath.Join(page, "index.html")); err == nil {
				return page
			}
		}
	}
	return filepath.Join(home, "web")
}

func serveWeb(ctx context.Context, opts web.Options, out io.Writer) error {
	s, err := web.Listen(ctx, opts)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Callosum:", s.URL())
	return s.Wait()
}

func openWeb(ctx context.Context, home string, out io.Writer) error {
	if _, err := os.Stat(filepath.Join(webPage(home), "index.html")); err != nil {
		return errors.New("the web page is not installed; run scripts/install-web.sh in the Callosum repository")
	}
	url := "http://" + webAddress
	if err := ensureWeb(ctx, url, home); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, url)
	opener := "xdg-open"
	if goruntime.GOOS == "darwin" {
		opener = "open"
	}
	if err := exec.CommandContext(ctx, opener, url).Run(); err != nil {
		return fmt.Errorf("could not open a browser; open %s yourself", url)
	}
	return nil
}

func ensureWeb(ctx context.Context, url, home string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	built, err := os.Stat(exe)
	if err != nil {
		return err
	}
	running, answers := webInfo(ctx, url)
	if answers {
		if running.DataDir != home {
			return fmt.Errorf("%s already serves %s; stop process %d first", url, running.DataDir, running.PID)
		}
		if !built.ModTime().After(running.Started) {
			return nil
		}
		if err = syscall.Kill(running.PID, syscall.SIGTERM); err != nil {
			return fmt.Errorf("could not replace the older web server (process %d): %w", running.PID, err)
		}
	}
	return startWeb(ctx, exe, url, home, running.PID)
}

func startWeb(ctx context.Context, exe, url, home string, replaces int) error {
	ctx, cancel := context.WithTimeout(ctx, webStartWait)
	defer cancel()
	for replaces != 0 {
		if _, answers := webInfo(ctx, url); !answers {
			break
		}
		if !pause(ctx) {
			return fmt.Errorf("the older web server (process %d) did not stop", replaces)
		}
	}
	var said strings.Builder
	cmd := exec.CommandContext(context.WithoutCancel(ctx), exe, "web", "serve")
	cmd.Dir, cmd.Env = home, append(os.Environ(), "CALLOSUM_HOME="+home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	log, err := os.CreateTemp("", "callosum-web-")
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	_ = os.Remove(log.Name())
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start the web server: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	for {
		if info, answers := webInfo(ctx, url); answers && info.DataDir == home {
			return nil
		}
		select {
		case <-exited:
			_, _ = io.Copy(&said, io.NewSectionReader(log, 0, 4<<10))
			return fmt.Errorf("the web server did not start: %s", strings.TrimSpace(said.String()))
		default:
		}
		if !pause(ctx) {
			return errors.New("the web server does not answer")
		}
	}
}

func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(servicePoll):
		return true
	}
}

func webInfo(ctx context.Context, url string) (web.Info, bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var info web.Info
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/info", nil)
	if err != nil {
		return info, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return info, false
	}
	defer func() { _ = resp.Body.Close() }()
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&info)
	return info, err == nil && resp.StatusCode == http.StatusOK && info.PID > 1
}
