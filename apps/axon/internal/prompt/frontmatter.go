package prompt

import "strings"

func parseFrontmatter(src string) (map[string]string, string) {
	fields, _, body := Frontmatter(src)
	return fields, body
}

// Frontmatter is parseFrontmatter plus YAML block lists: a key with an empty
// value followed by lines "  - item" gets those items in lists. fields keeps
// the key with an empty value. Skills keep using parseFrontmatter, unchanged.
func Frontmatter(src string) (fields map[string]string, lists map[string][]string, body string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	src = strings.TrimPrefix(src, "\xef\xbb\xbf")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	fields = map[string]string{}
	if !strings.HasPrefix(src, "---\n") {
		return fields, nil, src
	}
	rest := src[4:]
	var block []string
	closed := false
	for {
		line, after, found := strings.Cut(rest, "\n")
		if strings.TrimRight(line, " \t") == "---" {
			closed = true
			body = after
			break
		}
		block = append(block, line)
		if !found {
			break
		}
		rest = after
	}
	if !closed {
		return fields, nil, src
	}
	for i := 0; i < len(block); i++ {
		line := block[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if style := blockStyle(value); style != 0 {
			var parts []string
			for i+1 < len(block) && (block[i+1] == "" || block[i+1][0] == ' ' || block[i+1][0] == '\t') {
				i++
				parts = append(parts, strings.TrimSpace(block[i]))
			}
			sep := " "
			if style == '|' {
				sep = "\n"
			}
			value = strings.TrimSpace(strings.Join(parts, sep))
		} else {
			value = unquote(value)
			if value == "" {
				var items []string
				for i+1 < len(block) && isListItem(block[i+1]) {
					i++
					items = append(items, unquote(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(block[i]), "-"))))
				}
				if items != nil {
					if lists == nil {
						lists = map[string][]string{}
					}
					lists[key] = items
				}
			}
		}
		fields[key] = value
	}
	return fields, lists, body
}

func isListItem(line string) bool {
	t := strings.TrimSpace(line)
	return t == "-" || strings.HasPrefix(t, "- ")
}

func blockStyle(v string) byte {
	switch v {
	case ">", ">-", ">+", "|", "|-", "|+":
		return v[0]
	}
	return 0
}

func unquote(v string) string {
	if len(v) < 2 {
		return v
	}
	q := v[0]
	if (q != '"' && q != '\'') || v[len(v)-1] != q {
		return v
	}
	inner := v[1 : len(v)-1]
	if q == '\'' {
		return strings.ReplaceAll(inner, "''", "'")
	}
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '\\' && i+1 < len(inner) {
			i++
			switch inner[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case '"', '\\', '/':
				b.WriteByte(inner[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(inner[i])
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
