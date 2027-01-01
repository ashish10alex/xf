package impact

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
)

// webRow is a ledger row as xf web's Checks page draws it.
type webRow struct {
	Number       int
	Class, Label string
	Model        string
	Changed      string
	Changes      []webChange `json:",omitempty"`
	SchemaNote   string      `json:",omitempty"`
	Affected     []webCell
}

// webChange is one structured entry in a row's "What changed" column.
type webChange struct {
	Verb   string `json:",omitempty"`
	Label  string `json:",omitempty"`
	HTML   string `json:",omitempty"`
	OnBase string `json:",omitempty"`
	Muted  bool   `json:",omitempty"`
}

// webCell is an entry of "Who is affected": to fix when the reader still
// reads what the row changes on this branch.
type webCell struct {
	HTML  string
	ToFix bool
	// None: the cell says nobody is affected.
	None        bool
	Kind        string `json:",omitempty"` // reader, ownRun, error, more, none
	TargetHTML  string `json:",omitempty"`
	External    bool   `json:",omitempty"`
	ColumnsHTML string `json:",omitempty"`
	Link        string `json:",omitempty"`
	Badge       string `json:",omitempty"`
	PassThrough bool   `json:",omitempty"`
	NoteHTML    string `json:",omitempty"`
	Tone        string `json:",omitempty"` // error, warn, ok, muted
}

type webReader struct {
	Reader, Reads, Of, Note string
	// Row is the number of the ledger row the reader reads.
	Row int
}

// webStep is one stage of xf web's interactive pipeline strip.
type webStep struct {
	ID         string
	Number     int
	Title      string
	Stat       string
	Heading    string
	Badge      string
	BodyHTML   string
	Chips      []string `json:",omitempty"`
	NotCovered []string `json:",omitempty"`
	Tone       string   `json:",omitempty"`
}

// webAccess is the Dataplex lineage the user may not search, as plain text:
// Text says what that means for the report, and Request is a message to send
// to an admin.
type webAccess struct {
	Text, Request string
}

// lineageAccess is nil when every search was let through.
func lineageAccess(r *Report) *webAccess {
	if r.Coverage == nil || r.Coverage.Lineage == nil || len(r.Coverage.Lineage.Denied) == 0 {
		return nil
	}
	denied := r.Coverage.Lineage.Denied
	label := "Project: "
	if len(denied) > 1 {
		label = "Projects: "
	}
	lines := []string{
		"Hi, could you give me read access to Data Lineage in Google Cloud? xf uses it to find the tables and views that read a column before a change drops it.",
		"",
		label + strings.Join(denied, ", "),
		"Role for me: " + lineage.Role + " (Data Lineage Viewer)",
		"API to enable, if it isn't yet: " + lineage.API,
	}
	if acct := strings.TrimSpace(r.AuthAccount); acct != "" {
		lines = append(lines, "My account: "+acct)
	}
	return &webAccess{
		Text:    "xf may not search Data Lineage in " + strings.Join(denied, ", ") + ", so some readers may be missing from this report.",
		Request: strings.Join(lines, "\n"),
	}
}

// webData is the report as the page lays it out; every string but
// Verdict and Access's is HTML.
type webData struct {
	Title, Summary, Context string
	// Explain says in a sentence what was compared with what; "" when
	// no model was.
	Explain      string
	Pipeline     []webStep `json:",omitempty"`
	Verdict      string    // fix, review, unknown, ok, or none: nothing was checked
	Rows         []webRow
	Readers      []webReader
	ReadersTotal int
	MoreReaders  int
	Legend       []webLegend
	Notes        []string
	Access       *webAccess `json:",omitempty"`
}

type webLegend struct {
	Class, Label, Text string
}

var (
	inlineCode   = regexp.MustCompile("`([^`]+)`")
	inlineStrong = regexp.MustCompile(`\*\*(.+?)\*\*`)
	inlineEm     = regexp.MustCompile(`\*([^*]+)\*`)
	inlineLink   = regexp.MustCompile(`\[(last \d{4}-\d{2}-\d{2}|latest job)\]\((https://[^)\s]+)\)`)
)

// formatCodeName escapes an identifier and inserts <wbr> after underscores
// and dots so long names wrap cleanly on narrow screens.
func formatCodeName(s string) string {
	name := html.EscapeString(strings.ReplaceAll(s, `\|`, "|"))
	return strings.NewReplacer("_", "_<wbr>", ".", ".<wbr>").Replace(name)
}

// InlineHTML is inlineHTML for another report's Markdown sentence.
func InlineHTML(md string) string { return inlineHTML(md) }

// inlineHTML is a ledger cell's Markdown as HTML: code spans first (so links
// or emphasis inside backticks stay literal), then validated https:// job
// links, then **bold** and *italic*, the only Markdown the ledger writes.
func inlineHTML(md string) string {
	sentinel := "\x00XFPH"
	for strings.Contains(md, sentinel) {
		sentinel += "_"
	}
	var slots []string
	place := func(rendered string) string {
		tok := fmt.Sprintf("%s%d\x00", sentinel, len(slots))
		slots = append(slots, rendered)
		return tok
	}

	// 1. Protect code spans before matching links, bold, or italic.
	s := inlineCode.ReplaceAllStringFunc(md, func(code string) string {
		// Long names wrap at their underscores and dots, not mid-word.
		return place("<code>" + formatCodeName(strings.Trim(code, "`")) + "</code>")
	})

	// 2. Protect validated https:// job links so **bold** can wrap them cleanly.
	s = inlineLink.ReplaceAllStringFunc(s, func(m string) string {
		sub := inlineLink.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		safe := lineage.SafeJobURL(sub[2])
		if safe == "" {
			return m
		}
		return place(`<a href="` + html.EscapeString(safe) + `" target="_blank" rel="noopener noreferrer">` + html.EscapeString(sub[1]) + `</a>`)
	})

	// 3. Escape remaining plain text and apply bold/italic.
	s = html.EscapeString(strings.ReplaceAll(s, `\|`, "|"))
	s = inlineStrong.ReplaceAllString(s, "<strong>$1</strong>")
	s = inlineEm.ReplaceAllString(s, "<em>$1</em>")

	// 4. Restore protected HTML fragments.
	for i, rendered := range slots {
		s = strings.ReplaceAll(s, fmt.Sprintf("%s%d\x00", sentinel, i), rendered)
	}
	return s
}

// rowStyle is a row's class and label on the page, as the terminal words
// its mark.
func rowStyle(r LedgerRow) (class, label string) {
	if r.Kind == RowAtRisk || r.Kind == RowRenamed && r.Severity != SeverityLow {
		switch r.Severity {
		case SeverityCritical:
			return "fix", "Fix"
		case SeverityWarning:
			return "review", "Review"
		case SeverityUnknown:
			return "unknown", "Unknown"
		}
		return "low", "Low"
	}
	switch r.Kind {
	case RowUnchecked:
		return "unknown", "Not checked"
	case RowRenamed:
		return "renamed", "Renamed"
	case RowNew:
		return "new", "New"
	}
	return "ok", "OK"
}

// markStyles are the legend's marks as the page labels them.
var markStyles = map[string][2]string{
	"🚨": {"fix", "Fix"}, "⚠️": {"review", "Review"}, "❔": {"unknown", "Unknown"}, "ℹ️": {"low", "Low"},
	"🔁": {"renamed", "Renamed"}, "🆕": {"new", "New"}, "✅": {"ok", "OK"},
}

// explanation is the context line in words, as Markdown: the branch the
// models came from, the base it was diffed against and the projects of
// the tables they were checked against (the context line has the
// dataset). It is "" when rows is 0 or the report has no comparison.
func explanation(r *Report, rows int) string {
	c := r.Comparison
	if c == nil || rows == 0 {
		return ""
	}
	from := "`" + c.HeadRef + "`"
	if strings.HasPrefix(c.HeadLabel, "pushed") {
		from = "the pushed " + from
	}
	tables := "the live tables"
	if r.Unset != "" {
		tables = "the default target tables"
	}
	if len(r.Against) > 0 {
		tables += " in " + codeList(r.Against)
	} else {
		tables += " in BigQuery"
	}
	return "The models came from " + from + " diffed against `" + strings.TrimPrefix(c.BaseRef, "origin/") +
		"`, and their new columns were checked against " + tables + "."
}

// PageData is the report as the page lays it out, its cells as HTML, for
// xf web's I overlay to draw.
func PageData(r *Report) any { return pageData(r) }

func pageData(r *Report) webData {
	l := BuildLedger(r)
	d := webData{
		Title:        inlineHTML(l.Title),
		Summary:      inlineHTML(l.Summary),
		Context:      inlineHTML(l.Context),
		Explain:      inlineHTML(explanation(r, len(l.Rows))),
		Verdict:      ledgerVerdict(r, l),
		ReadersTotal: l.ReadersTotal,
		MoreReaders:  l.MoreReaders,
		Access:       lineageAccess(r),
	}
	if len(l.Rows) > 0 {
		for _, s := range BuildPipeline(r, l) {
			d.Pipeline = append(d.Pipeline, webStep{
				ID:         s.ID,
				Number:     s.Number,
				Title:      s.Title,
				Stat:       s.Stat,
				Heading:    s.Heading,
				Badge:      s.Badge,
				BodyHTML:   inlineHTML(s.BodyMD),
				Chips:      s.Chips,
				NotCovered: s.NotCovered,
				Tone:       s.Tone,
			})
		}
	}
	for _, row := range l.Rows {
		class, label := rowStyle(row)
		w := webRow{
			Number:     row.Number,
			Class:      class,
			Label:      label,
			Model:      inlineHTML(row.Model),
			Changed:    inlineHTML(row.Changed),
			SchemaNote: row.schemaNote,
		}
		for _, ch := range row.changes {
			w.Changes = append(w.Changes, webChange{
				Verb:   ch.verb,
				Label:  ch.label,
				HTML:   inlineHTML(ch.md),
				OnBase: ch.onBase,
				Muted:  ch.muted,
			})
		}
		if len(row.affected) == len(row.Affected) && len(row.affected) > 0 {
			for i, a := range row.Affected {
				it := row.affected[i]
				toFix := it.toFix
				c := webCell{
					HTML:        inlineHTML(strings.TrimSuffix(strings.TrimPrefix(a, "**"), "**")),
					ToFix:       toFix,
					None:        it.none,
					Kind:        it.kind,
					External:    it.isConsumer,
					Link:        it.link,
					Badge:       it.badge,
					PassThrough: it.passThrough,
					Tone:        it.tone,
				}
				if it.target != "" {
					if it.kind == "reader" && !it.isConsumer {
						c.TargetHTML = formatCodeName(it.target)
					} else {
						c.TargetHTML = html.EscapeString(it.target)
					}
				}
				if len(it.columns) > 0 {
					c.ColumnsHTML = inlineHTML(codeList(it.columns))
				}
				if it.noteMD != "" {
					c.NoteHTML = inlineHTML(it.noteMD)
				}
				w.Affected = append(w.Affected, c)
			}
		} else {
			for _, a := range row.Affected {
				toFix := strings.HasPrefix(a, "**") && strings.HasSuffix(a, "**")
				w.Affected = append(w.Affected, webCell{HTML: inlineHTML(strings.TrimSuffix(strings.TrimPrefix(a, "**"), "**")), ToFix: toFix,
					None: a == "—" || a == "nobody"})
			}
		}
		d.Rows = append(d.Rows, w)
	}
	for _, e := range l.Readers {
		d.Readers = append(d.Readers, webReader{Reader: inlineHTML(e.Reader), Reads: inlineHTML(e.Reads), Of: inlineHTML(e.Of), Note: inlineHTML(e.Note), Row: e.Row})
	}
	for _, e := range l.Legend {
		mark, text, _ := strings.Cut(e, " ")
		st := markStyles[mark]
		d.Legend = append(d.Legend, webLegend{Class: st[0], Label: st[1], Text: text})
	}
	for _, n := range l.Notes {
		d.Notes = append(d.Notes, inlineHTML(n))
	}
	return d
}
