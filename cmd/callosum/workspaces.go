package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const createTimeout = 5 * time.Minute

const workspaceUsage = `Usage: callosum workspace create [--revision REV] [--branch NAME]
       callosum workspace cleanup enable --target BRANCH [--grace DURATION] [--delete-branch] [--github]
       callosum workspace cleanup disable
       callosum workspace cleanup keep PATH
       callosum workspace cleanup release PATH
       callosum workspace cleanup restore RETIREMENT_ID`

type workspacePathArgs struct {
	Path string `arg:""`
}

type workspaceCLI struct {
	Create struct {
		Revision string `placeholder:"REV"`
		Branch   string `placeholder:"NAME"`
	} `cmd:""`
	Cleanup struct {
		Enable struct {
			Target       string        `required:"" placeholder:"BRANCH"`
			Grace        time.Duration `default:"24h" placeholder:"DURATION"`
			DeleteBranch bool
			GitHub       bool `name:"github"`
		} `cmd:""`
		Disable struct{}          `cmd:""`
		Keep    workspacePathArgs `cmd:""`
		Release workspacePathArgs `cmd:""`
		Restore struct {
			RetirementID string `arg:""`
		} `cmd:""`
	} `cmd:""`
}

func workspaceCommand(args []string, out, errOut io.Writer) int {
	var cli workspaceCLI
	parsed, code := parseServiceSyntax(&cli, "callosum workspace", workspaceUsage, args, out, errOut)
	if parsed == nil {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	rt := hostRuntime()
	var result any
	var err error
	action := parsed.Selected().Name
	switch action {
	case "create":
		rev, branch := cli.Create.Revision, cli.Create.Branch
		switch {
		case branch != "":
			result, err = rt.CreateNamedWorkspace(ctx, rev, branch)
		case commandFlags(parsed)["branch"]:
			return syntaxMisuse(errOut, workspaceUsage)
		default:
			result, err = rt.CreateWorkspace(ctx, rev)
		}
	case "enable":
		enable := cli.Cleanup.Enable
		if enable.Target == "" || enable.Grace <= 0 {
			return syntaxMisuse(errOut, workspaceUsage)
		}
		result, err = rt.SetWorkspaceCleanup(ctx, runtime.WorkspaceCleanupPolicy{
			Enabled: true, Target: enable.Target, Grace: enable.Grace, DeleteBranch: enable.DeleteBranch, GitHub: enable.GitHub,
		})
	case "disable":
		result, err = rt.SetWorkspaceCleanup(ctx, runtime.WorkspaceCleanupPolicy{})
	case "keep", "release", "restore":
		subject, apply := cli.Cleanup.Keep.Path, rt.KeepWorkspace
		if action == "release" {
			subject, apply = cli.Cleanup.Release.Path, rt.ReleaseWorkspace
		}
		if action == "restore" {
			subject, apply = cli.Cleanup.Restore.RetirementID, rt.RestoreWorkspace
		}
		if subject == "" {
			return syntaxMisuse(errOut, workspaceUsage)
		}
		err = apply(ctx, subject)
		result = map[string]string{"action": action, "subject": subject}
	default:
		return syntaxMisuse(errOut, workspaceUsage)
	}
	if err != nil {
		return shown(err, errOut)
	}
	return writeJSON(result, out, errOut)
}
