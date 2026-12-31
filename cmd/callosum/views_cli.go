package main

import "github.com/alecthomas/kong"

type idArg struct {
	ID string `arg:""`
}
type runArg struct {
	RunID string `arg:""`
}
type readCLI struct {
	ProjectAgentChats struct{} `cmd:""`
	ProjectAgents     struct{} `cmd:""`
	Projects          struct{} `cmd:""`
	Threads           struct{} `cmd:""`
	Conversations     struct{} `cmd:""`
	Conversation      idArg    `cmd:""`
	Run               runArg   `cmd:""`
	Changes           struct {
		Path string `arg:""`
	} `cmd:""`
	Timeline   struct{} `cmd:""`
	Inbox      struct{} `cmd:""`
	Assistants struct{} `cmd:""`
	Assistant  struct {
		Name string `arg:""`
	} `cmd:""`
	Decision  runArg                  `cmd:""`
	Readiness struct{}                `cmd:""`
	Skills    struct{ UserOnly bool } `cmd:""`
	Today     struct{}                `cmd:""`
	Feedback  struct {
		Workspace string `arg:"" optional:""`
	} `cmd:""`
	WorkspaceCleanup struct{} `cmd:""`
	Screenshots      runArg   `cmd:""`
	Screenshot       struct {
		RunID       string `arg:""`
		OperationID string `arg:""`
	} `cmd:""`
}

func validRead(args []string) bool {
	ctx, err := newCLI("callosum read", &readCLI{}, kong.NoDefaultHelp()).Parse(args)
	if err != nil || ctx.Selected() == nil || len(args) == 0 || args[0] != ctx.Selected().Name {
		return false
	}
	if args[0] == "skills" {
		return len(args) == 1 || len(args) == 2 && args[1] == "--user-only"
	}
	count := 1
	for _, step := range ctx.Path {
		if step.Positional != nil {
			count++
		}
	}
	return len(args) == count
}
