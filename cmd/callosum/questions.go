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
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	rt := runtimeIn(dataDir(), "")
	action, rest := "", args
	if len(args) > 0 {
		action, rest = args[0], args[1:]
	}
	if len(rest) == 0 && action == "list" {
		view, err := rt.ReadUserQuestions(ctx)
		if err != nil {
			return shown(err, errOut)
		}
		return writeJSON(view, out, errOut)
	}
	if len(rest) == 1 && action == "answer" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 32<<10))
		var answer runtime.UserAnswer
		if err != nil || len(data) == 32<<10 || json.Unmarshal(data, &answer) != nil {
			_, _ = fmt.Fprintln(errOut, "expected one JSON answer on stdin")
			return 2
		}
		return shown(rt.AnswerUserQuestion(ctx, rest[0], answer), errOut)
	}
	_, _ = fmt.Fprintln(errOut, "Usage: callosum question list | answer ID (JSON answer on stdin)")
	return 2
}
