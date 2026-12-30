//go:build darwin || linux

package computercli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer/setup"
)

// Tests substitute a manager so the CLI never installs a real service.
var updateBackground = background.Update

const maxSetupInput = 64 << 10

func init() { actions["setup"] = setupComputer }

func setupComputer(c command, args []string) error {
	fs := flags("setup")
	batch := fs.Bool("stdin", false, "")
	if err := parse(fs, args, 0, ""); err != nil {
		return err
	}
	if !*batch {
		return errors.New("setup requires --stdin and prior approval of computer access")
	}
	return setupFromStdin(c)
}

// setupFromStdin serves a caller that already has the owner's consent.
func setupFromStdin(c command) error {
	text, err := await(c.ctx, func() (string, error) {
		b, err := io.ReadAll(io.LimitReader(c.in, maxSetupInput+1))
		return string(b), err
	})
	if err != nil {
		return err
	}
	if len(text) > maxSetupInput {
		return errors.New("too much input; give one invitation per line")
	}
	var invitations []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			invitations = append(invitations, line)
		}
	}
	status, err := setup.Run(c.ctx, setup.Options{Invitations: invitations, Update: updateBackground})
	if err != nil {
		return err
	}
	return json.NewEncoder(c.out).Encode(status)
}

// await lets Ctrl-C end a read of stdin, which cannot be cancelled. The read
// is abandoned: the command ends next.
func await(ctx context.Context, read func() (string, error)) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := read()
		done <- result{text, err}
	}()
	select {
	case <-ctx.Done():
		return "", errors.New("interrupted; nothing was changed")
	case r := <-done:
		return r.text, r.err
	}
}
