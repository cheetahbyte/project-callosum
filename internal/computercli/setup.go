//go:build darwin || linux

package computercli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer"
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
	if *batch {
		return setupFromStdin(c)
	}
	return guidedSetup(c)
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

func guidedSetup(c command) error {
	in := bufio.NewReaderSize(io.LimitReader(c.in, maxSetupInput), 8<<10)
	invitations, err := askInvitations(c, in)
	if err != nil {
		return err
	}
	status, err := setup.Run(c.ctx, setup.Options{
		Invitations: invitations, Update: updateBackground,
		Confirm: func(ctx context.Context, access setup.Access) error { return askConsent(ctx, c.out, in, access) },
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(c.out, `
Paired. The connector service (%s) is running and starts at login.
That does not prove it can reach the runtime: check there that this computer
is listed as connected. It can take up to 30 seconds.
`, status.Label)
	if runtime.GOOS == "darwin" {
		_, _ = fmt.Fprintf(c.out, "\nIf it is not connected:\n%s\n", setup.LocalNetworkHelp)
	}
	return nil
}

func askInvitations(c command, in *bufio.Reader) ([]string, error) {
	restore, err := hideInput(c.in)
	if err != nil {
		return nil, err
	}
	defer restore()
	_, _ = fmt.Fprintln(c.out, "Connect this computer to a Callosum runtime. Nothing changes before you confirm.\nPaste an invitation and press Enter. It is not shown on a terminal.")
	var invitations []string
	for {
		prompt := "Invitation: "
		if len(invitations) > 0 {
			prompt = "Another invitation, or just Enter to continue: "
		}
		_, _ = fmt.Fprint(c.out, prompt)
		line, err := readLine(c.ctx, in)
		ended := errors.Is(err, io.EOF)
		if err != nil && !ended {
			return nil, err
		}
		if line != "" {
			if _, parseErr := computer.ParsePairingToken(line); parseErr == nil {
				invitations = append(invitations, line)
			} else {
				_, _ = fmt.Fprintln(c.out, "That is not a complete invitation; paste all of it again.")
			}
		}
		if ended || line == "" {
			_, _ = fmt.Fprintln(c.out)
			return invitations, nil
		}
	}
}

func askConsent(ctx context.Context, out io.Writer, in *bufio.Reader, access setup.Access) error {
	var b strings.Builder
	if len(access.New) == 0 {
		b.WriteString("These invitations are already connected. This makes sure the connector runs.\n")
	} else {
		b.WriteString("You are about to give these runtimes access to this computer:\n")
	}
	for _, addr := range access.New {
		_, _ = fmt.Fprintf(&b, "  %q (new)\n", addr) // quoted: an invitation is untrusted text
	}
	for _, addr := range access.Existing {
		_, _ = fmt.Fprintf(&b, "  %q (has access already)\n", addr)
	}
	_, _ = fmt.Fprintf(&b, `
Each of them, and the agents it runs, can act as your user %q:
  - run any command, and read, change and send any file you can
  - see and control the desktop if Cua Driver is installed
This is not limited to the shared folders and is not a sandbox.

Shared folders:
`, access.User)
	for _, ws := range access.Workspaces {
		note := ""
		if ws.Create {
			note = " (will be created)"
		}
		_, _ = fmt.Fprintf(&b, "  %s = %q%s\n", ws.Name, ws.Path, note)
	}
	switch {
	case access.Running:
		b.WriteString("\nThe running connector is restarted if it changes, which interrupts its current work.\n")
	case access.Installed:
		b.WriteString("\nThe connector is stopped now. It is started again for all runtimes above.\n")
	default:
		b.WriteString("\nA connector service starts now and whenever you log in.\n")
	}
	b.WriteString("Type yes to allow this: ")
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	answer, err := readLine(ctx, in)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if !strings.EqualFold(answer, "yes") {
		return setup.ErrDeclined
	}
	return nil
}

// readLine returns a trimmed line, with io.EOF if it is the last one.
func readLine(ctx context.Context, in *bufio.Reader) (string, error) {
	return await(ctx, func() (string, error) {
		line, err := in.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return "", errors.New("that line is too long for an invitation")
		}
		return strings.TrimSpace(string(line)), err
	})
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

// hideInput stops a terminal from showing what is typed until restore.
func hideInput(in io.Reader) (restore func(), err error) {
	file, ok := in.(*os.File)
	if !ok {
		return func() {}, nil
	}
	fd := int(file.Fd())
	before, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return func() {}, nil //nolint:nilerr // stdin is not a terminal, so nothing is shown
	}
	hidden := *before
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ECHONL
	if err := unix.IoctlSetTermios(fd, setTermios, &hidden); err != nil {
		return nil, fmt.Errorf("could not hide the invitation: %w", err)
	}
	return func() { _ = unix.IoctlSetTermios(fd, setTermios, before) }, nil
}
