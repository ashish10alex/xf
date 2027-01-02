package impact

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
)

// ledgerReaders is how many readers a row of the ledger names before
// "+N more".
const ledgerReaders = 5

// Row kinds, in the order the ledger lists them after its severities.
const (
	RowAtRisk    = "atRisk"
	RowUnchecked = "unchecked"
	RowRenamed   = "renamed"
	RowNew       = "new"
	RowSafe      = "safe"
)

// LedgerRow is one model of the report: a changed, deleted, renamed, new
// or unchecked table.
type LedgerRow struct {
	// Kind is one of the Row kinds; Severity is what its readers make of
	// it, for a row at risk or renamed.
	Kind     string
	Severity Severity
	// Model, Changed and Affected are Markdown. Affected has an entry per
	// reader table, those still to fix in bold.
	Model    string
	Changed  string
	Affected []string
	// Number is the row's place in the ledger, from 1, which "Every
	// reader" cites. It is a position in this report, not an ID: another
	// check may number the same model differently.
	Number int

	id          int              // the row's place as it was built, before the ledger is sorted
	affectedAll []ledgerAffected // affected naming every reader, for Text
	// changedLines are Changed a change to a line, for Text; nil when
	// Changed splits at its "; ".
	changedLines []string
	unchecked    bool             // row (or either half of a renamed row) wasn't checked
	changes      []ledgerChange   // structured "What changed" entries, for xf web
	schemaNote   string           // secondary schema-source caveat (e.g. SQL fallback), for xf web
	affected     []ledgerAffected // structured "Who is affected" entries, for xf web
}

// ledgerChange is one structured entry in a row's "What changed" column for xf web.
type ledgerChange struct {
	verb   string // drops, retypes, adds, renamed, deleted, new, keeps, notChecked
	label  string // display verb: "Drops", "Retypes", "Adds", …
	md     string // Markdown body (columns, types, reason)
	onBase string // base branch ref when already changed on base
	muted  bool
}

// ledgerAffected is one structured entry in a row's "Who is affected" column for xf web.
type ledgerAffected struct {
	kind        string // reader, ownRun, error, more, none
	md          string // Markdown string matching LedgerRow.Affected
	target      string // reader table name, external consumer label, or ownRun/error heading
	isConsumer  bool   // external SELECT-only consumer (prose label, not a table identifier)
	columns     []string
	link        string // dependency kind: exact copy, derived, may read, reads the table, queries column (or the table), likely breaks
	badge       string // ownRun status badge
	passThrough bool
	noteMD      string // status note or detail sentence, as Markdown
	tone        string // error, warn, ok, muted, ""
	toFix       bool
	none        bool
}

// LedgerReader is a row of the ledger's "Every reader" table, in Markdown.
// Row is the Number of the ledger row it reads, and Of the name of the
// table it reads there: the old name, for a renamed row.
type LedgerReader struct {
	Reader, Reads, Of, Note string
	Row                     int

	rowID int
}

// Ledger is a report as one row per model, for the Markdown and the
// terminal.
type Ledger struct {
	// Verdict is the worst severity a row has, and false when no row is
	// at risk.
	Verdict      Severity
	HasVerdict   bool
	Title        string
	Summary      string
	Context      string
	Rows         []LedgerRow
	Readers      []LedgerReader
	MoreReaders  int
	Legend       []string
	Notes        []string
	ReadersTotal int
	// Hidden is how many rows Attention left out.
	Hidden int
	// NoneChecked says there are rows, and none of them was checked.
	NoneChecked bool

	every []LedgerReader // Readers before the cap
}

// Marks are the rows' marks in the Markdown, by severity or kind.
var (
	severityMarks = map[Severity]string{SeverityCritical: "🚨", SeverityWarning: "⚠️", SeverityUnknown: "❔", SeverityLow: "ℹ️"}
	kindMarks     = map[string]string{RowUnchecked: "❔", RowRenamed: "🔁", RowNew: "🆕", RowSafe: "✅"}
)

// Mark is the row's mark in the Markdown: its severity's when it is at
// risk, or a renamed pair something still reads, else its kind's.
func (r LedgerRow) Mark() string {
	if r.Kind == RowAtRisk || r.Kind == RowRenamed && r.Severity != SeverityLow {
		return severityMarks[r.Severity]
	}
	return kindMarks[r.Kind]
}

// legend explains each mark, in the order shown.
var legend = []struct{ mark, text string }{
	{"🚨", "a column or table something still reads is gone"},
	{"⚠️", "a column something reads changes type, or an external query read it"},
	{"❔", "not checked, or its readers couldn't be looked up"},
	{"ℹ️", "changed, but nothing reads it any more, or the base branch already changes it"},
	{"🔁", "renamed on this branch"},
	{"🆕", "new on this branch"},
	{"✅", "keeps every column"},
}

// LegendMarks are the marks the legend explains, in order.
func LegendMarks() []string {
	out := make([]string, len(legend))
	for i, l := range legend {
		out[i] = l.mark
	}
	return out
}

// rowOrder ranks rows: by severity, then unchecked, renamed, new, safe.
func rowOrder(r LedgerRow) int {
	if r.Kind == RowAtRisk || r.Kind == RowRenamed && r.Severity != SeverityLow {
		return map[Severity]int{SeverityCritical: 0, SeverityWarning: 1, SeverityUnknown: 2, SeverityLow: 3}[r.Severity]
	}
	return map[string]int{RowUnchecked: 4, RowRenamed: 5, RowNew: 6, RowSafe: 7}[r.Kind]
}

// worse is the more urgent of two severities, as TableSeverity ranks them.
func worse(a, b Severity) Severity {
	if slices.Index(severityOrder, a) <= slices.Index(severityOrder, b) {
		return a
	}
	return b
}

// namer names tables as the ledger shows them: without their dataset when
// every model shares one, else dataset.table, and in full when in another
// project than the models.
type namer struct {
	shared  string // project.dataset every model is in, or ""
	project string
}

func newNamer(r *Report) namer {
	var tables []string
	for _, ts := range [][]Table{r.AtRisk, r.Safe, r.New} {
		for _, t := range ts {
			tables = append(tables, t.Table)
			if t.RenamedFrom != "" {
				tables = append(tables, t.RenamedFrom)
			}
		}
	}
	for _, u := range r.Unchecked {
		tables = append(tables, u.Table)
	}
	n := namer{}
	for i, t := range tables {
		parts := strings.Split(t, ".")
		if len(parts) < 3 {
			return namer{}
		}
		ds := parts[0] + "." + parts[1]
		if i == 0 {
			n.shared, n.project = ds, parts[0]
		} else if ds != n.shared {
			n.shared = ""
		}
	}
	return n
}

// dataset is the dataset every model shares, or "".
func (n namer) dataset() string {
	_, ds, _ := strings.Cut(n.shared, ".")
	return ds
}

func (n namer) name(table string) string {
	if n.shared != "" && strings.HasPrefix(table, n.shared+".") {
		return table[len(n.shared)+1:]
	}
	if p, _, _ := strings.Cut(table, "."); n.project != "" && p != n.project {
		return table
	}
	return ShortTable(table)
}

func (n namer) code(table string) string { return "`" + n.name(table) + "`" }

// readerGroup is a reader table with the columns of a row it reads.
type readerGroup struct {
	reader     Reader
	columns    []string
	whole      bool // reads the whole table: the row's table is deleted or renamed
	of         string
	actionable bool // reads at least one change introduced by this branch (not OnBase-only or safe widening)
	breaks     bool // an external consumer whose query likely fails (see BreaksConsumer)
}

// groupReaders gathers t's readers by reader table, in the order they come
// (each column's most urgent first), those still to fix first.
func groupReaders(t Table, of string) []*readerGroup {
	var groups []*readerGroup
	byTable := map[string]*readerGroup{}
	add := func(r Reader, column string, change ColumnChange, whole, actionable bool) {
		g := byTable[r.Table]
		if g == nil {
			if r.Consumer != nil {
				cp := *r.Consumer
				r.Consumer = &cp
			}
			g = &readerGroup{reader: r, whole: whole, of: of, actionable: actionable}
			byTable[r.Table] = g
			groups = append(groups, g)
		} else {
			g.actionable = g.actionable || actionable
			if (!IsSettled(r) && IsSettled(g.reader)) || (r.Checked == CheckedBreaks && g.reader.Checked != CheckedBreaks) {
				if r.Consumer != nil {
					cp := *r.Consumer
					r.Consumer = &cp
				}
				g.reader = r // the column it still has to stop reading (or breaks on) speaks for it
			} else if g.reader.Consumer != nil && r.Consumer != nil {
				if linkOrder[r.DependencyType] < linkOrder[g.reader.DependencyType] {
					g.reader.DependencyType = r.DependencyType
				}
				if r.Consumer.LastSeen > g.reader.Consumer.LastSeen ||
					(r.Consumer.LastSeen == g.reader.Consumer.LastSeen && g.reader.Consumer.SampleJobURL == "" && r.Consumer.SampleJobURL != "") {
					g.reader.Consumer.LastSeen = r.Consumer.LastSeen
					g.reader.Consumer.SampleJobID = r.Consumer.SampleJobID
					g.reader.Consumer.SampleJobURL = r.Consumer.SampleJobURL
				}
			}
		}
		g.breaks = g.breaks || BreaksConsumer(change, r)
		if column != "" && !slices.Contains(g.columns, column) {
			g.columns = append(g.columns, column)
		}
	}
	for _, r := range t.Readers {
		add(r, "", ColumnChange{}, true, true)
	}
	for _, c := range t.Columns {
		actionable := !(c.Change.OnBase && !c.Change.keyedHere()) && !(c.Change.Kind == TypeChanged && c.Change.Widening)
		for _, r := range c.Readers {
			add(r, c.Column, c.Change, false, actionable)
		}
	}
	slices.SortStableFunc(groups, func(a, b *readerGroup) int {
		if d := boolOrder(IsSettled(a.reader) || !a.actionable) - boolOrder(IsSettled(b.reader) || !b.actionable); d != 0 {
			return d
		}
		return boolOrder(IsSettled(a.reader)) - boolOrder(IsSettled(b.reader))
	})
	return groups
}

// mergeGroups keeps one group per reader table, for a renamed pair whose
// old table and dropped columns may have the same readers: the one still
// to fix, else the whole-table read, which says where the reader went.
func mergeGroups(groups []*readerGroup) []*readerGroup {
	score := func(g *readerGroup) int {
		return 4*boolOrder(!g.actionable) + 2*boolOrder(IsSettled(g.reader)) + boolOrder(!g.whole)
	}
	var out []*readerGroup
	at := map[string]int{}
	for _, g := range groups {
		i, seen := at[g.reader.Table]
		switch {
		case !seen:
			at[g.reader.Table] = len(out)
			out = append(out, g)
		case score(g) < score(out[i]):
			g.actionable = g.actionable || out[i].actionable
			g.breaks = g.breaks || out[i].breaks
			out[i] = g
		default:
			out[i].actionable = out[i].actionable || g.actionable
			out[i].breaks = out[i].breaks || g.breaks
		}
	}
	slices.SortStableFunc(out, func(a, b *readerGroup) int {
		if d := boolOrder(IsSettled(a.reader) || !a.actionable) - boolOrder(IsSettled(b.reader) || !b.actionable); d != 0 {
			return d
		}
		return boolOrder(IsSettled(a.reader)) - boolOrder(IsSettled(b.reader))
	})
	return out
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

// consumerLinkLabel is how an external consumer reads what the row changes,
// and that its query likely fails (see BreaksConsumer).
func consumerLinkLabel(g *readerGroup) string {
	label := "queries column"
	switch {
	case g.whole:
		label = "queries the table"
	case g.reader.DependencyType == lineage.TableOnly:
		label = "may read"
	}
	if g.breaks {
		label += ", likely breaks"
	}
	return label
}

// linkText is how a reader reads what the row changes.
func linkText(g *readerGroup) string {
	if g.reader.Consumer != nil {
		return consumerLinkLabel(g)
	}
	if g.whole {
		return "reads the table"
	}
	return LinkLabels[g.reader.DependencyType]
}

// noteText is what the branch does about a reader; renamed says the row's
// table was renamed, so a reader that stopped naming it moved to the new
// name.
func noteText(g *readerGroup, renamed bool) string {
	r := g.reader
	if renamed && g.whole && r.ProbablyUpdated && r.Checked == "" && r.RenamedFrom == "" {
		return "moved to the new name"
	}
	return ReaderMarkdownNote(r)
}

func readerTone(r Reader, actionable bool) string {
	switch {
	case r.DeletedOnBranch, r.Gone, r.ProbablyUpdated, r.Checked == CheckedClear:
		return "ok"
	case !actionable:
		return "muted"
	case r.Checked == CheckedReads, r.Checked == CheckedBreaks, r.StillNamed:
		return "error"
	case r.Checked == CheckedPropagates:
		return "warn"
	default:
		return ""
	}
}

// affected is a row's "Who is affected" entries, structured web items, and
// the "Every reader" rows of the same readers.
func (n namer) affected(groups []*readerGroup, many, renamed bool) ([]string, []ledgerAffected, []LedgerReader) {
	var cells []string
	var items []ledgerAffected
	var list []LedgerReader
	for _, g := range groups {
		var name, target string
		isConsumer := g.reader.Consumer != nil
		if isConsumer {
			target = cell(g.reader.Consumer.Label())
			name = target
		} else if g.reader.DisplayName != "" {
			target = cell(lineage.SanitizeMeta(g.reader.DisplayName, 160))
			if u := lineage.SafeJobURL(g.reader.EntityURL); u != "" {
				label := strings.ReplaceAll(strings.ReplaceAll(target, "[", `\x5b`), "]", `\x5d`)
				name = "[" + label + "](" + u + ")"
			} else {
				name = target
			}
		} else {
			target = n.name(g.reader.Table)
			name = n.code(g.reader.Table)
		}
		link := linkText(g)
		note := noteText(g, renamed)
		parts := []string{name}
		var cols []string
		if many && len(g.columns) > 0 {
			parts[0] += " reads " + codeList(g.columns)
			cols = g.columns
		}
		parts = append(parts, link, note)
		entry := strings.Join(parts, " · ")
		toFix := !IsSettled(g.reader) && g.actionable
		if toFix {
			entry = "**" + entry + "**"
		}
		cells = append(cells, entry)

		webNote := note
		if g.reader.PassThrough {
			webNote = strings.TrimPrefix(webNote, "SELECT * pass-through, ")
		}
		items = append(items, ledgerAffected{
			kind:        "reader",
			md:          entry,
			target:      target,
			isConsumer:  isConsumer,
			columns:     cols,
			link:        link,
			passThrough: g.reader.PassThrough,
			noteMD:      webNote,
			tone:        readerTone(g.reader, g.actionable),
			toFix:       toFix,
		})

		reads := "the whole table"
		if !g.whole {
			reads = "—"
			if len(g.columns) > 0 {
				reads = codeList(g.columns)
			}
			how := map[lineage.DependencyType]string{lineage.ExactCopy: "as an exact copy", lineage.Other: "derived", lineage.TableOnly: "may read"}[g.reader.DependencyType]
			if g.reader.Consumer != nil {
				how = consumerLinkLabel(g)
			}
			reads += ", " + how
		}
		list = append(list, LedgerReader{Reader: name, Reads: reads, Of: n.code(g.of), Note: note})
	}
	return cells, items, list
}

// capped is a copy of cells naming ledgerReaders readers at most, then
// "+N more".
func capped(cells []string) []string {
	if more := len(cells) - ledgerReaders; more > 0 {
		return append(slices.Clone(cells[:ledgerReaders]), fmt.Sprintf("+%d more in *Every reader*", more))
	}
	return slices.Clone(cells)
}

func cappedItems(items []ledgerAffected) []ledgerAffected {
	if more := len(items) - ledgerReaders; more > 0 {
		md := fmt.Sprintf("+%d more in *Every reader*", more)
		return append(slices.Clone(items[:ledgerReaders]), ledgerAffected{kind: "more", md: md, noteMD: md, tone: "muted"})
	}
	return slices.Clone(items)
}

// retypeText is " (`INT64` → `NUMERIC`, keeps every value)".
func retypeText(c ColumnChange) string {
	why := ""
	switch {
	case c.Widening:
		why = ", safe widening"
	case c.Lossless:
		why = ", keeps every value"
	}
	return " (`" + c.From + "` → `" + c.To + "`" + why + ")"
}

// columnChanges is what a table drops, retypes and adds, as Markdown: "drops
// `a`, `b`; retypes `c` (`INT64` → `STRING`); adds `d`".
func columnChanges(t Table, base string) []string {
	var drops, retypes, onBase []string
	for _, c := range t.Columns {
		text := "`" + c.Column + "`"
		if c.Change.Kind == TypeChanged {
			text += retypeText(c.Change)
		}
		switch {
		case c.Change.OnBase:
			onBase = append(onBase, text)
		case c.Change.Kind == Dropped:
			drops = append(drops, text)
		default:
			retypes = append(retypes, text)
		}
	}
	var parts []string
	if len(drops) > 0 {
		parts = append(parts, "drops "+strings.Join(drops, ", "))
	}
	if len(retypes) > 0 {
		parts = append(parts, "retypes "+strings.Join(retypes, ", "))
	}
	if len(onBase) > 0 {
		parts = append(parts, "already changed on `"+base+"`: "+strings.Join(onBase, ", "))
	}
	if len(t.Columns) == 0 {
		parts = append(parts, "keeps every column")
	}
	if len(t.Added) > 0 {
		parts = append(parts, "adds "+codeList(t.Added))
	}
	if t.SchemaFrom == SchemaFromSQL {
		note := "from the SQL's SELECT list (BigQuery denied the dry run); types not checked"
		if len(parts) > 0 {
			parts[len(parts)-1] += " · " + note
		} else {
			parts = append(parts, note)
		}
	}
	return parts
}

// structuredColumnChanges builds structured "What changed" entries and any
// secondary schema-source caveat for xf web.
func structuredColumnChanges(t Table, base string) ([]ledgerChange, string) {
	var drops, retypes, widenings, baseDrops, baseRetypes []string
	for _, c := range t.Columns {
		text := "`" + c.Column + "`"
		if c.Change.Kind == TypeChanged {
			text += retypeText(c.Change)
		}
		switch {
		case c.Change.OnBase && c.Change.Kind == Dropped:
			baseDrops = append(baseDrops, text)
		case c.Change.OnBase:
			baseRetypes = append(baseRetypes, text)
		case c.Change.Kind == Dropped:
			drops = append(drops, text)
		case c.Change.Widening:
			widenings = append(widenings, text)
		default:
			retypes = append(retypes, text)
		}
	}
	var out []ledgerChange
	if len(drops) > 0 {
		out = append(out, ledgerChange{verb: "drops", label: "Drops", md: strings.Join(drops, ", ")})
	}
	if len(retypes) > 0 {
		out = append(out, ledgerChange{verb: "retypes", label: "Retypes", md: strings.Join(retypes, ", ")})
	}
	if len(widenings) > 0 {
		out = append(out, ledgerChange{verb: "retypes", label: "Retypes", md: strings.Join(widenings, ", "), muted: true})
	}
	if len(baseDrops) > 0 {
		out = append(out, ledgerChange{verb: "drops", label: "Drops", md: strings.Join(baseDrops, ", "), onBase: base, muted: true})
	}
	if len(baseRetypes) > 0 {
		out = append(out, ledgerChange{verb: "retypes", label: "Retypes", md: strings.Join(baseRetypes, ", "), onBase: base, muted: true})
	}
	if len(t.Columns) == 0 {
		out = append(out, ledgerChange{verb: "keeps", label: "Keeps every column", muted: true})
	}
	if len(t.Added) > 0 {
		out = append(out, ledgerChange{verb: "adds", label: "Adds", md: codeList(t.Added)})
	}
	schemaNote := ""
	if t.SchemaFrom == SchemaFromSQL {
		schemaNote = "Types not checked — BigQuery denied the dry run"
	}
	return out, schemaNote
}

// ownRun is, as "Who is affected" entries, how the columns t drops break
// its own incremental run (see BreaksRun): this branch's breaks, in bold as
// still to fix; then, not to fix, those it inherits from base with a change
// the base branch already made, and those of base's it fixes.
func ownRun(t Table, base string) []string {
	items := ownRunItems(t, base)
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.md
	}
	return out
}

func ownRunItems(t Table, base string) []ledgerAffected {
	var key, table, baseKey, baseTable, fixed []string
	stillFails := false
	for _, c := range t.Columns {
		ch := c.Change
		switch {
		case ch.OnBase && !ch.keyedHere() && ch.BaseBreaksRun == BreaksRunUniqueKey && ch.BreaksRun != BreaksRunUniqueKey:
			fixed = append(fixed, c.Column)
			stillFails = stillFails || ch.BreaksRun == BreaksRunTable
		case ch.OnBase && !ch.keyedHere() && ch.BreaksRun == BreaksRunUniqueKey:
			baseKey = append(baseKey, c.Column)
		case ch.OnBase && !ch.keyedHere() && ch.BreaksRun == BreaksRunTable:
			baseTable = append(baseTable, c.Column)
		case ch.OnBase && !ch.keyedHere():
		case ch.BreaksRun == BreaksRunUniqueKey:
			key = append(key, c.Column)
		case ch.BreaksRun == BreaksRunTable:
			table = append(table, c.Column)
		}
	}
	keyField := "`uniqueKey`"
	runDesc := "Dataform's MERGE or INSERT names "
	refreshFlag := "a full refresh"
	if t.Dbt {
		keyField = "`unique_key`"
		runDesc = "dbt's incremental run requires "
		refreshFlag = "`--full-refresh`"
	}
	var out []ledgerAffected
	if len(key) > 0 {
		out = append(out, ledgerAffected{
			kind:   "ownRun",
			md:     "**its own incremental run · fails every time: " + keyField + " still names " + codeList(key) + ", which its query no longer returns**",
			target: "Own incremental run",
			badge:  "fails every time",
			noteMD: keyField + " still names " + codeList(key) + ", which its query no longer returns.",
			tone:   "error",
			toFix:  true,
		})
	}
	if len(table) > 0 {
		out = append(out, ledgerAffected{
			kind:   "ownRun",
			md:     "**its own incremental run · fails: " + runDesc + codeList(table) + ", which its table still has · until " + refreshFlag + " rebuilds it**",
			target: "Own incremental run",
			badge:  "fails",
			noteMD: runDesc + codeList(table) + ", which its table still has — until " + refreshFlag + " rebuilds it.",
			tone:   "error",
			toFix:  true,
		})
	}
	if len(fixed) > 0 {
		line := "its own incremental run · fixed here: `" + base + "`'s " + keyField + " names " + codeList(fixed) + ", which its query no longer returns, and this branch's doesn't"
		detail := "`" + base + "`'s " + keyField + " names " + codeList(fixed) + ", which its query no longer returns, and this branch's doesn't."
		badge := "fixed here"
		tone := "ok"
		if stillFails {
			line += " · the next run still fails until " + refreshFlag + " rebuilds it"
			detail += " The next run still fails until " + refreshFlag + " rebuilds it."
			badge = "key fixed · needs full refresh"
			tone = "muted"
		}
		out = append(out, ledgerAffected{
			kind:   "ownRun",
			md:     line,
			target: "Own incremental run",
			badge:  badge,
			noteMD: detail,
			tone:   tone,
		})
	}
	if len(baseKey) > 0 {
		out = append(out, ledgerAffected{
			kind:   "ownRun",
			md:     "its own incremental run · fails every time, as on `" + base + "`: " + keyField + " still names " + codeList(baseKey) + ", which its query no longer returns",
			target: "Own incremental run",
			badge:  "fails every time · as on " + base,
			noteMD: keyField + " still names " + codeList(baseKey) + ", which its query no longer returns.",
			tone:   "muted",
		})
	}
	if len(baseTable) > 0 {
		out = append(out, ledgerAffected{
			kind:   "ownRun",
			md:     "its own incremental run · fails, as on `" + base + "`: " + runDesc + codeList(baseTable) + ", which its table still has · until " + refreshFlag + " rebuilds it",
			target: "Own incremental run",
			badge:  "fails · as on " + base,
			noteMD: runDesc + codeList(baseTable) + ", which its table still has — until " + refreshFlag + " rebuilds it.",
			tone:   "muted",
		})
	}
	return out
}

// readersError is the first lookup failure among t's readers, or "".
func readersError(t Table) string {
	if t.ReadersError != "" {
		return t.ReadersError
	}
	for _, c := range t.Columns {
		if c.ReadersError != "" && !c.Change.OnBase {
			return c.ReadersError
		}
	}
	return ""
}

// BuildLedger lays r out as one row per model, a rename as one row.
func BuildLedger(r *Report) Ledger {
	n := newNamer(r)
	base := BaseName(r.Comparison)
	var rows []LedgerRow
	var every []LedgerReader

	row := func(kind string, sev Severity, model string, changed []string, changes []ledgerChange, schemaNote string, tables []Table, of []string, renamed bool) {
		var all []*readerGroup
		many := false
		for i, t := range tables {
			all = append(all, groupReaders(t, of[i])...)
			many = many || len(t.Columns) > 1
		}
		groups := mergeGroups(all)
		full, readerItems, list := n.affected(groups, many, renamed)
		cells := capped(full)
		webItems := cappedItems(readerItems)
		var own []string
		var ownItems []ledgerAffected
		for _, t := range tables {
			for _, it := range ownRunItems(t, base) {
				own = append(own, it.md)
				ownItems = append(ownItems, it)
			}
		}
		cells, full = append(own, cells...), append(slices.Clone(own), full...)
		fullItems := append(slices.Clone(ownItems), readerItems...)
		webItems = append(ownItems, webItems...)
		for _, t := range tables {
			if err := readersError(t); err != "" {
				md := "❔ readers couldn't be looked up: " + cell(err)
				cells = append(cells, md)
				full = append(full, md)
				item := ledgerAffected{kind: "error", md: md, target: "Readers couldn't be looked up", noteMD: cell(err), tone: "warn"}
				webItems = append(webItems, item)
				fullItems = append(fullItems, item)
			}
		}
		switch {
		case len(cells) > 0:
		case kind == RowNew || kind == RowSafe:
			cells, full = []string{"—"}, []string{"—"} // nothing it had is gone: its readers weren't looked up
			webItems = []ledgerAffected{{kind: "none", md: "—", noteMD: "—", none: true}}
			fullItems = webItems
		default:
			cells, full = []string{"nobody"}, []string{"nobody"}
			webItems = []ledgerAffected{{kind: "none", md: "nobody", noteMD: "nobody", none: true}}
			fullItems = webItems
		}
		id := len(rows)
		for i := range list {
			list[i].rowID = id
		}
		every = append(every, list...)
		rows = append(rows, LedgerRow{Kind: kind, Severity: sev, Model: model, Changed: strings.Join(changed, "; "), Affected: cells, affectedAll: fullItems, id: id,
			changes: changes, schemaNote: schemaNote, affected: webItems})
	}

	// A renamed action's two halves: its old table (at risk, or not
	// checked) and its new one (anywhere).
	oldAtRisk := map[string]Table{}
	for _, t := range r.AtRisk {
		if t.Deleted && t.RenamedTo != "" {
			oldAtRisk[t.Table] = t
		}
	}
	oldUnchecked := map[string]Unchecked{}
	for _, u := range r.Unchecked {
		if u.RenamedTo != "" {
			oldUnchecked[u.Table] = u
		}
	}
	paired := map[string]bool{}
	// renameRow adds the row of t's rename, if t is the new half of one:
	// changed is what it says t changes, after "renamed".
	renameRow := func(t Table, changed []string, changes []ledgerChange, schemaNote string) bool {
		if t.RenamedFrom == "" {
			return false
		}
		old, atRisk := oldAtRisk[t.RenamedFrom]
		u, unchecked := oldUnchecked[t.RenamedFrom]
		if !atRisk && !unchecked {
			return false
		}
		paired[t.RenamedFrom] = true
		model := n.code(t.RenamedFrom) + " → " + n.code(t.Table)
		tables, of := []Table{t}, []string{t.Table}
		if t.FromOld {
			of[0] = t.RenamedFrom
		}
		sev := TableSeverity(t)
		if atRisk {
			tables, of = append(tables, old), append(of, old.Table)
			sev = worse(sev, TableSeverity(old))
		}
		rowChanges := append([]ledgerChange{{verb: "renamed", label: "Renamed", muted: sev == SeverityLow}}, changes...)
		row(RowRenamed, sev, model, []string{strings.Join(append([]string{"renamed"}, changed...), ", ")}, rowChanges, schemaNote, tables, of, true)
		rows[len(rows)-1].changedLines = append([]string{"renamed"}, changed...)
		if unchecked {
			last := &rows[len(rows)-1]
			last.unchecked = true
			note := "❔ the old table wasn't checked: " + cell(u.Reason)
			nobody := func(s string) bool { return s == "nobody" }
			last.Affected = append(slices.DeleteFunc(last.Affected, nobody), note)
			notChecked := ledgerAffected{kind: "error", md: note, target: "Old table wasn't checked", noteMD: cell(u.Reason), tone: "warn"}
			none := func(a ledgerAffected) bool { return a.none }
			last.affectedAll = append(slices.DeleteFunc(slices.Clone(last.affectedAll), none), notChecked)
			last.affected = append(slices.DeleteFunc(last.affected, none), notChecked)
		}
		return true
	}

	for _, t := range r.AtRisk {
		if t.Deleted && t.RenamedTo != "" {
			continue
		}
		ch, schemaNote := structuredColumnChanges(t, base)
		if renameRow(t, columnChanges(t, base), ch, schemaNote) {
			continue
		}
		changed := columnChanges(t, base)
		if t.Deleted {
			changed = []string{"deleted"}
			ch = []ledgerChange{{verb: "deleted", label: "Deleted"}}
			schemaNote = ""
		}
		if t.New {
			changed = append([]string{"new, its table is already there"}, changed...)
			ch = append([]ledgerChange{{verb: "new", label: "New", md: "table already exists"}}, ch...)
		}
		row(RowAtRisk, TableSeverity(t), n.code(t.Table), changed, ch, schemaNote, []Table{t}, []string{t.Table}, false)
	}
	for _, t := range r.New {
		var compared []string // a renamed one not compared has no columns to tell of
		var ch []ledgerChange
		var schemaNote string
		if t.FromOld || t.Exists {
			compared = columnChanges(t, base)
			ch, schemaNote = structuredColumnChanges(t, base)
		}
		if renameRow(t, compared, ch, schemaNote) {
			continue
		}
		changed := []string{"new: nothing reads it yet"}
		ch = []ledgerChange{{verb: "new", label: "New", md: "nothing reads it yet", muted: true}}
		if len(t.ReadBy) > 0 {
			var by []string
			for _, r := range t.ReadBy {
				by = append(by, n.code(r))
			}
			changed = []string{"new: read by " + strings.Join(by, ", ") + " on this branch"}
			ch = []ledgerChange{{verb: "new", label: "New", md: "read by " + strings.Join(by, ", ") + " on this branch", muted: true}}
		}
		if t.Exists {
			changed = append([]string{"new, its table is already there"}, columnChanges(t, base)...)
			existCh, existNote := structuredColumnChanges(t, base)
			ch = append([]ledgerChange{{verb: "new", label: "New", md: "table already exists", muted: true}}, existCh...)
			schemaNote = existNote
		}
		row(RowNew, SeverityLow, n.code(t.Table), changed, ch, schemaNote, nil, nil, false)
	}
	for _, t := range r.Safe {
		ch, schemaNote := structuredColumnChanges(t, base)
		if renameRow(t, columnChanges(t, base), ch, schemaNote) {
			continue
		}
		row(RowSafe, SeverityLow, n.code(t.Table), columnChanges(t, base), ch, schemaNote, nil, nil, false)
	}
	for _, u := range r.Unchecked {
		if u.RenamedTo != "" && paired[u.Table] {
			continue
		}
		uch := []ledgerChange{{verb: "notChecked", label: "Not checked", md: cell(u.Reason)}}
		if renameRow(Table{Table: u.Table, RenamedFrom: u.RenamedFrom}, []string{"not checked: " + cell(u.Reason)}, uch, "") {
			rows[len(rows)-1].unchecked = true
			continue
		}
		rows = append(rows, LedgerRow{id: len(rows), Kind: RowUnchecked, Severity: SeverityUnknown, Model: n.code(u.Table),
			Changed: "not checked: " + cell(u.Reason), Affected: []string{"—"}, unchecked: true,
			changes:  uch,
			affected: []ledgerAffected{{kind: "none", md: "—", noteMD: "—", none: true}}})
	}
	// An old table paired with nothing (its new half isn't in the report)
	// is a deleted one.
	for _, t := range r.AtRisk {
		if t.Deleted && t.RenamedTo != "" && !paired[t.Table] {
			row(RowAtRisk, TableSeverity(t), n.code(t.Table), []string{"renamed to " + n.code(t.RenamedTo)},
				[]ledgerChange{{verb: "renamed", label: "Renamed to", md: n.code(t.RenamedTo)}}, "", []Table{t}, []string{t.Table}, true)
		}
	}
	slices.SortStableFunc(rows, func(a, b LedgerRow) int { return rowOrder(a) - rowOrder(b) })
	number := map[int]int{}
	for i := range rows {
		rows[i].Number = i + 1
		number[rows[i].id] = i + 1
	}
	for i := range every {
		every[i].Row = number[every[i].rowID]
	}
	// By row, as the ledger reads; within a row, as they were (readers
	// still to fix first).
	slices.SortStableFunc(every, func(a, b LedgerReader) int { return a.Row - b.Row })

	l := Ledger{Rows: rows}
	l.setReaders(every)

	fix, review, unknown, unchecked := 0, 0, 0, 0
	for _, row := range rows {
		if row.unchecked {
			unchecked++
		}
		switch {
		case row.Kind == RowUnchecked:
		case row.Kind != RowAtRisk && row.Kind != RowRenamed:
		case row.Severity == SeverityCritical:
			fix++
		case row.Severity == SeverityWarning:
			review++
		case row.Severity == SeverityUnknown:
			unknown++
		}
	}
	l.Verdict, l.HasVerdict = Worst(r)
	var todo []string
	if fix > 0 {
		todo = append(todo, fmt.Sprintf("%d to fix", fix))
	}
	if review > 0 {
		todo = append(todo, fmt.Sprintf("%d to review", review))
	}
	failedUnchecked := len(UncheckedFailures(r))
	partial := len(PartiallyChecked(r))
	compared := len(rows) - unchecked
	l.NoneChecked = unchecked > 0 && compared == 0
	switch {
	case r.NoChanges != "" && len(rows) == 0:
		l.Summary = r.NoChanges
	case len(todo) > 0:
		l.Summary = strings.Join(todo, ", ") + " before merging."
	case unknown > 0:
		l.Summary = fmt.Sprintf("The readers of %s couldn't be looked up.", plural(unknown, "model"))
	case failedUnchecked > 0 && partial > 0 && compared == 0:
		l.Summary = fmt.Sprintf("Couldn't check %s; types of %s couldn't be checked.", plural(failedUnchecked, "changed model"), plural(partial, "model"))
	case failedUnchecked > 0 && partial > 0:
		l.Summary = fmt.Sprintf("Nothing to fix in checked columns; %s couldn't be checked and types of %s couldn't be checked.", plural(failedUnchecked, "model"), plural(partial, "model"))
	case failedUnchecked > 0 && compared == 0:
		l.Summary = fmt.Sprintf("Couldn't check %s.", plural(failedUnchecked, "changed model"))
	case failedUnchecked > 0:
		l.Summary = fmt.Sprintf("Nothing to fix in %s; %d couldn't be checked.", plural(compared, "checked model"), failedUnchecked)
	case l.NoneChecked: // none can be, so none failed, but none passed either
		l.Summary = fmt.Sprintf("Nothing was checked: %s can't be compared with a table.", plural(unchecked, "changed model"))
	case partial > 0:
		l.Summary = fmt.Sprintf("Nothing to fix in checked columns; types of %s couldn't be checked.", plural(partial, "model"))
	default:
		l.Summary = "Nothing to fix."
	}

	l.Title = "Column impact"
	if c := r.Comparison; c != nil {
		l.Title += " · `" + c.HeadRef + "` → `" + strings.TrimPrefix(c.BaseRef, "origin/") + "`"
	}
	against := "prod tables"
	if r.Unset != "" {
		against = "the default targets"
	}
	if len(r.Against) > 0 {
		against += " in " + codeList(r.Against)
	} else if r.Unset == "" {
		against = "production schemas"
	}
	var ctx []string
	switch {
	case compared > 0:
		ctx = append(ctx, plural(compared, "model")+" compared with "+against)
		if unchecked > 0 {
			ctx = append(ctx, fmt.Sprintf("%d not checked", unchecked))
		}
	case unchecked > 0:
		ctx = append(ctx, plural(unchecked, "model")+" not checked")
	default:
		ctx = append(ctx, "0 models compared with "+against)
	}
	if ds := n.dataset(); ds != "" && len(rows) > 0 {
		ctx = append(ctx, "dataset `"+ds+"`")
	}
	if c := r.Comparison; c != nil && c.MergeBase != "" {
		ctx = append(ctx, "base `"+c.MergeBase[:min(len(c.MergeBase), 7)]+"`")
	}
	if c := r.Comparison; c != nil && strings.HasPrefix(c.HeadLabel, "pushed") {
		ctx = append(ctx, c.HeadLabel)
	}
	if r.Warehouse != nil {
		ctx = append(ctx, r.Warehouse.Line())
	}
	l.Context = strings.Join(ctx, " · ")

	l.setLegend()
	switch {
	case len(every) == 0:
	case r.Warehouse != nil && r.Warehouse.Lineage != "":
		l.Notes = append(l.Notes, "Readers come from "+r.Warehouse.Lineage+" lineage. "+
			"Only the changed models were checked on the SQL warehouse, so a changed reader that still names a dropped column isn't dry run.")
	default:
		l.Notes = append(l.Notes, "Readers come from Dataplex lineage of prod runs in the last 30 days, about 2 h behind. "+
			"A changed reader that still names a dropped column is dry run against the branch's table: a pass means it no longer reads it.")
	}
	if readsGraphs(r) {
		l.Notes = append(l.Notes, "Property graphs come from the compile, as lineage doesn't record what one reads.")
	}
	if readsCompiled(r) {
		l.Notes = append(l.Notes, "Some readers come from the column lineage dbt works out from the SQL at the merge-base.")
	}
	if readsExternal(r) {
		l.Notes = append(l.Notes, "External readers come from recent SELECT queries in warehouse query history.")
	}
	for _, w := range r.Warnings {
		if strings.TrimSpace(w) != "" {
			l.Notes = append(l.Notes, "⚠ "+w)
		}
	}
	if note := redefinedNote(r); note != "" {
		l.Notes = append(l.Notes, note)
	}
	if note := accessDeniedNote(r); note != "" {
		l.Notes = append(l.Notes, note)
	}
	if note := OnBaseNote(r); note != "" {
		l.Notes = append(l.Notes, note)
	}
	if hint := UnsetHint(r); hint != "" {
		l.Notes = append(l.Notes, hint)
	}
	return l
}

// accessDeniedNote returns a single actionable note when any BigQuery model hit
// a permission refusal during dry run, naming the denied table(s) and active
// Google account when known.
func accessDeniedNote(r *Report) string {
	if r.Warehouse != nil {
		return ""
	}
	var tables []string
	addTables := func(names []string) {
		for _, name := range names {
			if name != "" && !slices.Contains(tables, name) {
				tables = append(tables, name)
			}
		}
	}
	addTables(r.DeniedTables)
	denied := len(tables) > 0
	for _, t := range r.AtRisk {
		if t.SchemaFrom == SchemaFromSQL {
			denied = true
		}
	}
	for _, u := range r.Unchecked {
		if ts := deniedTableNames(u.Reason); len(ts) > 0 {
			addTables(ts)
			denied = true
		} else if low := strings.ToLower(u.Reason); strings.Contains(low, "access denied") || strings.Contains(low, "dry run denied") {
			denied = true
		}
	}
	if !denied {
		return ""
	}
	slices.Sort(tables)
	var b strings.Builder
	if len(tables) > 0 {
		shown := tables
		more := 0
		if len(shown) > 3 {
			shown, more = tables[:3], len(tables)-3
		}
		b.WriteString("BigQuery denied access to ")
		b.WriteString(codeList(shown))
		if more > 0 {
			fmt.Fprintf(&b, " (+%d more)", more)
		}
	} else {
		b.WriteString("BigQuery denied the dry run (permissions)")
	}
	if acct := strings.TrimSpace(r.AuthAccount); acct != "" {
		b.WriteString(" as `" + acct + "`")
	}
	switch len(tables) {
	case 0:
		b.WriteString(". Dry run as an account with the required BigQuery permissions")
	case 1:
		b.WriteString(". Dry run as an account that can read it")
	default:
		b.WriteString(". Dry run as an account that can read them")
	}
	b.WriteString(" (`gcloud auth application-default login --impersonate-service-account=...`), or run `xf check` in CI.")
	return b.String()
}

// readsCompiled says whether compiled lineage found a reader of something r
// drops or retypes.
func readsCompiled(r *Report) bool {
	for _, t := range r.AtRisk {
		for _, c := range t.Columns {
			if slices.ContainsFunc(c.Readers, func(x Reader) bool { return x.Compiled }) {
				return true
			}
		}
	}
	return false
}

// readsGraphs says whether a property graph reads something r drops,
// retypes or deletes.
func readsGraphs(r *Report) bool {
	graph := func(rs []Reader) bool { return slices.ContainsFunc(rs, func(x Reader) bool { return x.Graph }) }
	for _, t := range r.AtRisk {
		if graph(t.Readers) || slices.ContainsFunc(t.Columns, func(c Column) bool { return graph(c.Readers) }) {
			return true
		}
	}
	return false
}

// readsExternal says whether an external SELECT-only consumer reads something
// r drops, retypes or deletes.
func readsExternal(r *Report) bool {
	ext := func(rs []Reader) bool {
		return slices.ContainsFunc(rs, func(x Reader) bool { return x.Consumer != nil })
	}
	for _, t := range r.AtRisk {
		if ext(t.Readers) || slices.ContainsFunc(t.Columns, func(c Column) bool { return ext(c.Readers) }) {
			return true
		}
	}
	return false
}

// setReaders lists every reader, capped at MarkdownReaderList.
func (l *Ledger) setReaders(every []LedgerReader) {
	l.every, l.Readers, l.ReadersTotal, l.MoreReaders = every, every, len(every), 0
	if more := len(every) - MarkdownReaderList; more > 0 {
		l.Readers, l.MoreReaders = every[:MarkdownReaderList], more
	}
}

// setLegend explains the marks the rows use, in the legend's order.
func (l *Ledger) setLegend() {
	used := map[string]bool{}
	for _, row := range l.Rows {
		used[row.Mark()] = true
	}
	l.Legend = nil
	for _, e := range legend {
		if used[e.mark] {
			l.Legend = append(l.Legend, e.mark+" "+e.text)
		}
	}
}

// NeedsAttention says the row is one to fix, review or look into: marked
// 🚨, ⚠️ or ❔.
func (r LedgerRow) NeedsAttention() bool {
	switch r.Mark() {
	case "🚨", "⚠️", "❔":
		return true
	}
	return false
}

// Attention leaves out the rows that need no attention (see
// NeedsAttention), counting them in Hidden, and the readers of those rows.
// The rows left are numbered afresh; the summary and context still speak
// of every model.
func (l *Ledger) Attention() {
	number := map[int]int{}
	var rows []LedgerRow
	for _, row := range l.Rows {
		if !row.NeedsAttention() {
			l.Hidden++
			continue
		}
		number[row.Number] = len(rows) + 1
		row.Number = len(rows) + 1
		rows = append(rows, row)
	}
	var every []LedgerReader
	for _, e := range l.every {
		if n, ok := number[e.Row]; ok {
			e.Row = n
			every = append(every, e)
		}
	}
	l.Rows = rows
	l.setReaders(every)
	l.setLegend()
}

// HiddenLine says how many models Attention left out, "" when none.
func (l Ledger) HiddenLine() string {
	if l.Hidden == 0 {
		return ""
	}
	if l.Hidden == 1 {
		return "Not shown: 1 more model, which keeps its columns, is new, or changes only what nothing reads or the base branch already changes."
	}
	return "Not shown: " + plural(l.Hidden, "more model") + ", which keep their columns, are new, or change only what nothing reads or the base branch already changes."
}

// Markdown is the report for a pull request: a title and summary, then one
// row per model with what it changes and who that affects, then every
// reader.
func Markdown(r *Report) string { return markdown(r, false) }

// AttentionMarkdown is Markdown with only the rows that need attention
// (see Ledger.Attention).
func AttentionMarkdown(r *Report) string { return markdown(r, true) }

func markdown(r *Report, attention bool) string {
	l := BuildLedger(r)
	if attention {
		l.Attention()
	}
	lines := []string{"### " + l.Title, "", "**" + l.Summary + "** " + l.Context}
	if explain := explanation(r, len(l.Rows)+l.Hidden); explain != "" {
		lines = append(lines, "", explain)
	}
	switch {
	case len(l.Rows) == 0 && l.Hidden > 0:
		lines = append(lines, "", "Nothing needs attention.", "", "<sub>"+l.HiddenLine()+"</sub>")
	case len(l.Rows) == 0 && r.NoChanges != "": // the summary says it
	case len(l.Rows) == 0:
		lines = append(lines, "", "No table, view or incremental table changed.")
	default:
		// Bare numbers: #1 would link to issue 1 on GitHub and GitLab.
		lines = append(lines, "", "| # | | Model | What changed | Who is affected |", "| --: | :-: | --- | --- | --- |")
		for _, row := range l.Rows {
			lines = append(lines, fmt.Sprintf("| %d | %s | %s | %s | %s |", row.Number, row.Mark(), row.Model, row.Changed, strings.Join(row.Affected, "<br>")))
		}
		lines = append(lines, "", "<sub>"+strings.Join(l.Legend, " · ")+"</sub>")
		if hidden := l.HiddenLine(); hidden != "" {
			lines = append(lines, "", "<sub>"+hidden+"</sub>")
		}
	}
	if l.ReadersTotal > 0 {
		lines = append(lines, "", fmt.Sprintf("<details><summary>Every reader (%d)</summary>", l.ReadersTotal), "",
			"| Reader | Reads | Of | On this branch |", "| --- | --- | --- | --- |")
		for _, e := range l.Readers {
			lines = append(lines, fmt.Sprintf("| %s | %s | %d · %s | %s |", e.Reader, e.Reads, e.Row, e.Of, e.Note))
		}
		if l.MoreReaders > 0 {
			lines = append(lines, fmt.Sprintf("| +%d more | | | |", l.MoreReaders))
		}
		lines = append(lines, "", "</details>")
	}
	for _, note := range l.Notes {
		lines = append(lines, "", "<sub>"+note+"</sub>")
	}
	return strings.Join(lines, "\n")
}
