package tui

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The Program Resume Protocol (OSC 7577) tells the terminal which command
// resumes the program in its pane. Each report carries a MAC, the SHA-256 of
// the body, a colon, and the token the terminal gave the program in
// OSC7577_TOKEN, so that output the program does not control cannot forge one without the
// token (trusted programs of the same user can).
const (
	resumePrefix   = "\x1b]7577;"
	resumeMax      = 2048 // bytes of a whole sequence
	resumeArgvMax  = 64
	resumeTokenMin = 22
	resumeTokenMax = 64
)

var errResume = errors.New("osc 7577: report not representable")

// ValidResumeToken reports whether token has the form the protocol gives it:
// 22 to 64 characters of A-Z, a-z, 0-9, '_' and '-'.
func ValidResumeToken(token string) bool {
	if len(token) < resumeTokenMin || len(token) > resumeTokenMax {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// EncodeResume is the report that argv, run in the absolute directory cwd,
// resumes the program pid, sent at the Unix time now. It fails when any
// part is outside what the protocol allows.
func EncodeResume(pid int, now int64, argv []string, cwd, token string) (string, error) {
	if len(argv) == 0 || len(argv) > resumeArgvMax || !resumeArg0(argv[0]) || !resumeText(cwd) || !filepath.IsAbs(cwd) {
		return "", errResume
	}
	enc := make([]string, len(argv))
	for i, a := range argv {
		if !resumeText(a) {
			return "", errResume
		}
		enc[i] = base64.StdEncoding.EncodeToString([]byte(a))
	}
	return resumeSeal(pid, now, "argv="+strings.Join(enc, ",")+":cwd="+base64.StdEncoding.EncodeToString([]byte(cwd)), token)
}

// EncodeResumeClear is the report that the program pid can no longer be
// resumed.
func EncodeResumeClear(pid int, now int64, token string) (string, error) {
	return resumeSeal(pid, now, "clear=1", token)
}

func resumeSeal(pid int, now int64, fields, token string) (string, error) {
	if pid <= 0 || now <= 0 || !ValidResumeToken(token) {
		return "", errResume
	}
	body := "pid=" + strconv.Itoa(pid) + ":time=" + strconv.FormatInt(now, 10) + ":" + fields
	sum := sha256.Sum256([]byte(body + ":" + token))
	seq := resumePrefix + body + ":mac=" + hex.EncodeToString(sum[:]) + statusEnd
	if len(seq) > resumeMax {
		return "", errResume
	}
	return seq, nil
}

// resumeArg0 accepts an absolute path or a bare command name that is not an
// option.
func resumeArg0(s string) bool {
	if s == "" || !resumeText(s) {
		return false
	}
	if strings.HasPrefix(s, "/") {
		return filepath.IsAbs(s)
	}
	return !strings.HasPrefix(s, "-") && !strings.Contains(s, "/")
}

// resumeText accepts valid UTF-8 without C0, DEL, or C1 controls.
func resumeText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r >= 0x7f && r <= 0x9f {
			return false
		}
	}
	return true
}

// SetResumeToken enables ReportResume and ClearResume; until it is given a
// valid token, they write nothing.
func (t *Terminal) SetResumeToken(token string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ValidResumeToken(token) {
		t.resumeToken = token
	}
}

// ReportResume tells the terminal that argv, run in cwd, resumes this
// program. A command and directory equal to the last report are not sent
// again unless force is set; each report sent has a fresh time and MAC. When
// they cannot be represented, a previous report is cleared, since it no
// longer resumes what runs.
func (t *Terminal) ReportResume(argv []string, cwd string, force bool) {
	key := strings.Join(argv, "\x00") + "\x00\x00" + cwd
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.suspended || t.resumeToken == "" || !force && t.resumeKey == key {
		return
	}
	pid, now := os.Getpid(), time.Now().Unix()
	seq, err := EncodeResume(pid, now, argv, cwd, t.resumeToken)
	if err != nil {
		if t.resumeKey != "" {
			if seq, err := EncodeResumeClear(pid, now, t.resumeToken); err == nil {
				_, _ = t.out.WriteString(seq)
			}
		}
		t.resumeKey = ""
		return
	}
	t.resumeKey = key
	_, _ = t.out.WriteString(seq)
}

// ClearResume tells the terminal that nothing resumes this program, after
// the user quit it. Call it before Close.
func (t *Terminal) ClearResume() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.suspended || t.resumeToken == "" {
		return
	}
	if seq, err := EncodeResumeClear(os.Getpid(), time.Now().Unix(), t.resumeToken); err == nil {
		_, _ = t.out.WriteString(seq)
	}
	t.resumeKey = ""
}
