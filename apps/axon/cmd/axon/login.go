package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/cheetahbyte/axon/internal/config"
	"golang.org/x/term"
)

const loginArgs = "[--device] [--token <token>] [--model upstream/id] <url>"

type loginOpts struct {
	url    string
	model  string
	token  string
	device bool
}

func init() {
	commands["login"] = loginCommand
	usageArgs["login"] = loginArgs
}

func loginCommand(args []string) int {
	opts, ok := parseLoginArgs(args)
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: axon login", loginArgs)
		return 2
	}
	if err := login(context.Background(), opts, os.Stdin, os.Stderr, oauthDeps{}); err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return 0
}

func parseLoginArgs(args []string) (loginOpts, bool) {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // Invalid arguments may contain credentials.
	model := fs.String("model", "", "")
	token := fs.String("token", "", "")
	device := fs.Bool("device", false, "")

	var positional []string
	rest := args
	for len(rest) > 0 {
		if rest[0] == "--" {
			positional = append(positional, rest[1:]...)
			break
		}
		if err := fs.Parse(rest); err != nil {
			return loginOpts{}, false
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	if len(positional) != 1 || positional[0] == "" {
		return loginOpts{}, false
	}
	valid := true
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "model" && *model == "" {
			valid = false
		}
		if f.Name == "token" && *token == "" {
			valid = false
		}
	})
	if !valid || (*device && *token != "") {
		return loginOpts{}, false
	}
	return loginOpts{
		url:    positional[0],
		model:  *model,
		token:  *token,
		device: *device,
	}, true
}

func login(ctx context.Context, opts loginOpts, in *os.File, out io.Writer, deps oauthDeps) error { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	fd := int(in.Fd())
	tty := term.IsTerminal(fd)
	if opts.model == "" && !tty {
		return errors.New("specify --model upstream/id for noninteractive login")
	}
	token := strings.TrimSpace(opts.token)
	if token == "" && !opts.device {
		token = strings.TrimSpace(os.Getenv("SOMA_TOKEN"))
	}
	if token == "" {
		var err error
		if opts.device {
			token, err = loginDevice(ctx, opts.url, out, deps)
		} else {
			token, err = loginPKCE(ctx, opts.url, out, deps)
		}
		if errors.Is(err, errOAuthUnsupported) {
			token, err = promptLoginToken(in, out, fd, tty)
		}
		if err != nil {
			return err
		}
	}
	cfg, err := config.Discover(ctx, opts.url, token)
	if err != nil {
		return errors.New("could not discover models; check the Soma URL and token")
	}
	models := cfg.ModelRefs()
	if len(models) == 0 {
		return errors.New("the Soma server offered no models")
	}
	model := opts.model
	if model == "" {
		model, err = selectLoginModel(in, out, models, token)
		if err != nil {
			return err
		}
	} else if !slices.Contains(models, model) {
		return errors.New("requested model is not offered by the Soma server")
	}
	if err := config.SaveConnection(config.Root(), opts.url, token, model); err != nil {
		return errors.New("could not save the Soma connection")
	}
	_, _ = fmt.Fprintln(out, "Soma connection saved.")
	if _, settings, err := config.LoadSettings(); err == nil && settings.DefaultModel != "" && settings.DefaultModel != model {
		_, _ = fmt.Fprintln(out, "Note: defaultModel in settings.json overrides the login selection. Remove it to use the selected model.")
	}
	return nil
}

func promptLoginToken(_ *os.File, out io.Writer, fd int, tty bool) (string, error) {
	if !tty {
		return "", errors.New("set SOMA_TOKEN or pass --token for noninteractive login")
	}
	_, _ = fmt.Fprint(out, "Soma token: ")
	b, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(out)
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("could not read Soma token")
	}
	return strings.TrimSpace(string(b)), nil
}

func selectLoginModel(in io.Reader, out io.Writer, models []string, token string) (string, error) {
	for i, m := range models {
		_, _ = fmt.Fprintf(out, "%d. %q\n", i+1, strings.ReplaceAll(m, token, "[redacted]"))
	}
	_, _ = fmt.Fprint(out, "Default model (number): ")
	s := bufio.NewScanner(in)
	if !s.Scan() {
		return "", errors.New("no model selected")
	}
	n, err := strconv.Atoi(strings.TrimSpace(s.Text()))
	if err != nil || n < 1 || n > len(models) {
		return "", errors.New("invalid model selection")
	}
	return models[n-1], nil
}
