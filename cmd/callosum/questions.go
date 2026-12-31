package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func questionCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		List   struct{} `cmd:""`
		Answer idArg    `cmd:""`
	}
	parsed, code := parseCLI("callosum question", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	rt := runtimeIn(dataDir(), "")
	if parsed.Selected().Name == "list" {
		view, err := rt.ReadUserQuestions(ctx)
		if err != nil {
			return shown(err, errOut)
		}
		return writeJSON(view, out, errOut)
	}

	data, err := io.ReadAll(io.LimitReader(os.Stdin, 32<<10))
	var answer runtime.UserAnswer
	if err != nil || len(data) == 32<<10 || json.Unmarshal(data, &answer) != nil {
		_, _ = fmt.Fprintln(errOut, "expected one JSON answer on stdin")
		return 2
	}
	return shown(rt.AnswerUserQuestion(ctx, cli.Answer.ID, answer), errOut)
}
