package ansi

import (
	"strings"
	"unicode/utf8"
)

// ProseWidth is the widest a sentence is let run on a wide terminal.
const ProseWidth = 100

// Wrap breaks s between words into lines of width columns at most; 0
// leaves it whole. The first line starts at column first, and each line
// after it with indent, which counts towards its width. A word longer than
// that keeps its line whole, so a table name or URL can still be copied.
// Escapes take no width.
func Wrap(s string, width, first int, indent string) string {
	if width <= 0 {
		return s
	}
	var b strings.Builder
	at, start := first, true
	for word := range strings.SplitSeq(s, " ") {
		w := utf8.RuneCountInString(Strip(word))
		switch {
		case start:
		case at+1+w > width:
			b.WriteString("\n" + indent)
			at = utf8.RuneCountInString(Strip(indent))
		default:
			b.WriteByte(' ')
			at++
		}
		b.WriteString(word)
		at, start = at+w, false
	}
	return b.String()
}
