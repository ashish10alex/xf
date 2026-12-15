package navigate

import "bytes"

var blockCommentClose = []byte("*/")

// span is a byte range [start, end) of a source file.
type span struct{ start, end int }

var jsSpanStart = func() [256]bool {
	var t [256]bool
	t['-'] = true
	t['/'] = true
	t['$'] = true
	t['c'] = true
	t['j'] = true
	return t
}()

// jsSpans returns the parts of a sqlx file that hold JavaScript: the bodies of
// its config { … } and js { … } blocks and the inside of every ${ … }. The
// rest is SQL. Unterminated blocks run to the end of the file, which is what
// a half-typed buffer needs.
func jsSpans(src []byte) []span {
	var out []span
	n := len(src)
	for i := 0; i < n; {
		for i < n && !jsSpanStart[src[i]] {
			i++
		}
		if i >= n {
			break
		}
		switch src[i] {
		case '-':
			if i+1 < n && src[i+1] == '-' {
				i = lineEnd(src, i)
				continue
			}
			i++
		case '/':
			if i+1 < n && src[i+1] == '*' {
				i = commentEnd(src, i)
				continue
			}
			i++
		case '$':
			if i+1 < n && src[i+1] == '{' {
				end := matchBrace(src, i+2)
				out = append(out, span{i + 2, end})
				i = end + 1
				continue
			}
			i++
		case 'c':
			if i+6 < n && src[i+2] == 'n' && src[i+1] == 'o' && src[i+3] == 'f' && src[i+4] == 'i' && src[i+5] == 'g' && (i == 0 || !isIdentByte(src[i-1])) {
				if body, ok := blockOpenAfter(src, i+6); ok {
					end := matchBrace(src, body)
					out = append(out, span{body, end})
					i = end + 1
					continue
				}
			}
			i++
		case 'j':
			if i+2 < n && src[i+1] == 's' && (i == 0 || !isIdentByte(src[i-1])) {
				if body, ok := blockOpenAfter(src, i+2); ok {
					end := matchBrace(src, body)
					out = append(out, span{body, end})
					i = end + 1
					continue
				}
			}
			i++
		}
	}
	return out
}

// blockOpenAfter skips spaces from j and reports whether '{' follows, returning
// the offset just after '{'.
func blockOpenAfter(src []byte, j int) (int, bool) {
	for j < len(src) && isSpace(src[j]) {
		j++
	}
	if j < len(src) && src[j] == '{' {
		return j + 1, true
	}
	return 0, false
}

// matchBrace returns the offset of the } that closes the { just before
// start, skipping JavaScript strings, template literals and comments. It
// returns len(src) when the brace is never closed.
func matchBrace(src []byte, start int) int {
	depth := 1
	n := len(src)
	for i := start; i < n; {
		switch src[i] {
		case '"', '\'':
			i = stringEnd(src, i)
		case '`':
			i = templateEnd(src, i)
		case '/':
			if i+1 < n {
				switch src[i+1] {
				case '/':
					i = lineEnd(src, i)
					continue
				case '*':
					i = commentEnd(src, i)
					continue
				}
			}
			i++
		case '{':
			depth++
			i++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
			i++
		default:
			i++
		}
	}
	return n
}

// stringEnd returns the offset just past the quoted string starting at i.
func stringEnd(src []byte, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case q, '\n':
			return j + 1
		}
	}
	return len(src)
}

// templateEnd returns the offset just past the template literal starting at
// i, stepping over its ${ … } substitutions.
func templateEnd(src []byte, i int) int {
	n := len(src)
	for j := i + 1; j < n; j++ {
		switch src[j] {
		case '\\':
			j++
		case '`':
			return j + 1
		case '$':
			if j+1 < n && src[j+1] == '{' {
				j = matchBrace(src, j+2)
			}
		}
	}
	return n
}

func lineEnd(src []byte, i int) int {
	if n := bytes.IndexByte(src[i:], '\n'); n >= 0 {
		return i + n + 1
	}
	return len(src)
}

func commentEnd(src []byte, i int) int {
	if n := bytes.Index(src[i+2:], blockCommentClose); n >= 0 {
		return i + 2 + n + 2
	}
	return len(src)
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func spansToPairs(spans []span) [][2]int {
	if len(spans) == 0 {
		return nil
	}
	out := make([][2]int, len(spans))
	for i, s := range spans {
		out[i] = [2]int{s.start, s.end}
	}
	return out
}

// JSSpans returns where a sqlx file holds JavaScript, as [start, end)
// offsets: the bodies of its config { … } and js { … } blocks and the
// inside of every ${ … }.
func JSSpans(src []byte) [][2]int {
	return spansToPairs(jsSpans(src))
}
