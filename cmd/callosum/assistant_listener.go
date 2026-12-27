package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func eventListener(args []string, in io.Reader, out, diag io.Writer) int {
	flags := flag.NewFlagSet("listen-events", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	address := flags.String("listen", "", "")
	stdin := flags.Bool("sources-stdin", false, "")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *address == "" || !*stdin {
		return eventUsage(diag)
	}
	sources, err := readEventSources(in)
	if err != nil {
		return shown(err, diag)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var readyErr error
	err = hostRuntime().ServeWebhooks(ctx, *address, sources, runtime.EventOptions{}, func(bound string) {
		_, readyErr = fmt.Fprintf(out, "listening=%s\n", bound)
		if readyErr != nil {
			stop()
		}
	})
	if readyErr != nil {
		return shown(readyErr, diag)
	}
	if errors.Is(err, context.Canceled) {
		return 0
	}
	return shown(err, diag)
}

func readEventSources(in io.Reader) ([]runtime.WebhookSource, error) {
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil || len(data) > limit {
		return nil, errors.New("could not read webhook registrations (maximum 64 KiB)")
	}
	var items []struct{ Name, Secret string }
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&items) != nil || len(items) == 0 || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected a JSON array of webhook registrations with name and secret on stdin")
	}
	sources := make([]runtime.WebhookSource, len(items))
	for i, item := range items {
		sources[i] = runtime.WebhookSource{Name: item.Name, Secret: []byte(item.Secret)}
	}
	return sources, nil
}
