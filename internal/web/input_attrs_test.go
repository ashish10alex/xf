package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var (
	textFieldStart = regexp.MustCompile(`<(?:input|textarea)\b`)
	nonTextInput   = regexp.MustCompile(`\btype="(?:checkbox|radio|file|range|hidden|button|submit|reset)"`)
	hasAutoCorr    = regexp.MustCompile(`\bautocorrect="off"`)
	hasAutoCap     = regexp.MustCompile(`\bautocapitalize="off"`)
)

// findTagEnd returns the index of the closing '>' of the htm tag starting at
// start, skipping quoted strings and ${...} interpolations (which may contain
// '>' in arrow functions or strings). Returns -1 if unterminated.
func findTagEnd(s string, start int) int {
	var quote byte
	exprDepth := 0
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if exprDepth > 0 {
			switch c {
			case '\'', '"', '`':
				quote = c
			case '{':
				exprDepth++
			case '}':
				exprDepth--
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '$':
			if i+1 < len(s) && s[i+1] == '{' {
				exprDepth = 1
				i++
			}
		case '>':
			return i
		}
	}
	return -1
}

// TestTextInputsDisableAutocorrect checks that every text <input> and
// <textarea> rendered by xf web sets autocorrect="off" and autocapitalize="off",
// so WebKit (Safari and xf app's WKWebView on macOS) doesn't pop up native
// autocorrection or auto-capitalization bubbles over code, paths and queries.
func TestTextInputsDisableAutocorrect(t *testing.T) {
	static, err := fs.Sub(assets, "assets")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(static, ".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		src, err := fs.ReadFile(static, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		text := string(src)
		for _, loc := range textFieldStart.FindAllStringIndex(text, -1) {
			end := findTagEnd(text, loc[0])
			if end < 0 {
				continue
			}
			tag := text[loc[0] : end+1]
			if nonTextInput.MatchString(tag) {
				continue
			}
			checked++
			line := 1 + strings.Count(text[:loc[0]], "\n")
			if !hasAutoCorr.MatchString(tag) {
				t.Errorf("%s:%d: missing autocorrect=\"off\"", e.Name(), line)
			}
			if !hasAutoCap.MatchString(tag) {
				t.Errorf("%s:%d: missing autocapitalize=\"off\"", e.Name(), line)
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no text <input> or <textarea> tags to check")
	}
}
