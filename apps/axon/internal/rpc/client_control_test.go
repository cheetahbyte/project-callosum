package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

// scriptedServer answers each request with what reply returns for its
// method: the lines to write before the response, and the response body.
func scriptedServer(t *testing.T, reply func(method string) (before []string, body string)) *Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go func() {
		defer func() { _ = s2cW.Close() }()
		sc := bufio.NewScanner(c2sR)
		for sc.Scan() {
			var req struct {
				ID     int64  `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				return
			}
			before, body := reply(req.Method)
			for _, line := range before {
				_, _ = fmt.Fprintln(s2cW, line)
			}
			_, _ = fmt.Fprintf(s2cW, `{"id":%d,%s}`+"\n", req.ID, body)
		}
	}()
	cl := NewClient(s2cR, c2sW)
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func TestHelloReportsTheDriverOfASharedSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct{ result, want string }{
		{`"result":{"version":1,"state":{"session_id":"s"},"warnings":[],"driver":"bot"}`, "bot"},
		{`"result":{"version":1,"state":{"session_id":"s"},"warnings":[]}`, ""},
	} {
		cl := scriptedServer(t, func(string) ([]string, string) { return nil, tc.result })
		hello, err := cl.Hello(ctx)
		if err != nil || hello.Driver != tc.want || hello.State.SessionID != "s" {
			t.Errorf("hello = %+v, %v: want driver %q", hello, err, tc.want)
		}
	}
}

func TestControlChangedArrivesWithItsDriver(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := scriptedServer(t, func(string) ([]string, string) {
		return []string{`{"type":"control_changed","driver":"bot"}`}, `"result":{"session_id":"s"}`
	})
	if _, err := cl.State(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-cl.Notifications():
		if n.Type != "control_changed" || n.Driver != "bot" {
			t.Fatalf("notification = %+v", n)
		}
	case <-ctx.Done():
		t.Fatal("no control_changed notification")
	}
}

func TestTakeControlReturnsTheServersRefusal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var methods []string
	answers := []string{`"error":{"code":"epoch_conflict","message":"stale"}`, `"result":{"driver":"user"}`}
	cl := scriptedServer(t, func(method string) ([]string, string) {
		methods = append(methods, method)
		return nil, answers[len(methods)-1]
	})
	var refused *Error
	if err := cl.TakeControl(ctx); !errors.As(err, &refused) || refused.Code != "epoch_conflict" {
		t.Fatalf("first take_control: %v, want epoch_conflict", err)
	}
	if err := cl.TakeControl(ctx); err != nil {
		t.Fatalf("second take_control: %v", err)
	}
	if len(methods) != 2 || methods[0] != "take_control" {
		t.Fatalf("requests sent: %q", methods)
	}
	if !terminalapi.NotDriver(&Error{Code: "not_driver"}) || terminalapi.NotDriver(refused) || terminalapi.NotDriver(errors.New("x")) {
		t.Error("NotDriver must hold only for the not_driver code")
	}
}
