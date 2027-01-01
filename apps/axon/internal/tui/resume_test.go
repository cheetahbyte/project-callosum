package tui

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"testing"
)

const testResumeToken = "dummy-token-replace-me"

func TestEncodeResumeClearVector(t *testing.T) {
	got, err := EncodeResumeClear(74877, 1795543200, testResumeToken)
	if err != nil {
		t.Fatal(err)
	}
	want := "\x1b]7577;pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93\x1b\\"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// decodeResume splits a report into its fields, checks the MAC, and decodes
// argv and cwd, as a terminal would.
func decodeResume(t *testing.T, seq, token string) (fields map[string]string, argv []string, cwd string) {
	t.Helper()
	inner, ok := strings.CutPrefix(seq, resumePrefix)
	if !ok {
		t.Fatalf("prefix missing: %q", seq)
	}
	inner, ok = strings.CutSuffix(inner, statusEnd)
	if !ok {
		t.Fatalf("terminator missing: %q", seq)
	}
	i := strings.LastIndex(inner, ":mac=")
	body, mac := inner[:i], inner[i+len(":mac="):]
	sum := sha256.Sum256([]byte(body + ":" + token))
	if mac != hex.EncodeToString(sum[:]) {
		t.Fatalf("mac mismatch in %q", seq)
	}
	fields = map[string]string{}
	for _, f := range strings.Split(body, ":") {
		k, v, _ := strings.Cut(f, "=")
		fields[k] = v
	}
	for _, a := range strings.Split(fields["argv"], ",") {
		b, err := base64.StdEncoding.DecodeString(a)
		if err != nil {
			t.Fatal(err)
		}
		argv = append(argv, string(b))
	}
	b, err := base64.StdEncoding.DecodeString(fields["cwd"])
	if err != nil {
		t.Fatal(err)
	}
	return fields, argv, string(b)
}

func TestEncodeResumeDecodes(t *testing.T) {
	argv := []string{"env", "AXON_HOME=/home/a b/.axon", "/usr/local/bin/axon", "--resume", "id,with:colons", ""}
	seq, err := EncodeResume(42, 1700000000, argv, "/tmp/wörk dir", testResumeToken)
	if err != nil {
		t.Fatal(err)
	}
	fields, gotArgv, cwd := decodeResume(t, seq, testResumeToken)
	if fields["pid"] != "42" || fields["time"] != "1700000000" {
		t.Fatalf("fields %v", fields)
	}
	if strings.Join(gotArgv, "\x00") != strings.Join(argv, "\x00") || cwd != "/tmp/wörk dir" {
		t.Fatalf("argv %q cwd %q", gotArgv, cwd)
	}
}

func TestEncodeResumeRejects(t *testing.T) {
	ok := []string{"axon"}
	many := make([]string, resumeArgvMax+1)
	for i := range many {
		many[i] = "a"
	}
	cases := []struct {
		name  string
		pid   int
		now   int64
		argv  []string
		cwd   string
		token string
	}{
		{"zero pid", 0, 1, ok, "/", testResumeToken},
		{"zero time", 1, 0, ok, "/", testResumeToken},
		{"short token", 1, 1, ok, "/", testResumeToken[:21]},
		{"long token", 1, 1, ok, "/", strings.Repeat("a", 65)},
		{"token charset", 1, 1, ok, "/", "dummy-token-replace-m!"},
		{"no argv", 1, 1, nil, "/", testResumeToken},
		{"too many args", 1, 1, many, "/", testResumeToken},
		{"relative arg0", 1, 1, []string{"bin/axon"}, "/", testResumeToken},
		{"dash arg0", 1, 1, []string{"-axon"}, "/", testResumeToken},
		{"empty arg0", 1, 1, []string{""}, "/", testResumeToken},
		{"relative cwd", 1, 1, ok, "tmp", testResumeToken},
		{"C0 in arg", 1, 1, []string{"axon", "a\nb"}, "/", testResumeToken},
		{"DEL in arg", 1, 1, []string{"axon", "a\x7f"}, "/", testResumeToken},
		{"C1 in cwd", 1, 1, ok, "/a\u009b", testResumeToken},
		{"bad UTF-8", 1, 1, []string{"axon", "\xff"}, "/", testResumeToken},
		{"too long", 1, 1, []string{"axon", strings.Repeat("x", 2000)}, "/", testResumeToken},
	}
	for _, c := range cases {
		if _, err := EncodeResume(c.pid, c.now, c.argv, c.cwd, c.token); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestEncodeResumeBoundaries(t *testing.T) {
	for _, tok := range []string{strings.Repeat("A", 22), strings.Repeat("z_-9", 16)} {
		if _, err := EncodeResume(1, 1, []string{"axon"}, "/", tok); err != nil {
			t.Errorf("token of %d bytes refused", len(tok))
		}
	}
	args := make([]string, resumeArgvMax)
	for i := range args {
		args[i] = "a"
	}
	if _, err := EncodeResume(1, 1, args, "/", testResumeToken); err != nil {
		t.Error("64 arguments refused")
	}
	// Find the longest argument that fits, and check one byte more does not.
	n := 0
	for {
		if _, err := EncodeResume(1, 1, []string{"axon", strings.Repeat("x", n+3)}, "/", testResumeToken); err != nil {
			break
		}
		n += 3
	}
	seq, err := EncodeResume(1, 1, []string{"axon", strings.Repeat("x", n)}, "/", testResumeToken)
	if err != nil || len(seq) > resumeMax || len(seq) < resumeMax-4 {
		t.Fatalf("longest report is %d bytes, err %v", len(seq), err)
	}
}

func TestReportResumeDedupAndClear(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	term := &Terminal{out: w}
	term.ReportResume([]string{"axon"}, "/", false) // no token yet
	term.SetResumeToken(testResumeToken)
	term.ReportResume([]string{"axon"}, "/", false)
	term.ReportResume([]string{"axon"}, "/", false)                  // same: skipped
	term.ReportResume([]string{"axon"}, "/", true)                   // forced
	term.ReportResume([]string{"axon", "a\nb"}, "/", false)          // unrepresentable: clears
	term.ReportResume([]string{"axon", "a\nb"}, "/", false)          // nothing reported: nothing to clear
	term.ReportResume([]string{"axon", "--resume", "x"}, "/", false) // new
	_ = w.Close()
	out, _ := io.ReadAll(r)
	seqs := strings.SplitAfter(string(out), statusEnd)
	seqs = seqs[:len(seqs)-1]
	if len(seqs) != 4 {
		t.Fatalf("got %d reports: %q", len(seqs), out)
	}
	for i, want := range []string{"argv=", "argv=", "clear=1", "argv="} {
		if !strings.Contains(seqs[i], want) {
			t.Errorf("report %d is %q, want %s", i, seqs[i], want)
		}
	}
}
