package edit

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A run maps output bytes of a folded text back to the source. An identity
// run maps byte for byte; any other run maps as a whole to [orig, origEnd),
// so a match may not start or end inside it.
type run struct {
	out, n        int
	orig, origEnd int
	identity      bool
}

type foldedText struct {
	text string
	runs []run
}

// fold strips trailing whitespace from each line and maps quote, dash, and
// space variants, compatibility forms, and decomposed Latin letters to one
// form each, recording where every output byte came from.
func fold(s string) foldedText { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	var b strings.Builder
	b.Grow(len(s))
	var runs []run
	emitIdentity := func(start, end int) {
		if start == end {
			return
		}
		if k := len(runs) - 1; k >= 0 && runs[k].identity && runs[k].origEnd == start && runs[k].out+runs[k].n == b.Len() {
			runs[k].n += end - start
			runs[k].origEnd = end
		} else {
			runs = append(runs, run{out: b.Len(), n: end - start, orig: start, origEnd: end, identity: true})
		}
		b.WriteString(s[start:end])
	}
	emitMapped := func(start, end int, text string) {
		runs = append(runs, run{out: b.Len(), n: len(text), orig: start, origEnd: end})
		b.WriteString(text)
	}

	for ls := 0; ls <= len(s); {
		le := strings.IndexByte(s[ls:], '\n')
		if le < 0 {
			le = len(s)
		} else {
			le += ls
		}
		te := ls + len(strings.TrimRightFunc(s[ls:le], unicode.IsSpace))
		plain := ls
		for i := ls; i < te; {
			if s[i] < utf8.RuneSelf && (i+1 == te || s[i+1] < utf8.RuneSelf) {
				i++
				continue
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			j := i + size
			text, mapped := "", false
			if r != utf8.RuneError || size > 1 {
				c := r
				for j < te && s[j] >= utf8.RuneSelf {
					mark, msize := utf8.DecodeRuneInString(s[j:])
					composed, ok := compositions[[2]rune{c, mark}]
					if !ok {
						break
					}
					c, j = composed, j+msize
				}
				if c != r {
					text, mapped = mapRune(c)
					if !mapped {
						text, mapped = string(c), true
					}
				} else if r >= utf8.RuneSelf {
					text, mapped = mapRune(r)
				}
			}
			if mapped {
				emitIdentity(plain, i)
				emitMapped(i, j, text)
				plain = j
			}
			i = j
		}
		emitIdentity(plain, te)
		if le == len(s) {
			break
		}
		emitIdentity(le, le+1)
		ls = le + 1
	}
	return foldedText{text: b.String(), runs: runs}
}

func mapRune(r rune) (string, bool) {
	switch {
	case r == '\u2018' || r == '\u2019' || r == '\u201a' || r == '\u201b':
		return "'", true
	case r >= '\u201c' && r <= '\u201f':
		return `"`, true
	case r >= '\u2010' && r <= '\u2015' || r == '\u2212':
		return "-", true
	case r == '\u00a0' || r >= '\u2000' && r <= '\u200a' || r == '\u202f' || r == '\u205f' || r == '\u3000':
		return " ", true
	case r >= '\uff01' && r <= '\uff5e':
		return string(r - 0xFEE0), true
	case r == '\u2024':
		return ".", true
	case r == '\u2025':
		return "..", true
	case r == '\u2026':
		return "...", true
	}
	if lig, ok := ligatures[r]; ok {
		return lig, true
	}
	return "", false
}

var ligatures = map[rune]string{
	'\ufb00': "ff",
	'\ufb01': "fi",
	'\ufb02': "fl",
	'\ufb03': "ffi",
	'\ufb04': "ffl",
}

// find counts source matches for every occurrence of needle, overlapping
// ones included, whose ends fall on run boundaries.
func (f *foldedText) find(needle string) (found matches) {
	if needle == "" {
		return found
	}
	for from := 0; from <= len(f.text); {
		i := strings.Index(f.text[from:], needle)
		if i < 0 {
			break
		}
		s := from + i
		if start, end, ok := f.source(s, s+len(needle)); ok {
			found.add(start, end)
		}
		from = s + 1
	}
	return found
}

func (f *foldedText) source(s, e int) (start, end int, ok bool) {
	at := func(off int) run {
		k := sort.Search(len(f.runs), func(k int) bool { return f.runs[k].out+f.runs[k].n > off })
		return f.runs[k]
	}
	first, last := at(s), at(e-1)
	switch {
	case first.identity:
		start = first.orig + s - first.out
	case s != first.out:
		return 0, 0, false
	default:
		start = first.orig
	}
	switch {
	case last.identity:
		end = last.orig + e - last.out
	case e != last.out+last.n:
		return 0, 0, false
	default:
		end = last.origEnd
	}
	return start, end, true
}
