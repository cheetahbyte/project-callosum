package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const createTimeout = 5 * time.Minute

func workspaceCommand(args []string, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	rt := hostRuntime()
	flags := flag.NewFlagSet("workspace", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var result any
	var err error
	switch {
	case len(args) > 0 && args[0] == "create":
		rev := flags.String("revision", "", "")
		branch, ok := parseWorkspaceBranch(flags, args[1:])
		if !ok {
			return workspaceUsage(errOut)
		}
		if branch != "" {
			result, err = rt.CreateNamedWorkspace(ctx, *rev, branch)
		} else {
			result, err = rt.CreateWorkspace(ctx, *rev)
		}
	case len(args) >= 2 && args[0] == "cleanup":
		switch args[1] {
		case "enable":
			var policy runtime.WorkspaceCleanupPolicy
			flags.StringVar(&policy.Target, "target", "", "")
			flags.DurationVar(&policy.Grace, "grace", 24*time.Hour, "")
			flags.BoolVar(&policy.DeleteBranch, "delete-branch", false, "")
			flags.BoolVar(&policy.GitHub, "github", false, "")
			if flags.Parse(args[2:]) != nil || flags.NArg() != 0 || policy.Target == "" || policy.Grace <= 0 {
				return workspaceUsage(errOut)
			}
			policy.Enabled = true
			result, err = rt.SetWorkspaceCleanup(ctx, policy)
		case "disable":
			if len(args) != 2 {
				return workspaceUsage(errOut)
			}
			result, err = rt.SetWorkspaceCleanup(ctx, runtime.WorkspaceCleanupPolicy{})
		case "keep", "release", "restore":
			if len(args) != 3 || args[2] == "" {
				return workspaceUsage(errOut)
			}
			switch args[1] {
			case "keep":
				err = rt.KeepWorkspace(ctx, args[2])
			case "release":
				err = rt.ReleaseWorkspace(ctx, args[2])
			case "restore":
				err = rt.RestoreWorkspace(ctx, args[2])
			}
			result = map[string]string{"action": args[1], "subject": args[2]}
		default:
			return workspaceUsage(errOut)
		}
	default:
		return workspaceUsage(errOut)
	}
	if err != nil {
		return shown(err, errOut)
	}
	return writeJSON(result, out, errOut)
}

func workspaceUsage(errOut io.Writer) int {
	_, _ = fmt.Fprintln(errOut, usage)
	return 2
}

func parseWorkspaceBranch(flags *flag.FlagSet, args []string) (string, bool) {
	var branch string
	flags.Func("branch", "new local branch", func(name string) error {
		if name == "" {
			return flag.ErrHelp
		}
		branch = name
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return "", false
	}
	return branch, true
}
