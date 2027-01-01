package impact

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/ansi"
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
	// Width is the terminal's columns, which lines are wrapped at between
	// words; 0 leaves them long, for a pipe or a file.
	Width int
	// Links puts a reader's job behind a short clickable label (OSC 8), for
	// a terminal known to have hyperlinks; else its URL gets its own line.
	Links bool
}

// hyperlink is label opening url when clicked (OSC 8). url has passed
// lineage.SafeJobURL, so it can't end the escape early.
func hyperlink(label, url string) string {
	return "\x1b]8;;" + url + "\x1b\\" + label + "\x1b]8;;\x1b\\"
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
	prose := min(opts.Width, ansi.ProseWidth)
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
	if r.NoChanges != "" {
		summary = []string{ansiBold} // nothing was checked
	}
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
	b.WriteString(p.paint(ansi.Wrap(l.Summary, prose, 0, ""), summary...) + "\n")
	b.WriteString(ansi.Wrap(plain(l.Context), prose, 0, "") + "\n")
	hint := UnsetHint(r)
	if hint != "" {
		b.WriteString(p.paint(ansi.Wrap("⚠ "+plain(hint), prose, 0, "  "), ansiYellow) + "\n")
	}
	if opts.Verbose {
		writePipelineText(&b, p, steps, prose)
	}
	switch {
	case len(l.Rows) == 0 && l.Hidden > 0:
		b.WriteString("\nNothing needs attention.\n" + p.paint(ansi.Wrap(l.HiddenLine(), prose, 0, ""), ansiDim) + "\n")
		return b.String()
	case len(l.Rows) == 0 && r.NoChanges != "": // the summary says it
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
	changedIndent := strings.Repeat(" ", markW+2+modelW+2)
	// Long names on a narrow terminal leave no room beside them: what
	// changed goes under the model instead.
	under := opts.Width > 0 && opts.Width-len(changedIndent) < 30
	if under {
		changedIndent = indent
	}
	hadReaders := false
	for i, row := range l.Rows {
		readers := readerLines(row, opts.Links)
		// A model with readers stands apart; those without are a list.
		if i > 0 && (hadReaders || len(readers) > 0) {
			b.WriteString("\n")
		}
		hadReaders = len(readers) > 0
		m := textMarks[row.Mark()]
		b.WriteString(p.paint(m.word, m.styles...) + strings.Repeat(" ", markW-utf8.RuneCountInString(m.word)+2))
		model := plain(row.Model)
		b.WriteString(p.paint(model, ansiBold))
		// A line per change: drops, retypes, adds.
		changed := strings.Split(plain(row.Changed), "; ")
		if row.changedLines != nil {
			changed = nil
			for _, c := range row.changedLines {
				changed = append(changed, plain(c))
			}
		}
		if under {
			b.WriteString("\n" + changedIndent)
		} else {
			b.WriteString(strings.Repeat(" ", modelW-utf8.RuneCountInString(model)+2))
		}
		for j, c := range changed {
			if j > 0 {
				b.WriteString(changedIndent)
			}
			b.WriteString(ansi.Wrap(changeText(p, c, row.Mark() == "ℹ️"), opts.Width, len(changedIndent), changedIndent+"  ") + "\n")
		}
		writeReaders(&b, p, readers, m.styles, indent, opts.Width)
	}

	// The marks a word doesn't explain, then the notes.
	b.WriteString("\n")
	if hidden := l.HiddenLine(); hidden != "" {
		b.WriteString(p.paint(ansi.Wrap(hidden, prose, 0, ""), ansiDim) + "\n")
	}
	for _, e := range l.Legend {
		mark, text, _ := strings.Cut(e, " ")
		if m := textMarks[mark]; m.word != "new" && m.word != "renamed" && m.word != "ok" {
			b.WriteString(p.paint(ansi.Wrap(m.word+": "+text, prose, 0, "  "), ansiDim) + "\n")
		}
	}
	for _, note := range l.Notes {
		if note != hint { // shown under the summary
			b.WriteString(p.paint("• "+ansi.Wrap(plain(note), prose, 2, "  "), ansiDim) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// readerLine is a reader under its row: cells are who, how it reads, which
// columns, and what the branch does about it. A sentence (the row's own
// run, a lookup that failed, nobody) has only the first.
type readerLine struct {
	cells [4]string
	item  ledgerAffected
	link  string // its job's URL
	label string // what link is clicked by; "" to print the URL instead
}

// readerLines are every reader of row: a terminal has the room a pull
// request's table hasn't, so there is no "Every reader" list.
func readerLines(row LedgerRow, links bool) []readerLine {
	var lines []readerLine
	for _, a := range row.affectedAll {
		if a.none && a.md == "—" {
			continue // nothing it had is gone, or it wasn't checked
		}
		rl := readerLine{item: a}
		_, rl.link = plainWithLink(a.md)
		switch {
		case a.none:
			rl.cells[0] = plain(a.md)
		case a.kind != "reader":
			rl.cells[0], _ = strings.CutPrefix(plain(a.md), "❔ ")
		default:
			how := a.link
			if a.passThrough {
				how += " via SELECT *"
			}
			rl.cells = [4]string{plain(a.target), how, "", plain(a.noteMD)}
			if len(a.columns) > 0 {
				rl.cells[2] = "reads " + plain(codeList(a.columns))
			}
		}
		if rl.link != "" && links {
			rl.label = "open ↗"
			if a.isConsumer {
				rl.label = "open job ↗"
			}
		}
		lines = append(lines, rl)
	}
	return lines
}

// writeReaders draws a row's readers as branches under it, their cells
// lined up in columns, or on a line under each name when width hasn't the
// room. Those still to fix are bold, with rowStyles on what the branch does
// about them unless its tone says otherwise.
func writeReaders(b *strings.Builder, p textPainter, lines []readerLine, rowStyles []string, indent string, width int) {
	var widths [4]int
	labelW := 0
	for _, rl := range lines {
		if rl.item.kind == "reader" {
			for c, cell := range rl.cells {
				widths[c] = max(widths[c], utf8.RuneCountInString(cell))
			}
		}
		labelW = max(labelW, utf8.RuneCountInString(rl.label))
	}
	total := len(indent) + 3 + widths[0]
	for _, w := range append(widths[1:], labelW) {
		if w > 0 {
			total += w + 2
		}
	}
	stacked := width > 0 && total > width

	for i, rl := range lines {
		branch, trunk := "├─ ", "│  "
		if i == len(lines)-1 {
			branch, trunk = "└─ ", "   "
		}
		trunk = indent + p.paint(trunk, ansiDim)
		b.WriteString(indent + p.paint(branch, ansiDim))

		a := rl.item
		tone := map[string][]string{"error": {ansiRed}, "warn": {ansiYellow}, "ok": {ansiGreen}}[a.tone]
		if a.kind != "reader" {
			styles := orStyles(tone, []string{ansiDim})
			if a.toFix {
				styles = append([]string{ansiBold}, tone...)
			}
			b.WriteString(ansi.Wrap(p.paint(rl.cells[0], styles...), width, len(indent)+3, trunk) + "\n")
			continue
		}
		styles := [4][]string{nil, nil, nil, orStyles(tone, []string{ansiDim})}
		if a.toFix {
			styles[0], styles[3] = []string{ansiBold}, rowStyles
			if len(tone) > 0 {
				styles[3] = append([]string{ansiBold}, tone...)
			}
		}
		link := ""
		if rl.label != "" {
			link = hyperlink(p.paint(rl.label, ansiCyan), rl.link)
		}
		b.WriteString(p.paint(rl.cells[0], styles[0]...))
		if stacked {
			var parts []string
			for c, cell := range rl.cells[1:] {
				if cell != "" {
					parts = append(parts, p.paint(cell, styles[c+1]...))
				}
			}
			if link != "" {
				parts = append(parts, link)
			}
			b.WriteString("\n" + trunk + "  " + ansi.Wrap(strings.Join(parts, " · "), width, len(indent)+5, trunk+"  "))
		} else {
			// Padding is written before the next cell, so none trails.
			gap := widths[0] - utf8.RuneCountInString(rl.cells[0]) + 2
			for c := 1; c < len(rl.cells); c++ {
				if widths[c] == 0 {
					continue // no reader under this row has it
				}
				if cell := rl.cells[c]; cell != "" {
					b.WriteString(strings.Repeat(" ", gap) + p.paint(cell, styles[c]...))
					gap = 0
				}
				gap += widths[c] - utf8.RuneCountInString(rl.cells[c]) + 2
			}
			if link != "" {
				b.WriteString(strings.Repeat(" ", gap) + link)
			}
		}
		b.WriteString("\n")
		if rl.link != "" && link == "" {
			b.WriteString(trunk + "  " + p.paint("↗ "+rl.link, ansiDim) + "\n")
		}
	}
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

func writePipelineText(b *strings.Builder, p textPainter, steps []PipelineStep, width int) {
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
			b.WriteString("     " + ansi.Wrap(body, width, 5, "     ") + "\n")
		}
		if len(s.Chips) > 0 {
			b.WriteString("     " + p.paint(ansi.Wrap(strings.Join(s.Chips, " · "), width, 5, "     "), ansiDim) + "\n")
		}
		if len(s.NotCovered) > 0 {
			b.WriteString("     " + p.paint(ansi.Wrap("Not covered: "+strings.Join(s.NotCovered, "; "), width, 5, "     "), ansiDim) + "\n")
		}
	}
}
