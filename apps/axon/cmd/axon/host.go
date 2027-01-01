package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/host"
)

// defaultGrace is how long a headless host waits with no client and no
// running operation before it exits.
const defaultGrace = 30 * time.Second

func init() {
	commands["host"] = hostCommand
	usageArgs["host"] = "[--resume <id>] [--model <ref>] [--effort <level>] [--ro] | list (same as axon --headless)"
}

// hostCommand keeps `axon host` for existing scripts; `axon --headless`
// runs the same host.
func hostCommand(args []string) int {
	if len(args) > 0 && args[0] == "list" {
		return hostListCommand()
	}
	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	resume := fs.String("resume", "", "session id to resume")
	model := fs.String("model", "", "provider/model")
	effort := fs.String("effort", "", "thinking level")
	ro := fs.Bool("ro", false, "start in read-only mode")
	grace := fs.Duration("grace", defaultGrace, "idle grace period with zero clients before exiting")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var readOnly *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "ro" {
			readOnly = ro
		}
	})
	return runHeadless(app.Options{Resume: *resume, Model: *model, Thinking: *effort, ReadOnly: readOnly}, *grace)
}

// runHeadless hosts one session on its Unix socket without a terminal. It
// prints the host metadata as one JSON line once clients can connect.
func runHeadless(options app.Options, grace time.Duration) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	options.Cwd = logicalDir(cwd)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// A host started from a terminal outlives it. Catching SIGHUP, unlike
	// ignoring it, leaves the default for the commands the session runs.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)

	err = host.Run(ctx, host.ServeOptions{
		AxonHome:    config.Root(),
		GracePeriod: grace,
		App:         options,
		OnReady: func(info host.Info) {
			b, _ := json.Marshal(info)
			_, _ = fmt.Fprintln(os.Stdout, string(b))
			_ = os.Stdout.Close()
		},
	})
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return 0
}

// logicalDir prefers $PWD, which keeps symlinks, when it names dir.
func logicalDir(dir string) string {
	pwd := os.Getenv("PWD")
	if pwd == "" || dir == "" {
		return dir
	}
	a, err := os.Stat(pwd) // #nosec G703 -- path is the user-supplied workspace path
	if err != nil {
		return dir
	}
	if b, err := os.Stat(dir); err == nil && os.SameFile(a, b) {
		return pwd
	}
	return dir
}

func hostListCommand() int {
	infos, err := host.List(config.Root())
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon host list:", err)
		return 1
	}
	b, _ := json.MarshalIndent(infos, "", "  ")
	fmt.Println(string(b))
	return 0
}
