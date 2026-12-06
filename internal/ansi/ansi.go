// Package ansi strips ANSI terminal escape sequences from CLI output.
package ansi

import "strings"

// Strip returns s with ANSI escape sequences removed.
func Strip(s string) string {
	i := strings.IndexByte(s, '\x1b')
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for i < len(s) {
		if s[i] != '\x1b' {
			i++
			continue
		}
		b.WriteString(s[last:i])
		i = skipEscape(s, i)
		last = i
	}
	b.WriteString(s[last:])
	return b.String()
}

// skipEscape advances past an ANSI escape sequence starting at s[i] == 0x1b.
func skipEscape(s string, i int) int {
	n := len(s)
	i++ // skip ESC
	if i >= n {
		return n
	}
	switch c := s[i]; {
	case c == '[': // CSI: ESC [ params intermediates final
		i++
		for i < n && s[i] >= 0x20 && s[i] <= 0x3f {
			i++
		}
		if i < n && s[i] >= 0x40 && s[i] <= 0x7e {
			i++
		}
	case c == ']': // OSC: ESC ] ... (BEL | ST)
		i++
		for i < n {
			if s[i] == '\x07' {
				return i + 1
			}
			if s[i] == '\x1b' && i+1 < n && s[i+1] == '\\' {
				return i + 2
			}
			i++
		}
	case c == 'P' || c == 'X' || c == '^' || c == '_': // DCS, SOS, PM, APC: ... ST
		i++
		for i < n {
			if s[i] == '\x1b' && i+1 < n && s[i+1] == '\\' {
				return i + 2
			}
			i++
		}
	case c >= 0x20 && c <= 0x2f: // nF sequence: ESC intermediates final
		for i < n && s[i] >= 0x20 && s[i] <= 0x2f {
			i++
		}
		if i < n && s[i] >= 0x30 && s[i] <= 0x7e {
			i++
		}
	case c >= 0x30 && c <= 0x7e: // 2-byte Fe/Fp/Fs sequence
		i++
	}
	return i
}
