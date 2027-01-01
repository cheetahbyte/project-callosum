package attach

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// ImagePaths returns the paths a paste names when it consists solely of
// existing image files, as dropping files on a terminal or pasting copied
// paths produces, and nil for any other paste.
func ImagePaths(paste string) []string {
	paths, ok := splitPaths(paste)
	if !ok {
		return nil
	}
	for _, p := range paths {
		if !imageExts[strings.ToLower(filepath.Ext(p))] || !hasImageHeader(p) {
			return nil
		}
	}
	return paths
}

func hasImageHeader(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return false
	}
	head := make([]byte, 12)
	n, _ := f.Read(head)
	_, _, ok := Sniff(head[:n])
	return ok
}

// splitPaths splits text the way a shell would into absolute paths: words
// are separated by spaces or newlines, a backslash escapes the next
// character, quotes group, and file:// URLs and a leading ~/ are resolved.
func splitPaths(text string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	have := false
	var quote rune
	flush := func() bool {
		if !have {
			return true
		}
		p, ok := resolve(cur.String())
		cur.Reset()
		have = false
		if ok {
			out = append(out, p)
		}
		return ok
	}
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			have = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, have = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if !flush() {
				return nil, false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if quote != 0 || !flush() {
		return nil, false
	}
	return out, len(out) > 0
}

func resolve(word string) (string, bool) {
	if rest, ok := strings.CutPrefix(word, "file://"); ok {
		u, err := url.Parse("file://" + rest)
		if err != nil || u.Host != "" && u.Host != "localhost" {
			return "", false
		}
		word = u.Path
	}
	if rest, ok := strings.CutPrefix(word, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		word = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(word) {
		return "", false
	}
	return filepath.Clean(word), true
}
