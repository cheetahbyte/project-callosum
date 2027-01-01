package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestOpenLinkRunsTheOpenerWithOneArgument(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "urls")
	script := filepath.Join(dir, "opener.sh")
	body := "#!/bin/sh\nprintf '%s|%s\\n' \"$#\" \"$1\" >> \"$OPENER_OUT\"\n"
	if err := os.WriteFile(script, []byte(body), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENER_OUT", out)
	linkOpener = script
	t.Cleanup(func() { linkOpener = "" })
	raw := "https://x.y/a?b=1&c=$(touch%20pwned);rm"
	if err := openLink(raw); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(out)
		if string(data) == "1|"+raw+"\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("opener got %q", data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("the URL went through a shell")
	}
}

func TestOpenLinkRefusesOtherSchemes(t *testing.T) {
	linkOpener = "/nonexistent/opener"
	t.Cleanup(func() { linkOpener = "" })
	for _, raw := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://x.y", "-h", "x.y", ""} {
		if err := openLink(raw); !errors.Is(err, errLinkScheme) {
			t.Errorf("%q: %v", raw, err)
		}
	}
	if err := openLink("https://x.y"); err == nil || errors.Is(err, errLinkScheme) {
		t.Errorf("an allowed scheme should reach the opener: %v", err)
	}
}

func TestLinkHost(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.com/a": "example.com",
		"http://h.io:8080/":     "h.io:8080",
		"mailto:a@b.c?subject":  "b.c",
		"mailto:x":              "link",
	} {
		if got := linkHost(raw); got != want {
			t.Errorf("%q: %q want %q", raw, got, want)
		}
	}
}

func TestClickNeedsPressAndReleaseOnOneCell(t *testing.T) {
	a := &attachUI{}
	a.click(tui.Click{Col: 3, Row: 4})
	if a.press == nil {
		t.Fatal("press not recorded")
	}
	a.click(tui.Click{Col: 4, Row: 4, Release: true})
	if a.press != nil {
		t.Fatal("drag left the press recorded")
	}
	a.click(tui.Click{Col: 4, Row: 4, Release: true})
	if a.attachHint != "" {
		t.Fatalf("release without a press: %q", a.attachHint)
	}
}
