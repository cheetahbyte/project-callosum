//go:build darwin || linux

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

func TestScreenshotsOfOneRunAreReadLocallyAndFromAPairedHost(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("Tested.") })
	dir, env, host, serving, ada := servePersonalHost(t, p)
	defer stopHost(t, host)
	mac := pairMac(t, dir, env, serving)
	_, diag, code := mac.run(t, "chat", ada, "Test the app")
	if code != 0 {
		t.Fatalf("chat = %d %s", code, diag)
	}
	run := field(t, diag, "run=")
	png := string(append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 0xff, '\n'}, 1000)...))
	data := ""
	for _, v := range env {
		if home, ok := strings.CutPrefix(v, "CALLOSUM_HOME="); ok {
			data = home
		}
	}
	if !filepath.IsAbs(data) {
		t.Fatalf("no data directory in %q", env)
	}
	for _, id := range []string{run, "other-run"} {
		if err := desktop.SaveEvidence(data, id, "op-"+id, []byte(png)); err != nil {
			t.Fatal(err)
		}
	}

	// Another directory: the chat's run is not of this checkout.
	elsewhere := t.TempDir()
	list, diag, code := runChild(t, elsewhere, env, "read", "screenshots", run)
	if code != 0 || !strings.HasPrefix(list, `{"version":1,"run_id":"`+run+`","screenshots":[{"operation_id":"op-`+run+`"`) || strings.Contains(list, "other-run") || strings.Contains(list, data) {
		t.Fatalf("local list = %d %s %s", code, list, diag)
	}
	if hosted, hostDiag, hostCode := mac.run(t, "screenshots", ada, run); hostCode != 0 || hosted != list {
		t.Errorf("hosted list = %d %s %s, want %s", hostCode, hosted, hostDiag, list)
	}
	if got, readDiag, readCode := runChild(t, elsewhere, env, "read", "screenshot", run, "op-"+run); readCode != 0 || got != png {
		t.Errorf("local screenshot = %d, %d bytes, %s", readCode, len(got), readDiag)
	}
	if got, readDiag, readCode := mac.run(t, "screenshot", ada, run, "op-"+run); readCode != 0 || got != png {
		t.Errorf("hosted screenshot = %d, %d bytes, %s", readCode, len(got), readDiag)
	}

	if got, readDiag, readCode := runChild(t, dir, env, "read", "screenshot", run, "op-other-run"); readCode != 1 || got != "" || readDiag == "" || strings.Contains(readDiag, data) {
		t.Errorf("another run's screenshot = %d %q %s", readCode, got, readDiag)
	}
	for _, args := range [][]string{{"screenshots", ada, "other-run"}, {"screenshot", ada, "other-run", "op-other-run"}, {"screenshot", ada, run, "op-other-run"}} {
		if got, readDiag, readCode := mac.run(t, args...); readCode != 1 || got != "" || readDiag == "" || strings.Contains(readDiag, data) {
			t.Errorf("%v = %d %q %s", args, readCode, got, readDiag)
		}
	}
	for _, args := range [][]string{{"read", "screenshots"}, {"read", "screenshot", run}, {"read", "screenshot", run, "a", "b"}} {
		if _, _, usageCode := runChild(t, dir, env, args...); usageCode != 2 {
			t.Errorf("%v = %d, want usage", args, usageCode)
		}
	}
}
