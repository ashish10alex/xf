package impact

import (
	"fmt"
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
	if !color || s == "" || len(styles) == 0 {
		return s
	}
	return "\x1b[" + strings.Join(styles, ";") + "m" + s + "\x1b[0m"
}

// Plain strips ledger Markdown (links, backticks, bold, escaped pipes) for
// plain-text renderers such as terminals.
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

// TextOptions configures how FormatText renders a terminal impact report.
type TextOptions struct {
	Color     bool
	Attention bool
	Verbose   bool
}

// Text is the report for a terminal, coloured with ANSI escapes when color
// is set: the ledger the Markdown is, a line per model with what it changes
// and, under it, every reader it affects. With attention, only the models
// that need it (see Ledger.Attention).
func Text(r *Report, color, attention bool) string {
	return FormatText(r, TextOptions{Color: color, Attention: attention})
}

// FormatText renders the terminal impact report according to opts. When
// opts.Verbose is set, it includes the 4-stage pipeline breakdown showing how
// the report was generated (diff, schema checks, reader sources and coverage).
func FormatText(r *Report, opts TextOptions) string {
	p := textPainter(opts.Color)
	l := BuildLedger(r)
	var steps []PipelineStep
	if opts.Verbose {
		steps = BuildPipeline(r, l)
	}
	if opts.Attention {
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
	if opts.Verbose {
		writePipelineText(&b, p, steps)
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
	// Every reader of every row, its cells lined up under the row: a
	// terminal has the room a pull request's table hasn't, so there is no
	// "Every reader" list.
	type readerLine struct {
		cells [4]string // who, how it reads, which columns, what the branch does about it
		item  ledgerAffected
		link  string
	}
	lines := make([][]readerLine, len(l.Rows))
	widths := make([][4]int, len(l.Rows))
	for i, row := range l.Rows {
		for _, a := range row.affectedAll {
			if a.none && a.md == "—" {
				continue // nothing it had is gone, or it wasn't checked
			}
			_, link := plainWithLink(a.md)
			var cells [4]string
			switch {
			case a.none:
				cells[0] = plain(a.md)
			case a.kind != "reader": // its own run, or a lookup that failed: a sentence
				cells[0], _ = strings.CutPrefix(plain(a.md), "❔ ")
			default:
				how := a.link
				if a.passThrough {
					how += ", SELECT * pass-through"
				}
				cells = [4]string{plain(a.target), how, "", plain(a.noteMD)}
				if len(a.columns) > 0 {
					cells[2] = "reads " + plain(codeList(a.columns))
				}
			}
			if a.kind == "reader" {
				for c := range cells {
					widths[i][c] = max(widths[i][c], utf8.RuneCountInString(cells[c]))
				}
			}
			lines[i] = append(lines[i], readerLine{cells, a, link})
		}
	}
	indent := strings.Repeat(" ", markW+2)
	changedIndent := strings.Repeat(" ", markW+2+modelW+2)
	for i, row := range l.Rows {
		m := textMarks[row.Mark()]
		mark := p.paint(m.word, m.styles...) + strings.Repeat(" ", markW-utf8.RuneCountInString(m.word))
		model := plain(row.Model)
		model += strings.Repeat(" ", modelW-utf8.RuneCountInString(model))
		// A line per change: drops, retypes, adds.
		changed := strings.Split(plain(row.Changed), "; ")
		if row.changedLines != nil {
			changed = nil
			for _, c := range row.changedLines {
				changed = append(changed, plain(c))
			}
		}
		muted := row.Mark() == "ℹ️"
		b.WriteString(mark + "  " + p.paint(model, ansiBold) + "  " + changeText(p, changed[0], muted) + "\n")
		for _, c := range changed[1:] {
			b.WriteString(changedIndent + changeText(p, c, muted) + "\n")
		}
		for _, rl := range lines[i] {
			b.WriteString(indent + readerText(p, rl.cells, widths[i], rl.item) + "\n")
			if rl.link != "" {
				b.WriteString(indent + "  " + p.paint("↗ "+rl.link, ansiDim) + "\n")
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

// readerText is a reader's line under its row, its cells padded to
// widths: its name bold while it is still to fix, and what the branch does
// about it coloured by its tone.
func readerText(p textPainter, cells [4]string, widths [4]int, a ledgerAffected) string {
	switch {
	case a.none:
		return p.paint("↳ "+cells[0], ansiDim)
	case a.kind != "reader":
		styles := map[string][]string{"error": {ansiRed}, "warn": {ansiYellow}, "ok": {ansiGreen}}[a.tone]
		if a.toFix {
			styles = append([]string{ansiBold}, styles...)
		}
		return p.paint("↳ ", ansiDim) + p.paint(cells[0], orStyles(styles, []string{ansiDim})...)
	}
	status := map[string][]string{"error": {ansiRed}, "warn": {ansiYellow}, "ok": {ansiGreen}}[a.tone]
	styles := [4][]string{nil, {ansiDim}, {ansiDim}, orStyles(status, []string{ansiDim})}
	if a.toFix {
		styles[0], styles[3] = []string{ansiBold}, append([]string{ansiBold}, status...)
	}
	last := 0
	for i, c := range cells {
		if c != "" {
			last = i
		}
	}
	var out strings.Builder
	out.WriteString(p.paint("↳ ", ansiDim))
	for i, c := range cells[:last+1] {
		if widths[i] == 0 {
			continue // no reader under this row has it
		}
		out.WriteString(p.paint(c, styles[i]...))
		if i < last {
			out.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c)+2))
		}
	}
	return out.String()
}

func orStyles(styles, otherwise []string) []string {
	if len(styles) == 0 {
		return otherwise
	}
	return styles
}

// changeVerbs are the styles of the verb a change starts with: what goes
// red, what changes yellow, what comes green, a new name cyan.
var changeVerbs = []struct {
	verb   string
	styles []string
}{
	{"drops", []string{ansiBold, ansiRed}},
	{"deleted", []string{ansiBold, ansiRed}},
	{"retypes", []string{ansiBold, ansiYellow}},
	{"not checked", []string{ansiBold, ansiYellow}},
	{"adds", []string{ansiBold, ansiGreen}},
	{"renamed", []string{ansiBold, ansiCyan}},
	{"new", []string{ansiBold, ansiCyan}},
}

// changeText is a change with its verb coloured; one already made on the
// base branch, or that keeps every column, dim. muted dims the verb too,
// for a row whose change nothing reads.
func changeText(p textPainter, change string, muted bool) string {
	if strings.HasPrefix(change, "already changed on ") || strings.HasPrefix(change, "keeps every column") {
		return p.paint(change, ansiDim)
	}
	for _, v := range changeVerbs {
		if rest, ok := strings.CutPrefix(change, v.verb); ok && (rest == "" || !isLetter(rest[0])) {
			styles := v.styles
			if muted {
				styles = []string{ansiDim}
			}
			return p.paint(v.verb, styles...) + rest
		}
	}
	return change
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func writePipelineText(b *strings.Builder, p textPainter, steps []PipelineStep) {
	if len(steps) == 0 {
		return
	}
	b.WriteString("\n" + p.paint("How this report was generated:", ansiBold) + "\n")
	titleW := 0
	for _, s := range steps {
		titleW = max(titleW, utf8.RuneCountInString(s.Title))
	}
	for _, s := range steps {
		pad := strings.Repeat(" ", titleW-utf8.RuneCountInString(s.Title)+2)
		statStyles := []string{ansiCyan}
		switch s.Tone {
		case "error":
			statStyles = []string{ansiBold, ansiRed}
		case "warn":
			statStyles = []string{ansiYellow}
		case "ok":
			statStyles = []string{ansiGreen}
		case "muted":
			statStyles = []string{ansiDim}
		}
		fmt.Fprintf(b, "  %s %s%s%s\n",
			p.paint(fmt.Sprintf("%d.", s.Number), ansiDim),
			p.paint(s.Title, ansiBold),
			pad,
			p.paint(s.Stat, statStyles...),
		)
		if body := plain(s.BodyMD); body != "" {
			b.WriteString("     " + body + "\n")
		}
		if len(s.Chips) > 0 {
			b.WriteString("     " + p.paint(strings.Join(s.Chips, " · "), ansiDim) + "\n")
		}
		if len(s.NotCovered) > 0 {
			b.WriteString("     " + p.paint("Not covered: "+strings.Join(s.NotCovered, "; "), ansiDim) + "\n")
		}
	}
}
