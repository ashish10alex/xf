package lineage

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxExcerptRunes bounds ColumnLink.Excerpt: enough to see how a query uses
// a column, short enough for a report that lists many readers.
const maxExcerptRunes = 240

// fractionRE matches where a number goes on after its point: 1.5, 1.e42.
var fractionRE = regexp.MustCompile(`^\.(\d|[eE][+-]?\d)`)

// maskSQL is BigQuery SQL with its comments removed and every string and
// number literal replaced by "?", on one line. Query history is other
// people's SQL, and its literals can hold customer data, so what it can't
// place (an unclosed quote or comment) is left out to the end.
//
// It doesn't use project.StripSQL, which reads several dialects and takes a
// raw string's \' as its end. In GoogleSQL a backslash keeps the next quote
// inside the literal even in a raw string, and inside a `name` too.
func maskSQL(sql string) string {
	var b strings.Builder
	for i := 0; i < len(sql); {
		c, rest := sql[i], sql[i:]
		switch {
		case c == '#' || strings.HasPrefix(rest, "--"):
			b.WriteByte(' ')
			if at := strings.IndexAny(rest, "\r\n"); at >= 0 {
				i += at + 1
			} else {
				i = len(sql)
			}
		case strings.HasPrefix(rest, "/*"):
			b.WriteByte(' ')
			i = endAfter(sql, i+2, "*/")
		case c == '\'' || c == '"':
			quote := rest[:1]
			if triple := strings.Repeat(quote, 3); strings.HasPrefix(rest, triple) {
				quote = triple
			}
			b.WriteByte('?')
			i, _ = endOfQuoted(sql, i+len(quote), quote)
		case c == '`':
			end, closed := endOfQuoted(sql, i+1, "`")
			if closed {
				b.WriteString(sql[i:end])
			}
			i = end
		case c >= '0' && c <= '9':
			b.WriteByte('?')
			for i < len(sql) && (isViewIdentByte(sql[i]) || fractionRE.MatchString(sql[i:min(i+4, len(sql))])) {
				i++
			}
		case isViewIdentByte(c):
			end := i
			for end < len(sql) && isViewIdentByte(sql[end]) {
				end++
			}
			word := sql[i:end]
			i = end
			if end < len(sql) && (sql[end] == '\'' || sql[end] == '"') && stringPrefix(word) {
				continue
			}
			b.WriteString(word)
		default:
			b.WriteByte(c)
			i++
		}
	}
	masked := strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && !unicode.IsSpace(r)) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(b.String(), ""))
	return strings.Join(strings.Fields(masked), " ")
}

// endAfter is the index after the next end in sql from i, or sql's length.
func endAfter(sql string, i int, end string) int {
	if at := strings.Index(sql[i:], end); at >= 0 {
		return i + at + len(end)
	}
	return len(sql)
}

// endOfQuoted is the index after the quote that closes the text starting at
// i, and whether there is one.
func endOfQuoted(sql string, i int, quote string) (int, bool) {
	for i < len(sql) {
		switch {
		case sql[i] == '\\':
			i += 2
		case strings.HasPrefix(sql[i:], quote):
			return i + len(quote), true
		default:
			i++
		}
	}
	return len(sql), false
}

// stringPrefix reports whether word before a quote makes it a raw or bytes
// literal.
func stringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "r", "b", "rb", "br":
		return true
	}
	return false
}

// excerptSQL is the part of s, a reader's SQL from maskSQL, around the first
// of names it mentions (its start when it mentions none), at most
// maxExcerptRunes long, with "…" where it was cut.
func excerptSQL(s string, names ...string) string {
	if utf8.RuneCountInString(s) <= maxExcerptRunes {
		return s
	}
	at := 0
	for _, name := range names {
		if start, ok := NewColumnMatcher(name).find(s); ok {
			at = utf8.RuneCountInString(s[:start])
			break
		}
	}
	runes := []rune(s)
	from := max(0, min(at-maxExcerptRunes/2, len(runes)-maxExcerptRunes))
	to := from + maxExcerptRunes
	// Cut between words where one ends nearby, so no name is left in half.
	for i := from; from > 0 && i < min(from+40, at); i++ {
		if runes[i] == ' ' {
			from = i + 1
			break
		}
	}
	for i := to - 1; to < len(runes) && i > max(to-40, at); i-- {
		if runes[i] == ' ' {
			to = i
			break
		}
	}
	out := string(runes[from:to])
	if from > 0 {
		out = "…" + out
	}
	if to < len(runes) {
		out += "…"
	}
	return out
}

// find is where s first mentions the matcher's column, or its nested leaf.
func (m ColumnMatcher) find(s string) (int, bool) {
	for _, re := range []*regexp.Regexp{m.full, m.leaf} {
		if re == nil {
			continue
		}
		if at, ok := findWithBoundary(s, re); ok {
			return at, true
		}
	}
	return 0, false
}

// tableLeaf is the last part of project.dataset.table.
func tableLeaf(table string) string {
	return table[strings.LastIndexByte(table, '.')+1:]
}
