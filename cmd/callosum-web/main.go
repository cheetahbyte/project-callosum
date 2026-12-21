// callosum-web explicitly serves one hosted workspace in a local browser.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "callosum-web:", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("callosum-web", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Invalid arguments can contain mistyped credentials.
	addr := flags.String("listen", "127.0.0.1:8787", "literal loopback IP and port")
	socket := flags.String("socket", "", "absolute path to an already served Callosum host socket (required)")
	file := flags.String("token-file", "", "private file containing the browser token (required)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(errOut)
			flags.Usage()
			return nil
		}
		return errors.New("invalid options")
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*socket) || *file == "" {
		return errors.New("supply --socket with an absolute path and --token-file; see --help")
	}
	token, err := readToken(*file)
	if err != nil {
		return err
	}
	c := client.New(*socket)
	defer c.CloseIdleConnections()
	s, err := web.Listen(ctx, *addr, token, c)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Callosum web:", s.URL())
	return s.Wait()
}

func readToken(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", errors.New("could not open the token file directory")
	}
	defer func() { _ = root.Close() }()
	// Nonblocking open prevents a misplaced FIFO from hanging startup.
	f, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("could not open the token file")
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Mode().Perm()&0o077 != 0 {
		return "", errors.New("the token file must be a regular file with no group or other permissions")
	}
	const limit = 128
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil || len(data) == limit {
		return "", errors.New("could not read the browser token")
	}
	return strings.TrimSpace(string(data)), nil
}
