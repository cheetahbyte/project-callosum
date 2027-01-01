package main

import (
	"context"
	"errors"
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

func webCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Listen    string `default:"127.0.0.1:8787" placeholder:"IP:PORT"`
		Socket    string `required:"" placeholder:"PATH"`
		TokenFile string `required:"" placeholder:"FILE"`
	}
	parsed, code := parseCLI("callosum web", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	if !filepath.IsAbs(cli.Socket) || cli.TokenFile == "" {
		return syntaxMisuse(errOut, contextSyntax(parsed))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveWeb(ctx, cli.Listen, cli.Socket, cli.TokenFile, out); err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	return 0
}

func serveWeb(ctx context.Context, address, socket, tokenFile string, out io.Writer) error {
	token, err := readToken(tokenFile)
	if err != nil {
		return err
	}
	c := client.New(socket)
	defer c.CloseIdleConnections()
	s, err := web.Listen(ctx, address, token, c)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Callosum API:", s.URL())
	return s.Wait()
}

func readToken(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", errors.New("could not open the token file directory")
	}
	defer func() { _ = root.Close() }()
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
		return "", errors.New("could not read the API token")
	}
	return strings.TrimSpace(string(data)), nil
}
