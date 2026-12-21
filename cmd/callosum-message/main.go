// callosum-message serves the personal Slack adapter on IPv4 loopback.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/message"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stderr)
	cancel()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("callosum-message", flag.ContinueOnError)
	// Use a static usage error: never print unexpected arguments, even if a
	// user accidentally supplied a raw secret on the command line.
	f.SetOutput(io.Discard)
	var opts message.SlackOptions
	f.StringVar(&opts.AppID, "app", "", "Slack app ID")
	f.StringVar(&opts.TeamID, "team", "", "Slack team ID")
	f.StringVar(&opts.UserID, "user", "", "allowed Slack user ID")
	f.StringVar(&opts.ChannelID, "channel", "", "allowed Slack channel ID")
	f.StringVar(&opts.Workspace, "workspace", "", "host's canonical workspace")
	f.StringVar(&opts.ConversationID, "conversation", "", "full conversation ID")
	f.StringVar(&opts.ReceiptDir, "receipts", "", "persistent private receipt directory")
	base := f.String("host", "", "HTTPS hosted runtime URL")
	pair := f.String("enrollment-file", "", "private file containing a dedicated enrollment JSON object")
	secret := f.String("signing-secret-file", "", "private file containing the Slack app signing secret")
	port := f.Int("port", 8765, "loopback port (0 selects a free port)")
	if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
		f.SetOutput(out)
		f.PrintDefaults()
		return nil
	} else if err != nil || f.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("invalid callosum-message arguments; see --help")
	}
	host, signingSecret, err := connect(*base, *pair, *secret)
	if err != nil {
		return err
	}
	defer host.CloseIdleConnections()
	opts.SigningSecret = signingSecret
	adapter, err := message.NewSlack(host, opts)
	if err != nil {
		return err
	}
	defer func() { _ = adapter.Close() }()
	return serve(ctx, adapter, *port, out)
}

func connect(base, pair, secret string) (*client.Client, string, error) {
	material, err := privateFile(pair)
	if err != nil {
		return nil, "", errors.New("cannot read private hosted enrollment file")
	}
	var enrollment remote.Enrollment
	if err = json.Unmarshal(material, &enrollment); err != nil {
		return nil, "", errors.New("invalid hosted enrollment")
	}
	c, err := client.NewRemote(base, enrollment)
	if err != nil {
		return nil, "", errors.New("invalid hosted URL or enrollment")
	}
	material, err = privateFile(secret)
	if err != nil {
		return nil, "", errors.New("cannot read private Slack signing secret file")
	}
	return c, strings.TrimSpace(string(material)), nil
}

func privateFile(path string) ([]byte, error) {
	const limit = 16 << 10
	// Refuse symlinks, special files and group/world-accessible material.
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("secret file must be regular and private")
	}
	f, err := os.Open(path) //nolint:gosec // This is an explicit operator-selected secret file, checked before and after opening.
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("secret file changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(b) > limit {
		return nil, errors.New("secret file too large")
	}
	return b, err
}

func serve(ctx context.Context, adapter http.Handler, port int, out io.Writer) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return errors.New("cannot listen on IPv4 loopback")
	}
	srv := &http.Server{
		Handler: adapter, ReadHeaderTimeout: time.Second, ReadTimeout: 2 * time.Second,
		WriteTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	_, _ = fmt.Fprintf(out, "Slack adapter listening on %s%s\n", ln.Addr(), message.SlackPath)
	select {
	case <-ctx.Done():
		wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		if shutdownErr := srv.Shutdown(wait); shutdownErr != nil {
			_ = srv.Close()
		}
		err = <-done
	case err = <-done:
	}
	if !errors.Is(err, http.ErrServerClosed) {
		return errors.New("loopback listener stopped unexpectedly")
	}
	return nil
}
