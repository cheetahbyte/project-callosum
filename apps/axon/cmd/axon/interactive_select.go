package main

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	multiClickGap = 400 * time.Millisecond
	copyTimeout   = 2 * time.Second
)

// pressStamp remembers the last press, to tell a double and a triple click
// from single clicks.
type pressStamp struct {
	col, row, count int
	at              time.Time
}

func clipboardHelpers() [][]string {
	switch runtime.GOOS {
	case "darwin":
		return [][]string{{"pbcopy"}}
	case "linux":
		return [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}}
	}
	return nil
}

// copyWithHelper pipes text to the first clipboard program found, off the
// event loop, for terminals that ignore OSC 52.
func copyWithHelper(text string) {
	helpers := clipboardHelpers()
	if len(helpers) == 0 {
		return
	}
	go func() {
		for _, argv := range helpers {
			path, err := exec.LookPath(argv[0])
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), copyTimeout)
			cmd := exec.CommandContext(ctx, path, argv[1:]...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
			cmd.Stdin = strings.NewReader(text)
			err = cmd.Run()
			cancel()
			if err == nil {
				return
			}
		}
	}()
}
