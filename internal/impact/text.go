package impact

import (
	"strings"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/lineage"
)

// ANSI styles of Text.
const (
	ansiBold   = "1"
	ansiDim    = "2"
	ansiRed    = "31"
	ansiGreen  = "32"
	ansiYellow = "33"
	ansiCyan   = "36"
)

// textMarks are the ledger's marks as Text words them, with their styles.
var textMarks = map[string]struct {
	word   string
	styles []string
}{
	"🚨":  {"FIX", []string{ansiBold, ansiRed}},
	"⚠️": {"REVIEW", []string{ansiBold, ansiYellow}},
	"❔":  {"?", []string{ansiYellow}},
	"ℹ️": {"low", []string{ansiDim}},
	"🔁":  {"renamed", []string{ansiCyan}},
	"🆕":  {"new", []string{ansiCyan}},
	"✅":  {"ok", []string{ansiGreen}},
}

// textPainter wraps text in ANSI styles when it is true.
type textPainter bool

func (color textPainter) paint(s string, styles ...string) string {
	if !color || s == "" {
		return s
	}
	return "\x1b[" + strings.Join(styles, ";") + "m" + s + "\x1b[0m"
}

// Plain strips ledger Markdown (links, backticks, bold, escaped pipes) for
// plain-text renderers such as terminals and the TUI.
func Plain(md string) string { return plain(md) }

// plain is a ledger cell without its Markdown: no links, backticks, bold or
// escaped pipes.
func plain(md string) string {
	s, _ := plainWithLink(md)
	return s
}

// plainWithLink strips Markdown from md and returns the first validated
// https:// job URL embedded as [label](url) outside backtick code spans.
func plainWithLink(md string) (string, string) {
	link := ""
	var out strings.Builder
	stripLinks := func(seg string) string {
		return inlineLink.ReplaceAllStringFunc(seg, func(m string) string {
			sub := inlineLink.FindStringSubmatch(m)
			if len(sub) != 3 {
				return m
			}
			if safe := lineage.SafeJobURL(sub[2]); safe != "" {
				if link == "" {
					link = safe
				}
				return sub[1]
			}
			return m
		})
	}
	pos := 0
	for _, m := range inlineCode.FindAllStringIndex(md, -1) {
		out.WriteString(stripLinks(md[pos:m[0]]))
		out.WriteString(md[m[0]:m[1]])
		pos = m[1]
	}
	out.WriteString(stripLinks(md[pos:]))
	return strings.NewReplacer("`", "", "**", "", `\|`, "|").Replace(out.String()), link
}

// Text is the report for a terminal, coloured with ANSI escapes when color
// is set: the ledger the Markdown is, a line per model with what it changes
// and, under it, every reader it affects. With attention, only the models
// that need it (see Ledger.Attention).
func Text(r *Report, color, attention bool) string {
	p := textPainter(color)
	l := BuildLedger(r)
	if attention {
		l.Attention()
	}
	var b strings.Builder
	b.WriteString(p.paint(plain(l.Title), ansiBold) + "\n")
	// Green only when every model was fully checked and nothing is to fix.
	summary := []string{ansiBold, ansiGreen}
	for _, row := range l.Rows {
		if row.Mark() == "❔" || row.unchecked {
			summary = []string{ansiBold, ansiYellow}
		}
	}
	if len(UncheckedFailures(r)) > 0 || len(PartiallyChecked(r)) > 0 {
		summary = []string{ansiBold, ansiYellow}
	}
	if l.HasVerdict {
		switch l.Verdict {
		case SeverityCritical:
			summary = []string{ansiBold, ansiRed}
		case SeverityWarning, SeverityUnknown:
			summary = []string{ansiBold, ansiYellow}
		}
	}
	b.WriteString(p.paint(l.Summary, summary...) + " " + p.paint(plain(l.Context), ansiDim) + "\n")
	hint := UnsetHint(r)
	if hint != "" {
		b.WriteString(p.paint("⚠ "+plain(hint), ansiYellow) + "\n")
	}
	switch {
	case len(l.Rows) == 0 && l.Hidden > 0:
		b.WriteString("\nNothing needs attention.\n" + p.paint(l.HiddenLine(), ansiDim) + "\n")
		return b.String()
	case len(l.Rows) == 0:
		b.WriteString(p.paint("No table, view or incremental table changed.", ansiDim) + "\n")
		return b.String()
	}

	b.WriteString("\n")
	var markW, modelW int
	for _, row := range l.Rows {
		markW = max(markW, utf8.RuneCountInString(textMarks[row.Mark()].word))
		modelW = max(modelW, utf8.RuneCountInString(plain(row.Model)))
	}
	indent := strings.Repeat(" ", markW+2)
	for _, row := range l.Rows {
		m := textMarks[row.Mark()]
		mark := p.paint(m.word, m.styles...) + strings.Repeat(" ", markW-utf8.RuneCountInString(m.word))
		model := plain(row.Model)
		model += strings.Repeat(" ", modelW-utf8.RuneCountInString(model))
		b.WriteString(mark + "  " + p.paint(model, ansiBold) + "  " + plain(row.Changed) + "\n")
		// Every reader under its row: a terminal has the room a pull
		// request's table hasn't, so there is no "Every reader" list.
		for _, a := range row.affectedAll {
			if a == "—" {
				continue // nothing it had is gone, or it wasn't checked
			}
			clean, link := plainWithLink(a)
			text, unknown := strings.CutPrefix(clean, "❔ ")
			text = "↳ " + text
			switch {
			case strings.HasPrefix(a, "**"):
				text = p.paint(text, ansiBold) // still to fix
			case unknown:
				text = p.paint(text, ansiYellow)
			default:
				text = p.paint(text, ansiDim)
			}
			b.WriteString(indent + text + "\n")
			if link != "" {
				b.WriteString(indent + "  " + p.paint("↗ "+link, ansiDim) + "\n")
			}
		}
	}

	// The marks a word doesn't explain, then the notes.
	var legend []string
	for _, e := range l.Legend {
		mark, text, _ := strings.Cut(e, " ")
		if m := textMarks[mark]; m.word != "new" && m.word != "renamed" && m.word != "ok" {
			legend = append(legend, m.word+": "+text)
		}
	}
	var foot []string
	if hidden := l.HiddenLine(); hidden != "" {
		foot = append(foot, hidden)
	}
	if len(legend) > 0 {
		foot = append(foot, strings.Join(legend, " · "))
	}
	for _, note := range l.Notes {
		if note != hint { // shown under the summary
			foot = append(foot, plain(note))
		}
	}
	if len(foot) > 0 {
		b.WriteString("\n")
		for _, line := range foot {
			b.WriteString(p.paint(line, ansiDim) + "\n")
		}
	}
	return b.String()
}
