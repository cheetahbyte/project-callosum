package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

type stdioConn struct {
	cmd    *exec.Cmd
	group  *group             // the server's process group
	cancel context.CancelFunc // ends the server's lifetime context
	stdin  *os.File
	stdout *os.File
	reader *bufio.Reader
	tmp    string // temporary working directory, or ""
}

// launch starts the server program in a process group that does not
// outlive this process, with the definition's environment and working
// directory, its stderr discarded.
func launch(ctx context.Context, def Definition) (conn, error) {
	if err := supported(); err != nil {
		return nil, err
	}
	program, env, err := def.resolve(ctx)
	if err != nil {
		return nil, err
	}
	c := &stdioConn{}
	dir := def.Cwd
	if dir == "" {
		tmp, tmpErr := os.MkdirTemp("", "callosum-mcp-")
		if tmpErr != nil {
			return nil, errors.New("no temporary working directory could be created")
		}
		c.tmp, dir = tmp, tmp
	}
	fail := func(reason string) (conn, error) {
		c.removeTmp()
		return nil, errors.New(reason)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return fail("its pipes could not be created")
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return fail("its pipes could not be created")
	}
	g, err := startGroup()
	if err != nil {
		_, _, _, _ = inR.Close(), inW.Close(), outR.Close(), outW.Close()
		return fail("its process group could not be created")
	}
	// The server lives until close, not until the call that launched it.
	life, cancel := context.WithCancel(context.Background())
	// Running the user's own definition is the purpose of --mcp-server.
	cmd := exec.CommandContext(life, program, def.Command[1:]...) //nolint:gosec // G204: the user-owned definition names the program, see LoadDefinition
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout = inR, outW // stderr is /dev/null
	g.join(cmd)
	err = cmd.Start()
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		cancel()
		g.kill()
		_, _ = inW.Close(), outR.Close()
		return fail("its program could not be launched")
	}
	c.cmd, c.group, c.cancel, c.stdin, c.stdout = cmd, g, cancel, inW, outR
	c.reader = bufio.NewReaderSize(outR, 64<<10)
	return c, nil
}

func (c *stdioConn) exchange(ctx context.Context, msg []byte) (func() ([]byte, error), func(), error) {
	// An earlier request's interruption must not cut this one short.
	_ = c.stdin.SetWriteDeadline(time.Time{})
	_ = c.stdout.SetReadDeadline(time.Time{})
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		now := time.Now()
		_ = c.stdin.SetWriteDeadline(now)
		_ = c.stdout.SetReadDeadline(now)
	})
	done := func() {
		if !stop() {
			<-interrupted
		}
	}
	if err := c.notify(ctx, msg); err != nil {
		done()
		return nil, nil, err
	}
	return c.readLine, done, nil
}

// notify writes one message as a line.
func (c *stdioConn) notify(_ context.Context, msg []byte) error {
	if _, err := c.stdin.Write(append(msg, '\n')); err != nil {
		return errors.New("stopped reading its input")
	}
	return nil
}

func (c *stdioConn) reply(ctx context.Context, msg []byte) error { return c.notify(ctx, msg) }

func (*stdioConn) negotiated(string) {}

// readLine reads one message line of at most maxMessageBytes.
func (c *stdioConn) readLine() ([]byte, error) {
	var line []byte
	for {
		part, err := c.reader.ReadSlice('\n')
		line = append(line, part...)
		switch {
		case len(line) > maxMessageBytes:
			return nil, errTooLarge
		case err == nil:
			return bytes.TrimSpace(line), nil
		case errors.Is(err, io.EOF):
			return nil, errClosed
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, errClosed
		}
	}
}

func (c *stdioConn) close(grace bool) {
	cmd := c.cmd
	_ = c.stdin.Close()
	exited := make(chan struct{})
	go func() {
		// The error only restates how the process ended.
		_ = cmd.Wait()
		close(exited)
	}()
	if grace {
		select {
		case <-exited:
		case <-time.After(closeGrace):
		}
	}
	c.group.kill()
	<-exited
	c.cancel()
	_ = c.stdout.Close()
	c.removeTmp()
}

func (c *stdioConn) removeTmp() {
	if c.tmp != "" {
		_ = os.RemoveAll(c.tmp)
	}
}
