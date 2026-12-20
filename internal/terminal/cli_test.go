package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTurnsShareConversation(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) { s.answer([]string{"blue", "you said blue"}[n]) })
	p.setenv(t)
	cli := &CLI{Path: callosumBin}
	var first collect
	res, err := cli.Send(t.Context(), Turn{Prompt: "remember blue"}, first.observe)
	if err != nil || res.Outcome != "completed" || res.ExitCode != 0 || res.Conversation == "" || res.Run == "" || first.text() != "blue" {
		t.Fatalf("first turn: %+v, %v, text %q", res, err, first.text())
	}
	var second collect
	res2, err := cli.Send(t.Context(), Turn{Prompt: "what did I say?", Conversation: res.Conversation}, second.observe)
	if err != nil || res2.Outcome != "completed" || res2.Conversation != res.Conversation || res2.Run == res.Run || second.text() != "you said blue" {
		t.Fatalf("second turn: %+v, %v, text %q", res2, err, second.text())
	}
	if got, want := p.texts(1), []string{"remember blue", "blue", "what did I say?"}; !slices.Equal(got, want) {
		t.Fatalf("second request messages %q, want %q", got, want)
	}
	if res2.Elapsed == "" || res2.Tokens == "" {
		t.Errorf("report not parsed: %+v", res2)
	}
}

func TestTextArrivesBeforeNextChunk(t *testing.T) {
	seen := make(chan struct{})
	p := newProvider(t, func(_ int, s *stream) {
		s.text("first ")
		select {
		case <-seen:
		case <-time.After(wait):
			t.Error("first chunk was not observed while the stream paused")
		}
		s.answer("second")
	})
	p.setenv(t)
	var c collect
	var once bool
	res, err := (&CLI{Path: callosumBin}).Send(t.Context(), Turn{Prompt: "stream"}, func(e Event) {
		c.observe(e)
		if !once && strings.Contains(c.text(), "first") {
			once = true
			close(seen)
		}
	})
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("%+v, %v", res, err)
	}
	if c.text() != "first second" {
		t.Fatalf("text %q, want it once and whole", c.text())
	}
}

func TestCancelKeepsConversation(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) {
		if n == 0 {
			s.text("partial")
			s.block()
			return
		}
		s.answer("continued")
	})
	p.setenv(t)
	cli := &CLI{Path: callosumBin}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var c collect
	res, err := cli.Send(ctx, Turn{Prompt: "long task"}, func(e Event) {
		c.observe(e)
		if strings.Contains(c.text(), "partial") {
			cancel()
		}
	})
	if err != nil || res.Outcome != "cancelled" || res.ExitCode != 130 || res.Conversation == "" || res.Killed || c.text() != "partial" {
		t.Fatalf("cancelled turn: %+v, %v, text %q", res, err, c.text())
	}
	var next collect
	res2, err := cli.Send(t.Context(), Turn{Prompt: "go on", Conversation: res.Conversation}, next.observe)
	if err != nil || res2.Outcome != "completed" || next.text() != "continued" {
		t.Fatalf("follow-up: %+v, %v, text %q", res2, err, next.text())
	}
	msgs := p.texts(1)
	if len(msgs) != 3 || msgs[0] != "long task" || !strings.Contains(msgs[1], "partial") || msgs[2] != "go on" {
		t.Fatalf("follow-up messages %q", msgs)
	}
}

func TestProviderFailureKeepsPartialText(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.text("partial") }) // ends without settling
	p.setenv(t)
	var c collect
	res, err := (&CLI{Path: callosumBin}).Send(t.Context(), Turn{Prompt: "fail"}, c.observe)
	if err != nil || res.Outcome != "failed" || res.ExitCode != 1 || c.text() != "partial" {
		t.Fatalf("%+v, %v, text %q", res, err, c.text())
	}
	if !slices.ContainsFunc(c.notices(), func(n string) bool { return strings.HasPrefix(n, "callosum: ") }) {
		t.Fatalf("no diagnostic among notices %q", c.notices())
	}
}

// fakeCommand writes an executable shell script standing in for callosum.
func fakeCommand(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "callosum")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil { //nolint:gosec // The test's own script must be executable.
		t.Fatal(err)
	}
	return path
}

func TestStubbornCommandIsKilled(t *testing.T) {
	bin := fakeCommand(t, `trap '' INT
echo "conversation=c1 run=r1" >&2
while :; do sleep 0.05; done
`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start := time.Now()
	res, err := (&CLI{Path: bin, Grace: 200 * time.Millisecond}).Send(ctx, Turn{Prompt: "x"}, func(e Event) {
		if e.Conversation == "c1" {
			cancel()
		}
	})
	if err != nil || !res.Killed || res.Conversation != "c1" || res.Outcome != "" {
		t.Fatalf("%+v, %v", res, err)
	}
	if elapsed := time.Since(start); elapsed > wait {
		t.Fatalf("took %v", elapsed)
	}
}

func TestUnknownOutputIsShownAndCharactersStayWhole(t *testing.T) {
	// é is split across two writes; the stderr line is not the command's.
	bin := fakeCommand(t, `printf 'caf\303' ; sleep 0.05 ; printf '\251!'
echo "something unexpected" >&2
printf 'no newline at end' >&2
exit 3
`)
	var c collect
	res, err := (&CLI{Path: bin}).Send(t.Context(), Turn{Prompt: "x"}, c.observe)
	if err != nil || res.ExitCode != 3 || c.text() != "café!" {
		t.Fatalf("%+v, %v, text %q", res, err, c.text())
	}
	for _, e := range c.events {
		if e.Kind == EventText && !utf8.ValidString(e.Text) {
			t.Errorf("text event %q splits a character", e.Text)
		}
	}
	if got := c.notices(); !slices.Equal(got, []string{"something unexpected", "no newline at end"}) {
		t.Fatalf("notices %q", got)
	}
}

func TestMissingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "callosum")
	_, err := (&CLI{Path: missing}).Send(t.Context(), Turn{Prompt: "x"}, func(Event) {})
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("error %v does not name %s", err, missing)
	}
	if err := (&CLI{Path: missing}).Inspect(t.Context(), "", os.Stdout, os.Stderr, "resume"); err == nil {
		t.Fatal("inspect with a missing binary succeeded")
	}
}

func TestPromptsThatLookLikeArguments(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("ok") })
	p.setenv(t)
	cli := &CLI{Path: callosumBin}
	var conversation string
	prompts := []string{"resume", "history", "ask", "steer", "handoff", "--read-only", "-x"}
	for i, prompt := range prompts {
		res, err := cli.Send(t.Context(), Turn{Prompt: prompt}, func(Event) {})
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("prompt %q: %+v, %v", prompt, res, err)
		}
		if got := p.texts(i); !slices.Equal(got, []string{prompt}) {
			t.Fatalf("prompt %q sent as %q", prompt, got)
		}
		conversation = res.Conversation
	}
	res, err := cli.Send(t.Context(), Turn{Prompt: "resume", Conversation: conversation, Budget: Budget{MaxRequests: 4}}, func(Event) {})
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("follow-up resume: %+v, %v", res, err)
	}
	if got := p.texts(len(prompts)); got[len(got)-1] != "resume" {
		t.Fatalf("follow-up sent as %q", got)
	}
	// The command cannot take these (see turnArgs): nothing is sent.
	for _, turn := range []Turn{
		{Prompt: "resume", Budget: Budget{MaxCalls: 4}},
		{Prompt: "handoff", Budget: Budget{MaxRequests: 4}},
		{Prompt: "ask", Budget: Budget{MaxRequests: 4}},
		{Prompt: "steer", Budget: Budget{Timeout: time.Minute}},
	} {
		if _, err := cli.Send(t.Context(), turn, func(Event) {}); !errors.Is(err, ErrUnsendable) {
			t.Fatalf("%+v: error %v", turn, err)
		}
	}
	if n := len(p.requests()); n != len(prompts)+1 {
		t.Fatalf("%d requests", n)
	}
}

func TestLateFollowUpIsUnsendable(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("answer") })
	p.setenv(t)
	cli := &CLI{Path: callosumBin}
	res, err := cli.Send(t.Context(), Turn{Prompt: "primary"}, func(Event) {})
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("primary: %+v, %v", res, err)
	}
	var c collect
	res, err = cli.Send(t.Context(), Turn{Prompt: "late question", Conversation: res.Conversation, FollowUpRun: res.Run}, c.observe)
	if !errors.Is(err, ErrUnsendable) || res.Run != "" || len(p.requests()) != 1 ||
		!strings.Contains(strings.Join(c.notices(), "\n"), "nothing was sent") {
		t.Fatalf("late follow-up: %+v, %v, %d model requests, notices %q", res, err, len(p.requests()), c.notices())
	}
}

func TestInspectShowsSavedConversation(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("noted") })
	p.setenv(t)
	cli := &CLI{Path: callosumBin}
	res, err := cli.Send(t.Context(), Turn{Prompt: "remember this"}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	var out, diag strings.Builder
	if err := cli.Inspect(t.Context(), "", &out, &diag, "resume", res.Conversation); err != nil || !strings.Contains(out.String(), "user: remember this") {
		t.Fatalf("%v: %q %q", err, out.String(), diag.String())
	}
	if err := cli.Inspect(t.Context(), "", &out, &diag, "resume", "no-such-id"); err == nil {
		t.Fatal("unknown conversation succeeded")
	}
}
