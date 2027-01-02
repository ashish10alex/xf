package cost

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/ansi"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// Options are how a report is priced and judged.
type Options struct {
	// USDPerTiB is the price of a TiB scanned; 0 means BigQuery's
	// on-demand price.
	USDPerTiB float64
	// Threshold is the total bytes the branch may scan; 0 is no limit.
	Threshold int64
	// DeltaThreshold is the net growth in bytes the branch may add over
	// the merge-base (see Report.Growth); 0 is no limit.
	DeltaThreshold int64
	// FailOnUnfiltered fails the gate when any estimated action reads a
	// partitioned table without naming its partition column, or that
	// couldn't be checked.
	FailOnUnfiltered bool
	// FailOnUnestimated fails the gate when any changed action could not
	// be estimated, or only partly.
	FailOnUnestimated bool
	// Color colours Text with ANSI escapes, for a terminal.
	Color bool
	// Width is the terminal's columns, which Text is laid out to fit; 0
	// leaves its lines long, for a pipe or a file.
	Width int
	// Attention lists, in Text and Markdown, only the actions that need a
	// look (see Action.NeedsAttention); the total still counts every one.
	Attention bool
	// GrowthOver is how many more bytes than at the merge-base a run may
	// scan before it needs a look; 0 is DefaultGrowthOver.
	GrowthOver int64
}

// DefaultGrowthOver is the growth in a run's bytes that needs a look by
// default: 1 GiB.
const DefaultGrowthOver int64 = 1 << 30

func (o Options) growthOver() int64 { return cmp.Or(max(o.GrowthOver, 0), DefaultGrowthOver) }

// NeedsAttention says a needs a look: it has no estimate, reads a
// partitioned table without a partition filter (or couldn't be checked for
// that), or its run scans o.GrowthOver or more than at the merge-base (than
// nothing, when that isn't known).
func (a Action) NeedsAttention(o Options) bool {
	if a.Estimate == nil || len(a.Unfiltered) > 0 || len(a.PartitionsUnread) > 0 {
		return true
	}
	growth, ok := a.Delta()
	if !ok {
		growth = a.Estimate.Bytes
	}
	return growth >= o.growthOver()
}

// shown are the actions Text and Markdown list, and how many o.Attention
// leaves out.
func (r *Report) shown(o Options) (actions []Action, hidden int) {
	if !o.Attention {
		return r.Actions, 0
	}
	for _, a := range r.Actions {
		if a.NeedsAttention(o) {
			actions = append(actions, a)
		} else {
			hidden++
		}
	}
	return actions, hidden
}

// HiddenLine says how many actions o.Attention leaves out, "" when none.
func HiddenLine(hidden int, o Options) string {
	if hidden == 0 {
		return ""
	}
	return fmt.Sprintf("Not shown: %s, estimated with partition filters and scanning less than %s more than at the merge-base; the total counts %s.",
		plural(hidden, "more action", "more actions"), warehouse.FormatBytes(o.growthOver()), map[bool]string{true: "it", false: "them"}[hidden == 1])
}

// ANSI styles of Text.
const (
	ansiBold   = "1"
	ansiDim    = "2"
	ansiRed    = "31"
	ansiGreen  = "32"
	ansiYellow = "33"
	ansiCyan   = "36"
)

// paint wraps s in the ANSI styles, when o.Color is set and s isn't empty.
func (o Options) paint(s string, styles ...string) string {
	if !o.Color || s == "" || len(styles) == 0 {
		return s
	}
	return "\x1b[" + strings.Join(styles, ";") + "m" + s + "\x1b[0m"
}

// prose is s wrapped between words for Text, its lines after the first
// starting with indent.
func (o Options) prose(s, indent string) string {
	return ansi.Wrap(s, min(o.Width, ansi.ProseWidth), 0, indent)
}

// paintDelta colours text, a's change against the merge-base: more
// bytes red, fewer green, a new action cyan.
func (o Options) paintDelta(a Action, text string) string {
	d, ok := a.Delta()
	switch {
	case a.New:
		return o.paint(text, ansiCyan)
	case ok && d > 0:
		return o.paint(text, ansiRed)
	case ok && d < 0:
		return o.paint(text, ansiGreen)
	}
	return o.paint(text, ansiDim)
}

func (o Options) price() float64 {
	if o.USDPerTiB > 0 {
		return o.USDPerTiB
	}
	return warehouse.OnDemandUSDPerTiB
}

// USD is the price of scanning bytes.
func (o Options) USD(bytes int64) float64 {
	return float64(bytes) / (1 << 40) * o.price()
}

// FormatUSD is "$26.25", or "$0.003" under a dollar.
func FormatUSD(v float64) string {
	if v >= 1 {
		return fmt.Sprintf("$%.2f", v)
	}
	return fmt.Sprintf("$%.3f", v)
}

// Size is an estimate as shown: "≤ 1.20 GiB".
func Size(e Estimate) string { return e.Bound() + warehouse.FormatBytes(e.Bytes) }

// DeltaText is the action's change against the merge-base as shown: "new",
// "+1.20 GiB", "-300.00 MiB", "no change", or "" when it isn't known.
func DeltaText(a Action) string {
	if a.New {
		return "new"
	}
	d, ok := a.Delta()
	switch {
	case !ok:
		return ""
	case d == 0:
		return "no change"
	case d < 0:
		return "-" + warehouse.FormatBytes(-d)
	}
	return "+" + warehouse.FormatBytes(d)
}

// SignedUSD is "+$0.52" or "-$0.522".
func SignedUSD(v float64) string {
	if v < 0 {
		return "-" + FormatUSD(-v)
	}
	return "+" + FormatUSD(v)
}

// ChangeText is DeltaText with what it costs: "-85.51 GiB (-$0.522)".
func ChangeText(a Action, o Options) string {
	text := DeltaText(a)
	if d, ok := a.Delta(); ok && d != 0 {
		text += " (" + SignedUSD(o.USD(d)) + ")"
	}
	return text
}

// WasText is what the action scanned at the merge-base and cost there,
// "89.44 GiB · $0.546"; "" when that isn't known, or is what it scans now.
func WasText(a Action, o Options) string {
	if d, ok := a.Delta(); !ok || d == 0 {
		return ""
	}
	return Size(*a.Base) + " · " + FormatUSD(o.USD(a.Base.Bytes))
}

// FirstBuildNote is the note on a first build's estimate, with what each
// later run scans when that is known.
func FirstBuildNote(a Action, o Options) string {
	if then := IncrementalText(a, o); then != "" {
		return "first run: full build; then " + then + " a run, sized on dev's copy"
	}
	return "first run: full build; later runs not known until dev has the table"
}

// PartlyEstimatedNote says why a's estimate is only a floor, "" when it
// isn't one.
func PartlyEstimatedNote(a Action) string {
	if !a.PartlyEstimated() {
		return ""
	}
	return cmp.Or(LeftOutNote(a), "BigQuery couldn't size all of its query")
}

// LeftOutNote is the note on an estimate that leaves out statements of the
// action's script, or was dry run without the DML in its
// pre_operations: "DML in pre_operations left out: dry running it needs
// bigquery.tables.updateData on its own table". It is "" when none was.
func LeftOutNote(a Action) string {
	w := a.LeftOutDML
	if n := a.LeftOutStatements; w == nil && n > 0 {
		return plural(n, "statement", "statements") + " of its script left out: BigQuery gives no size for " + map[bool]string{true: "it", false: "them"}[n == 1]
	}
	if w == nil {
		return ""
	}
	table := impact.ShortTable(w.Table)
	if strings.EqualFold(w.Table, a.Name) || strings.EqualFold(w.Table, a.DryRunAs) {
		table = "its own table"
	}
	return "DML in pre_operations left out: dry running it needs " + w.Permission + " on " + table
}

// Note says u couldn't be checked, and why.
func (u PartitionUnread) Note() string {
	return "partition filter not checked: couldn't read the partitioning of " + impact.ShortTable(u.Table) + " (" + firstLine(u.Error) + ")"
}

// uncheckedFilters is "2 queries not checked for a partition filter".
func uncheckedFilters(n int) string {
	return plural(n, "query", "queries") + " not checked for a partition filter"
}

// IncrementalText is what a first build's later runs scan and cost each,
// "4.20 GiB · $0.026"; "" when that isn't known.
func IncrementalText(a Action, o Options) string {
	if !a.FirstBuild || a.Incremental == nil {
		return ""
	}
	return Size(*a.Incremental) + " · " + FormatUSD(o.USD(a.Incremental.Bytes))
}

// LaterLine is "Each run after the first: 5.12 GiB | $0.031" when an
// incremental table's first build is in the total: what a run scans once
// it is built. It is "" when there is none, or the later runs of one
// aren't known.
func LaterLine(r *Report, o Options) string {
	total, bound, ok := r.Later()
	if !ok {
		return ""
	}
	return fmt.Sprintf("Each run after the first: %s%s | %s%s", bound, warehouse.FormatBytes(total), bound, FormatUSD(o.USD(total)))
}

// onDefault says the default branch itself was checked with nothing changed,
// so there is no total, and no gate that passed.
func (r *Report) onDefault() bool {
	return r.NoChanges != "" && len(r.Actions) == 0 && (r.PastRuns == nil || len(r.PastRuns.Runs) == 0)
}

// GateLine says how the report compares with the enabled gates in o; "" when
// none is set, or there was nothing to check.
func GateLine(r *Report, o Options) string {
	if !r.HasGate(o) || r.onDefault() {
		return ""
	}
	onlyThreshold := o.Threshold > 0 && o.DeltaThreshold <= 0 && !o.FailOnUnfiltered && !o.FailOnUnestimated
	if r.PastRuns != nil {
		if o.FailOnUnfiltered {
			var failed []string
			if n := r.UnfilteredCount(); n > 0 {
				failed = append(failed, plural(n, "query", "queries")+" missing a partition/cluster filter")
			}
			if n := r.PartitionsUnreadCount(); n > 0 {
				failed = append(failed, uncheckedFilters(n))
			}
			if len(failed) > 0 {
				return "Gate failed: " + strings.Join(failed, "; ")
			}
			if o.Threshold > 0 || o.DeltaThreshold > 0 || o.FailOnUnestimated {
				return "Gate passed: no missing partition/cluster filters (byte/estimate gates do not apply to past runs)"
			}
			return "Gate passed: no missing partition/cluster filters"
		}
		if onlyThreshold {
			return "Gate not applied: there is no estimate to compare with " + warehouse.FormatBytes(o.Threshold) + ", only past runs"
		}
		return "Gate not applied: there is no estimate to gate on, only past runs"
	}
	total, _ := r.Total()
	est, unest := r.Estimated(), r.Unestimated()
	var uncounted []string
	if unest > 0 {
		uncounted = append(uncounted, plural(unest, "action", "actions")+" not estimated, not counted")
	}
	partly := ""
	if n := r.PartlyEstimatedCount(); n > 0 {
		partly = plural(n, "action", "actions") + " only partly estimated"
		uncounted = append(uncounted, partly)
	}
	unestSuffix := ""
	if len(uncounted) > 0 {
		unestSuffix = " (" + strings.Join(uncounted, "; ") + ")"
	}
	if onlyThreshold {
		if r.Exceeds(o.Threshold) {
			return fmt.Sprintf("Gate failed: %s exceeds the limit of %s", warehouse.FormatBytes(total), warehouse.FormatBytes(o.Threshold))
		}
		return fmt.Sprintf("Gate passed: %s is within the limit of %s%s", warehouse.FormatBytes(total), warehouse.FormatBytes(o.Threshold), unestSuffix)
	}
	var failed, passed []string
	if o.Threshold > 0 {
		if r.Exceeds(o.Threshold) {
			failed = append(failed, fmt.Sprintf("%s exceeds the limit of %s", warehouse.FormatBytes(total), warehouse.FormatBytes(o.Threshold)))
		} else {
			passed = append(passed, fmt.Sprintf("%s is within the limit of %s%s", warehouse.FormatBytes(total), warehouse.FormatBytes(o.Threshold), unestSuffix))
		}
	}
	if o.DeltaThreshold > 0 {
		noBase := r.BaseError != "" || r.BasePending
		if r.ExceedsDelta(o.DeltaThreshold) {
			if noBase {
				failed = append(failed, fmt.Sprintf("no merge-base: total of %s exceeds the delta limit of %s", warehouse.FormatBytes(r.Growth()), warehouse.FormatBytes(o.DeltaThreshold)))
			} else {
				failed = append(failed, fmt.Sprintf("growth of %s exceeds the delta limit of %s", warehouse.FormatBytes(r.Growth()), warehouse.FormatBytes(o.DeltaThreshold)))
			}
		} else if noBase {
			passed = append(passed, fmt.Sprintf("no merge-base: total is within the delta limit of %s%s", warehouse.FormatBytes(o.DeltaThreshold), unestSuffix))
		} else {
			passed = append(passed, fmt.Sprintf("growth is within the delta limit of %s%s", warehouse.FormatBytes(o.DeltaThreshold), unestSuffix))
		}
	}
	if o.FailOnUnfiltered {
		if n := r.UnfilteredCount(); n > 0 {
			failed = append(failed, plural(n, "query", "queries")+" missing a partition filter")
		}
		if n := r.PartitionsUnreadCount(); n > 0 {
			failed = append(failed, uncheckedFilters(n))
		}
		switch {
		case r.UnfilteredTripped(o):
		case unest > 0:
			passed = append(passed, fmt.Sprintf("no missing partition filters among %d estimated; %d not checked", est, unest))
		default:
			passed = append(passed, "no missing partition filters")
		}
	}
	if o.FailOnUnestimated {
		if unest > 0 {
			failed = append(failed, plural(unest, "action", "actions")+" could not be estimated")
		}
		if partly != "" {
			failed = append(failed, partly)
		}
		if !r.UnestimatedTripped(o) {
			passed = append(passed, "every action estimated")
		}
	}
	if len(failed) > 0 {
		return "Gate failed: " + strings.Join(failed, "; ")
	}
	return "Gate passed: " + strings.Join(passed, "; ")
}

// UnsetHint is what a report whose dry runs read the default tables says,
// as Markdown: they may be dev tables, and the setting that reads prod's.
// It is "" when the setting is set.
func UnsetHint(r *Report) string {
	if r.PastRuns != nil {
		return pastUnsetHint(r)
	}
	switch r.Unset {
	case "":
		return ""
	case "dbtProdTarget":
		return "Dry run against the default target of your dbt profile, which may be a dev target. Set `dbtProdTarget` to dry run against prod."
	}
	return "Dry run against the project's default targets, which may be dev tables. Set `" + r.Unset + "` to dry run against prod."
}

// Explanation says in a sentence, as Markdown, what was dry run: the
// branch the actions came from, the base it was diffed against and the
// tables and project the dry runs read. It is "" when the report has no
// comparison or no action was estimated.
func Explanation(r *Report) string {
	c := r.Comparison
	if c == nil || !r.anyEstimated() {
		return ""
	}
	from := "`" + c.HeadRef + "`"
	if strings.HasPrefix(c.HeadLabel, "pushed") {
		from = "the pushed " + from
	}
	when := ", on the branch and at the merge-base,"
	if r.BaseError != "" {
		when = ""
	}
	tables := "the live tables"
	if r.Unset != "" {
		tables = "the default target tables"
	}
	where := " in BigQuery"
	if project, location, ok := strings.Cut(r.DryRunIn, " ("); ok {
		where = " in `" + project + "` (" + location
	} else if r.DryRunIn != "" {
		where = " in `" + r.DryRunIn + "`"
	}
	return "The actions came from " + from + " diffed against `" + strings.TrimPrefix(c.BaseRef, "origin/") +
		"`, and their queries" + when + " were dry run against " + tables + where + "; nothing was run."
}

// DryRunLine is where the dry runs ran and what they were compiled with,
// as the page shows them under its branch line: "dry run in acme-prod (EU)
// · compiled with prodCompilerOptions". code formats each value, such as
// in backticks for Markdown. It is "" when the report says neither.
func DryRunLine(r *Report, code func(string) string) string {
	var parts []string
	if r.DryRunIn != "" {
		parts = append(parts, "dry run in "+code(r.DryRunIn))
	}
	if r.BilledIn != "" {
		parts = append(parts, "billed to "+code(r.BilledIn))
	}
	if r.Compiled != "" {
		parts = append(parts, "compiled with "+code(r.Compiled))
	}
	return strings.Join(parts, " · ")
}

func (r *Report) anyEstimated() bool {
	for _, a := range r.Actions {
		if a.Estimate != nil {
			return true
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(width-utf8.RuneCountInString(s), 0))
}

func padLeft(s string, width int) string {
	return strings.Repeat(" ", max(width-utf8.RuneCountInString(s), 0)) + s
}

// waitsByAction are the tables the branch adds that each action not
// estimated waits on, by its Name.
func waitsByAction(r *Report) map[string][]string {
	out := map[string][]string{}
	for _, s := range SkippedActions(r) {
		if len(s.Waits) > 0 {
			out[s.Action.Name] = s.Waits
		}
	}
	return out
}

// textHead starts Text: the branches compared, what the report comes to,
// and what it is of.
func textHead(b *strings.Builder, r *Report, o Options, summary string, styles []string, context ...string) {
	title := "Query cost"
	if c := r.Comparison; c != nil {
		title += " · " + c.HeadRef + " → " + strings.TrimPrefix(c.BaseRef, "origin/")
		context = append(context, c.HeadLabel, "base "+c.MergeBase[:min(len(c.MergeBase), 7)])
	}
	b.WriteString(o.paint(title, ansiBold) + "\n")
	b.WriteString(o.paint(o.prose(summary, ""), styles...) + "\n")
	if line := DryRunLine(r, func(s string) string { return s }); line != "" {
		context = append(context, line)
	}
	b.WriteString(o.prose(strings.Join(context, " · "), "") + "\n")
}

// Verdicts of a Summary, named as the impact report's are.
const (
	VerdictFix    = "fix"    // a gate tripped
	VerdictReview = "review" // an action needs a look
	VerdictOK     = "ok"
)

// verdictStyles are how a terminal shows a verdict's summary.
func verdictStyles(verdict string) []string {
	switch verdict {
	case VerdictFix:
		return []string{ansiBold, ansiRed}
	case VerdictReview:
		return []string{ansiBold, ansiYellow}
	case VerdictOK:
		return []string{ansiBold, ansiGreen}
	}
	return []string{ansiBold}
}

// Empty is what a report with no action to estimate, or no past run to
// show, says.
func (r *Report) Empty() string {
	if r.PastRuns != nil {
		return cmp.Or(r.NoChanges, "Nothing to show: the branch changes no model.")
	}
	return cmp.Or(r.NoChanges, "Nothing to estimate: the branch changes no action with a query to dry run.")
}

// Summary is what a run of the branch comes to, in a line, and its verdict,
// "" for past runs with nothing to say about them.
func Summary(r *Report, o Options) (line, verdict string) {
	if r.PastRuns != nil {
		return pastSummary(r, o)
	}
	verdict = VerdictOK
	switch {
	case r.GateTripped(o):
		verdict = VerdictFix
	case slices.ContainsFunc(r.Actions, func(a Action) bool { return a.NeedsAttention(o) }):
		verdict = VerdictReview
	}
	est := r.Estimated()
	switch {
	case len(r.Actions) == 0:
		if r.NoChanges != "" && verdict == VerdictOK {
			verdict = "" // nothing was checked
		}
		return r.Empty(), verdict
	case est == 0:
		return "Cost unknown: " + plural(len(r.Actions), "changed action", "changed actions") + " could not be estimated.", verdict
	}
	total, bound := r.Total()
	s := fmt.Sprintf("%s%s per run (%s%s)", bound, warehouse.FormatBytes(total), bound, FormatUSD(o.USD(total)))
	if base, ok := r.BaseTotal(); ok && r.Comparison != nil {
		on := strings.TrimPrefix(r.Comparison.BaseRef, "origin/")
		switch d := total - base; {
		case d > 0:
			s += fmt.Sprintf(", %s more than %s", warehouse.FormatBytes(d), on)
		case d < 0:
			s += fmt.Sprintf(", %s less than %s", warehouse.FormatBytes(-d), on)
		default:
			s += ", the same as " + on
		}
	}
	if n := r.UnfilteredCount(); n > 0 {
		s += " · " + plural(n, "query", "queries") + " missing a partition filter"
	}
	if n := r.PartitionsUnreadCount(); n > 0 {
		s += " · " + uncheckedFilters(n)
	}
	if n := r.Unestimated(); n > 0 {
		s += fmt.Sprintf(" · %d not estimated", n)
	}
	return s, verdict
}

// Text is the report for a terminal: what a run comes to; a table of the
// estimated actions, most bytes first, with what each scanned and cost at
// the merge-base, on the branch, and the change, and its notes under it;
// their total; the actions not estimated, with why; and how the total
// compares with o.Threshold.
func Text(r *Report, o Options) string {
	if r.PastRuns != nil {
		return pastText(r, o)
	}
	var b strings.Builder
	summary, verdict := Summary(r, o)
	textHead(&b, r, o, summary, verdictStyles(verdict), plural(len(r.Actions), "changed action", "changed actions"))
	warn := func(s string, style string) { b.WriteString(o.paint(o.prose("⚠ "+s, "  "), style) + "\n") }
	if hint := UnsetHint(r); hint != "" {
		warn(strings.ReplaceAll(hint, "`", ""), ansiYellow)
	}
	if r.ProdUnbuiltNote != "" {
		warn(r.ProdUnbuiltNote, ansiYellow)
	}
	for _, risk := range r.ProdRisks {
		warn(ProdRiskText(risk), ansiRed)
	}
	for _, p := range r.Prerequisites {
		warn(PrerequisiteText(p), ansiYellow)
	}
	actions, hidden := r.shown(o)
	if len(actions) == 0 && hidden > 0 {
		b.WriteString("\nNothing needs attention.\n")
	}
	var estimated, others []Action
	for _, a := range actions {
		if a.Estimate != nil {
			estimated = append(estimated, a)
		} else {
			others = append(others, a)
		}
	}
	t := costTable(r, estimated, o)
	if len(estimated) > 0 {
		b.WriteString("\n" + t.line(t.header, o) + "\n")
		for _, row := range t.rows {
			b.WriteString(t.line(row, o) + "\n")
		}
		rule := max(t.width(), 60)
		if o.Width > 0 {
			rule = min(rule, o.Width)
		}
		b.WriteString(o.paint(strings.Repeat("─", rule), ansiDim) + "\n")
		b.WriteString(t.line(t.total, o) + "\n")
	}
	if later := LaterLine(r, o); later != "" {
		b.WriteString(later + "\n")
	}
	if line := HiddenLine(hidden, o); line != "" {
		if len(estimated) > 0 {
			b.WriteString("\n")
		}
		b.WriteString(o.paint(o.prose(line, ""), ansiDim) + "\n")
	}
	if len(t.footnotes) > 0 {
		b.WriteString("\n")
		for i, note := range t.footnotes {
			b.WriteString(o.paint(o.prose(Superscript(i+1)+" "+note, "  "), ansiDim) + "\n")
		}
	}
	if len(others) > 0 {
		b.WriteString(notEstimatedText(r, others, o))
	}
	if gate := GateLine(r, o); gate != "" {
		mark, styles := "✓ ", []string{ansiGreen}
		if r.GateTripped(o) {
			mark, styles = "✗ ", []string{ansiBold, ansiRed}
		}
		b.WriteString("\n" + o.paint(o.prose(mark+gate, "  "), styles...) + "\n")
	}
	return b.String()
}

// textNotes are notes as branches under the row they are about, whose
// name starts at column 2.
func textNotes(notes []string, o Options) string {
	var b strings.Builder
	for i, n := range notes {
		branch, trunk := "├─ ", "│  "
		if i == len(notes)-1 {
			branch, trunk = "└─ ", "   "
		}
		b.WriteString("\n  " + o.paint(branch, ansiDim) + ansi.Wrap(n, o.Width, 5, "  "+o.paint(trunk, ansiDim)))
	}
	return b.String()
}

// tcell is a cell of Text's table: its text and ANSI styles.
type tcell struct {
	text   string
	styles []string
}

func cellOf(text string, styles ...string) tcell { return tcell{text, styles} }

// trow is a row of Text's table: a mark, the action's name, a cell per
// figure column, and notes under them.
type trow struct {
	header bool   // the labels over the columns
	mark   string // painted already
	name   tcell
	cells  []tcell
	notes  []string // painted already
}

// ttable is Text's table: a group of two figure columns, bytes and
// dollars, per run compared (the merge-base, when known, and the branch),
// then the change, when known; and a total row under them.
type ttable struct {
	header trow
	rows   []trow
	total  trow
	groups []string // the label over each group of two columns
	widths []int    // the name's, then each figure column's
	// stacked puts each name on a line over its figures, for a terminal
	// too narrow for both.
	stacked bool
	// footnotes are the notes too long for a row, each said once under
	// the table; a row names its own by number.
	footnotes []string
}

// costTable lays out the estimated actions of r for Text. On a terminal
// too narrow for it, short labels stand in for the branches' names, which
// the title gives, and then the names go over their figures.
func costTable(r *Report, estimated []Action, o Options) ttable {
	l := Layout(r, estimated, o)
	t := layTable(l, o)
	if o.Width <= 0 || t.width() <= o.Width {
		return t
	}
	l.HeadLabel = "branch"
	if l.BaseLabel != "" {
		l.BaseLabel = "base"
	}
	t = layTable(l, o)
	if t.width() > o.Width {
		t.stacked, t.widths[0] = true, 0
	}
	return t
}

func layTable(l Table, o Options) ttable {
	withBase := l.BaseLabel != ""
	t := ttable{groups: []string{l.HeadLabel}, footnotes: l.Footnotes}
	if withBase {
		t.groups = []string{l.BaseLabel, l.HeadLabel, "change"}
	}
	trend := map[string]string{TrendUp: ansiRed, TrendDown: ansiGreen, TrendSame: ansiDim, TrendNew: ansiCyan, "": ansiDim}
	// cells are row's figures: the branch's scans styled head, and its cost
	// headCost.
	cells := func(row TableRow, head, headCost []string) []tcell {
		var out []tcell
		if withBase {
			out = append(out, cellOf(row.Base.Scans, ansiDim), cellOf(row.Base.Cost, ansiDim))
		}
		out = append(out, cellOf(row.Head.Scans, head...), cellOf(row.Head.Cost, headCost...))
		if withBase {
			out = append(out, cellOf(row.Change.Scans, trend[row.Trend]), cellOf(row.Change.Cost, trend[row.Trend]))
		}
		return out
	}
	for _, lr := range l.Rows {
		a := lr.Action
		name := lr.Name
		for _, m := range lr.Marks {
			name += " " + Superscript(m)
		}
		row := trow{mark: o.paint("✓", ansiGreen), name: cellOf(name)}
		head := []string{ansiBold}
		if len(a.Unfiltered) > 0 || len(a.PartitionsUnread) > 0 {
			row.mark, head = o.paint("⚠", ansiYellow), []string{ansiBold, ansiYellow}
		}
		row.cells = cells(lr, head, []string{ansiDim})
		for _, u := range a.Unfiltered {
			what := "missing partition filter: "
			if u.MergeTarget {
				what = "missing partition filter on the MERGE target: "
			}
			row.notes = append(row.notes, o.paint(what+u.Column+" on "+impact.ShortTable(u.Table), ansiYellow))
		}
		for _, u := range a.PartitionsUnread {
			row.notes = append(row.notes, o.paint(u.Note(), ansiYellow))
		}
		if lr.FullRefresh != "" {
			row.notes = append(row.notes, "full refresh "+lr.FullRefresh)
		}
		for _, d := range a.FromDev {
			row.notes = append(row.notes, "reads "+impact.ShortTable(d.Table)+" from dev")
		}
		t.rows = append(t.rows, row)
	}
	t.total = trow{mark: " ", name: cellOf("total", ansiBold), cells: cells(l.Total, []string{ansiBold}, []string{ansiBold})}

	t.widths = make([]int, 1+2*len(t.groups))
	for _, row := range append(slices.Clone(t.rows), t.total) {
		t.widths[0] = max(t.widths[0], utf8.RuneCountInString(row.name.text))
		for i, c := range row.cells {
			t.widths[i+1] = max(t.widths[i+1], utf8.RuneCountInString(c.text))
		}
	}
	label := "action"
	if l.Dataset != "" {
		label = l.Dataset
	}
	t.widths[0] = max(t.widths[0], utf8.RuneCountInString(label))
	// A group's label longer than its two columns widens the first.
	for g, label := range t.groups {
		if short := utf8.RuneCountInString(label) - (t.widths[1+2*g] + 2 + t.widths[2+2*g]); short > 0 {
			t.widths[1+2*g] += short
		}
	}
	t.header = trow{header: true, mark: " ", name: cellOf(label, ansiDim)}
	for _, label := range t.groups {
		t.header.cells = append(t.header.cells, cellOf(""), cellOf(label, ansiDim))
	}
	return t
}

// width is how wide the table's figures are, without notes.
func (t ttable) width() int {
	w := 2 + t.widths[0]
	for g := range t.groups {
		w += 3 + t.widths[1+2*g] + 2 + t.widths[2+2*g]
	}
	return w
}

// line is row laid out in t's columns: the name left-aligned, each figure
// right-aligned, two spaces between a group's columns and three between
// groups. A header row's label spans its group, right-aligned. The row's
// notes follow on lines of their own.
func (t ttable) line(row trow, o Options) string {
	var b strings.Builder
	b.WriteString(row.mark + " " + o.paint(row.name.text, row.name.styles...))
	if t.stacked {
		b.WriteString("\n  ")
	} else {
		b.WriteString(strings.Repeat(" ", t.widths[0]-utf8.RuneCountInString(row.name.text)))
	}
	for g := range t.groups {
		first, second := row.cells[2*g], row.cells[2*g+1]
		b.WriteString("   ")
		if row.header {
			// Its label is over the whole group.
			span := t.widths[1+2*g] + 2 + t.widths[2+2*g]
			b.WriteString(strings.Repeat(" ", span-utf8.RuneCountInString(second.text)) + o.paint(second.text, second.styles...))
			continue
		}
		b.WriteString(strings.Repeat(" ", t.widths[1+2*g]-utf8.RuneCountInString(first.text)) + o.paint(first.text, first.styles...))
		b.WriteString("  " + strings.Repeat(" ", t.widths[2+2*g]-utf8.RuneCountInString(second.text)) + o.paint(second.text, second.styles...))
	}
	return strings.TrimRight(b.String(), " ") + textNotes(row.notes, o)
}

// runCell is a run's scans and cost in a Markdown table, "**4.20 GiB** ·
// $0.026" when the total counts it, "–" when not known.
func runCell(e *Estimate, counted bool, o Options) string {
	if e == nil {
		return "–"
	}
	size := Size(*e)
	if counted {
		size = "**" + size + "**"
	}
	return size + " · " + FormatUSD(o.USD(e.Bytes))
}

// cell escapes s for a Markdown table cell.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

// markdownFootnote explains the figures.
const markdownFootnote = "Bytes are BigQuery dry-run estimates of each changed action's query; nothing was run. " +
	"The total counts the figure in bold: a table's run, an incremental table's incremental run, or its full build while its table isn't built yet, whose incremental run is then sized on dev's copy. Change is against the same action at the merge-base. " +
	"A missing partition filter means the query never names the partition column of a partitioned table it reads."

// Markdown is the report for a pull request.
func Markdown(r *Report, o Options) string {
	if r.PastRuns != nil {
		return pastMarkdown(r, o)
	}
	lines := []string{"### Query Cost of Branch Changes", ""}
	if c := r.Comparison; c != nil {
		lines = append(lines, fmt.Sprintf("**Branch:** `%s` vs `%s` @ `%s` | %s", c.HeadRef, c.BaseRef, c.MergeBase[:min(len(c.MergeBase), 7)], c.HeadLabel), "")
		if line := DryRunLine(r, func(s string) string { return "`" + s + "`" }); line != "" {
			lines = append(lines, strings.ToUpper(line[:1])+line[1:], "")
		}
		if explain := Explanation(r); explain != "" {
			lines = append(lines, explain, "")
		}
	}
	if len(r.ProdRisks) > 0 {
		lines = append(lines, "🚨 **Prod breakage risk:**", "")
		for _, risk := range r.ProdRisks {
			lines = append(lines, "- "+prodRiskMarkdown(risk))
		}
		lines = append(lines, "")
	}
	if len(r.Prerequisites) > 0 {
		lines = append(lines, "⚠️ **Missing external prerequisite:**", "")
		for _, p := range r.Prerequisites {
			lines = append(lines, "- "+prerequisiteMarkdown(p))
		}
		lines = append(lines, "")
	}
	if r.ProdUnbuiltNote != "" {
		lines = append(lines, "⚠️ "+r.ProdUnbuiltNote, "")
	}
	est, totalActions := r.Estimated(), len(r.Actions)
	if r.onDefault() { // said below
	} else if totalActions > 0 && est == 0 {
		lines = append(lines, fmt.Sprintf("**Total scanned:** unknown *(none of %s could be estimated)*", plural(totalActions, "action", "actions")))
	} else {
		total, bound := r.Total()
		coverage := ""
		if est < totalActions {
			coverage = fmt.Sprintf("%d of %d actions estimated; ", est, totalActions)
		}
		lines = append(lines, fmt.Sprintf("**Total scanned:** %s%s | **Estimated cost:** %s%s (%son demand, at %s per TiB)",
			bound, warehouse.FormatBytes(total), bound, FormatUSD(o.USD(total)), coverage, FormatUSD(o.price())))
	}
	if later := LaterLine(r, o); later != "" {
		lines = append(lines, "", later)
	}
	if line := FromDevLine(r); line != "" {
		lines = append(lines, "", strings.ToUpper(line[:1])+line[1:]+".")
	}
	if gate := GateLine(r, o); gate != "" {
		mark := "✅"
		if r.GateTripped(o) {
			mark = "❌"
		}
		lines = append(lines, "", mark+" "+gate)
	}
	var estimated, others []Action
	actions, hidden := r.shown(o)
	for _, a := range actions {
		if a.Estimate != nil {
			estimated = append(estimated, a)
		} else {
			others = append(others, a)
		}
	}
	if len(r.Actions) == 0 {
		lines = append(lines, "", r.Empty())
	}
	if len(estimated) > 0 {
		lines = append(lines, "", "| Action | Type | Full build (dry run) | Incremental (dry run) | Change | Notes |", "| --- | --- | ---: | ---: | ---: | --- |")
		for _, a := range estimated {
			var notes []string
			for _, u := range a.Unfiltered {
				if u.MergeTarget {
					notes = append(notes, fmt.Sprintf("⚠️ MERGE target has no partition filter in ON: `%s` of `%s`", cell(u.Column), cell(impact.ShortTable(u.Table))))
				} else {
					notes = append(notes, fmt.Sprintf("⚠️ no partition filter: `%s` of `%s`", cell(u.Column), cell(impact.ShortTable(u.Table))))
				}
			}
			for _, u := range a.PartitionsUnread {
				notes = append(notes, "⚠️ "+cell(u.Note()))
			}
			if a.FirstBuild {
				notes = append(notes, "new: its first run is a full build, counted")
			}
			if note := LeftOutNote(a); note != "" {
				notes = append(notes, cell(note))
			}
			for _, d := range a.FromDev {
				notes = append(notes, fmt.Sprintf("reads `%s` from dev", cell(impact.ShortTable(d.Table))))
			}
			if a.FileName != "" {
				notes = append(notes, "`"+cell(a.FileName)+"`")
			}
			change := ChangeText(a, o)
			if was := WasText(a, o); was != "" {
				change += ", was " + was
			}
			full, incremental, counted := a.Runs()
			lines = append(lines, fmt.Sprintf("| `%s` | %s | %s | %s | %s | %s |", cell(impact.ShortTable(a.Name)), cell(a.Type),
				runCell(full, counted == RunFull, o), runCell(incremental, counted == RunIncremental, o), change, strings.Join(notes, " · ")))
		}
	}
	if line := HiddenLine(hidden, o); line != "" {
		lines = append(lines, "", line)
	}
	if r.BaseError != "" {
		lines = append(lines, "", "Change is blank: the merge-base could not be compiled ("+cell(firstLine(r.BaseError))+").")
	}
	if len(others) > 0 {
		lines = append(lines, "", fmt.Sprintf("**Not estimated (%d)**, and not in the total:", len(others)), "")
		lines = append(lines, markdownSkipped(r)...)
	}
	lines = append(lines, "", "<sub>"+markdownFootnote+"</sub>", "")
	if hint := UnsetHint(r); hint != "" {
		lines = append(lines, "<sub>"+hint+"</sub>", "")
	}
	return strings.Join(lines, "\n")
}

// markdownSkipped formats the actions without an estimate by root cause:
//  1. Missing tables (not added on this branch) that need checking.
//  2. New tables added on this branch, with the actions and assertions
//     waiting on each one.
//  3. Other reasons (external tables, scripts, dry-run errors), grouped by
//     reason.
func markdownSkipped(r *Report) []string {
	skipped := SkippedActions(r)
	type waitingGroup struct {
		reads      string
		actions    []string
		assertions int
	}
	type otherGroup struct {
		why     string
		actions []string
	}
	var missing, columns []Skipped
	var waiting []waitingGroup
	waitingIdx := map[string]int{}
	var others []otherGroup
	otherIdx := map[string]int{}
	waitingTotal := 0

	for _, s := range skipped {
		name := "`" + impact.ShortTable(s.Action.Name) + "`"
		if s.Column != nil {
			columns = append(columns, s)
			continue
		}
		if s.Missing == "" {
			idx, ok := otherIdx[s.Why]
			if !ok {
				idx = len(others)
				otherIdx[s.Why] = idx
				others = append(others, otherGroup{why: s.Why})
			}
			if s.Action.New {
				name += " *(new)*"
			}
			others[idx].actions = append(others[idx].actions, name)
			continue
		}
		if s.New {
			waitingTotal++
			for _, t := range s.Waits {
				reads := impact.ShortTable(t)
				idx, ok := waitingIdx[reads]
				if !ok {
					idx = len(waiting)
					waitingIdx[reads] = idx
					waiting = append(waiting, waitingGroup{reads: reads})
				}
				if s.Action.Type == "assertion" {
					waiting[idx].assertions++
				} else {
					waiting[idx].actions = append(waiting[idx].actions, name)
				}
			}
			continue
		}
		missing = append(missing, s)
	}

	var lines []string
	if len(r.BlockingRoots) > 0 {
		lines = append(lines, fmt.Sprintf("**Blocked by %s (%d actions):**", plural(len(r.BlockingRoots), "missing table", "missing tables"), totalBlocked(r.BlockingRoots)), "")
		for _, br := range r.BlockingRoots {
			lines = append(lines, "- "+blockingRootMarkdown(br))
		}
		lines = append(lines, "")
	} else {
		if len(missing) > 0 {
			lines = append(lines, fmt.Sprintf("⚠️ **Reads a missing table (%d):**", len(missing)), "")
			for _, s := range missing {
				lines = append(lines, fmt.Sprintf("- `%s` reads `%s` *(%s)*", impact.ShortTable(s.Action.Name), impact.ShortTable(s.Missing), skippedMissingNote(s)))
			}
			lines = append(lines, "")
		}
		if len(waiting) > 0 {
			lines = append(lines, fmt.Sprintf("**Waits on a new table added on this branch (%d):**", waitingTotal), "")
			for _, g := range waiting {
				var deps []string
				deps = append(deps, g.actions...)
				if g.assertions > 0 {
					deps = append(deps, plural(g.assertions, "assertion", "assertions"))
				}
				lines = append(lines, fmt.Sprintf("- Waiting on `%s`: %s", g.reads, strings.Join(deps, " + ")))
			}
			lines = append(lines, "", "<sub>"+MissingHint+"</sub>", "")
		}
	}
	if len(columns) > 0 {
		lines = append(lines, fmt.Sprintf("**Waits on a new column added on this branch (%d):**", len(columns)), "")
		for _, s := range columns {
			lines = append(lines, fmt.Sprintf("- `%s` reads `%s` of `%s`", impact.ShortTable(s.Action.Name), cell(s.Column.Column), impact.ShortTable(s.Column.Table)))
		}
		lines = append(lines, "", "<sub>"+ColumnHint+"</sub>", "")
	}
	for _, g := range others {
		lines = append(lines, fmt.Sprintf("%s (%d):", g.why, len(g.actions)), "")
		if len(g.actions) == 1 {
			lines = append(lines, "- "+g.actions[0])
		} else {
			lines = append(lines, "- "+strings.Join(g.actions, ", "))
		}
		lines = append(lines, "")
	}
	return lines
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// ProdRiskText formats a prod-reader breakage warning in plain text.
func ProdRiskText(risk ProdReaderRisk) string {
	msg := fmt.Sprintf("prod's next run of %s will fail unless %s is built first", impact.ShortTable(risk.Action), impact.ShortTable(risk.Missing))
	if risk.NoSharedTag {
		msg += fmt.Sprintf(" (shares no tag: %s vs %s)", strings.Join(risk.ActionTags, ", "), strings.Join(risk.MissingTags, ", "))
	}
	return msg
}

func prodRiskMarkdown(risk ProdReaderRisk) string {
	msg := fmt.Sprintf("Prod's next run of `%s` will fail unless `%s` is built first", cell(impact.ShortTable(risk.Action)), cell(impact.ShortTable(risk.Missing)))
	if risk.NoSharedTag {
		msg += fmt.Sprintf(" *(shares no tag: `%s` vs `%s`)*", cell(strings.Join(risk.ActionTags, ", ")), cell(strings.Join(risk.MissingTags, ", ")))
	}
	return msg
}

// PrerequisiteText formats a missing external declaration warning in plain text.
func PrerequisiteText(p Prerequisite) string {
	var detail []string
	if p.From != "" {
		detail = append(detail, "retargeted from "+impact.ShortTable(p.From))
	}
	if p.FileName != "" {
		detail = append(detail, "declared in "+p.FileName)
	}
	head := impact.ShortTable(p.Table)
	if len(detail) > 0 {
		head += " (" + strings.Join(detail, ", ") + ")"
	}
	msg := "prerequisite: " + head + " is built outside Dataform and missing in prod — load it before running"
	if p.SizedFromDev {
		msg += " (sized using dev's copy)"
	}
	return msg
}

func prerequisiteMarkdown(p Prerequisite) string {
	var detail []string
	if p.From != "" {
		detail = append(detail, fmt.Sprintf("retargeted from `%s`", cell(impact.ShortTable(p.From))))
	}
	if p.FileName != "" {
		detail = append(detail, fmt.Sprintf("declared in `%s`", cell(p.FileName)))
	}
	head := fmt.Sprintf("`%s`", cell(impact.ShortTable(p.Table)))
	if len(detail) > 0 {
		head += " (" + strings.Join(detail, ", ") + ")"
	}
	msg := head + " is built outside Dataform and not in prod yet — load it before running"
	if p.SizedFromDev {
		msg += " *(sized using dev's copy)*"
	}
	return msg
}

func skippedMissingNote(s Skipped) string {
	switch s.Kind {
	case MissingPrereq:
		if s.FileName != "" {
			return "prerequisite declared in " + s.FileName + ": load before running"
		}
		return "prerequisite declared on this branch: load before running"
	case MissingNeverBuilt:
		return "never built in prod"
	case MissingNew:
		return "new on this branch"
	}
	return "not touched by this branch: check it"
}

func blockingRootLabel(br BlockingRoot) string {
	switch br.Kind {
	case MissingPrereq:
		if br.From != "" && br.FileName != "" {
			return fmt.Sprintf("prerequisite, retargeted from %s in %s — load before running", impact.ShortTable(br.From), br.FileName)
		}
		if br.FileName != "" {
			return fmt.Sprintf("prerequisite, declared in %s — load before running", br.FileName)
		}
		return "prerequisite — load before running"
	case MissingNeverBuilt:
		return "never built in prod"
	case MissingNew:
		return "new on this branch, not built yet"
	}
	return "not touched by this branch: check it"
}

func blockingRootMarkdown(br BlockingRoot) string {
	var parts []string
	if len(br.Direct) > 0 {
		var d []string
		for _, a := range br.Direct {
			d = append(d, "`"+cell(impact.ShortTable(a))+"`")
		}
		parts = append(parts, strings.Join(d, ", "))
	}
	for _, v := range br.Via {
		var acts []string
		for _, a := range v.Actions {
			acts = append(acts, "`"+cell(impact.ShortTable(a))+"`")
		}
		parts = append(parts, fmt.Sprintf("via `%s`: %s", cell(impact.ShortTable(v.Table)), strings.Join(acts, ", ")))
	}
	return fmt.Sprintf("`%s` *(%s)* blocks %s", cell(impact.ShortTable(br.Table)), cell(blockingRootLabel(br)), strings.Join(parts, " → "))
}

func totalBlocked(roots []BlockingRoot) int {
	seen := map[string]bool{}
	for _, br := range roots {
		for _, a := range br.Direct {
			seen[a] = true
		}
		for _, v := range br.Via {
			for _, a := range v.Actions {
				seen[a] = true
			}
		}
	}
	return len(seen)
}

// JSONVersion is the version of the JSON document: fields are added
// freely, and it changes when one is removed or changes meaning.
const JSONVersion = 1

type jsonEstimate struct {
	Bytes    int64   `json:"bytes"`
	Accuracy string  `json:"accuracy,omitempty"`
	USD      float64 `json:"usd"`
}

type jsonWarning struct {
	Kind        string `json:"kind"`
	Table       string `json:"table"`
	Column      string `json:"column,omitempty"`
	MergeTarget bool   `json:"mergeTarget,omitempty"`
	// Error is why the table's partitioning couldn't be read.
	Error string `json:"error,omitempty"`
}

type jsonAction struct {
	Name string `json:"name"`
	// DryRunAs is the table the dry runs read for it, when that isn't
	// Name: compiled with prodCompilerOptions, it is prod's.
	DryRunAs string `json:"dryRunAs,omitempty"`
	File     string `json:"file,omitempty"`
	Type     string `json:"type"`
	// Bytes, Accuracy and USD are null for an action that wasn't estimated;
	// Error says why.
	Bytes       *int64        `json:"bytes"`
	Accuracy    string        `json:"accuracy,omitempty"`
	USD         *float64      `json:"usd"`
	FullRefresh *jsonEstimate `json:"fullRefresh,omitempty"`
	// FirstBuild says bytes are of an incremental table's full build, as
	// its table isn't built yet.
	FirstBuild bool `json:"firstBuild,omitempty"`
	// Incremental is, with FirstBuild, what each run after the first
	// scans, sized on dev's copy of the table.
	Incremental *jsonEstimate `json:"incremental,omitempty"`
	// FromDev are tables the branch adds that were read from dev.
	FromDev []DevRead `json:"fromDev,omitempty"`
	// LeftOutDML is, when bytes were dry run without the DML in the
	// action's pre_operations, the write BigQuery refused to plan.
	LeftOutDML *Write `json:"leftOutDML,omitempty"`
	// LeftOutStatements is how many of its script's statements bytes leave
	// out, as BigQuery sizes none of them alone.
	LeftOutStatements int           `json:"leftOutStatements,omitempty"`
	New               bool          `json:"new"`
	RenamedFrom       string        `json:"renamedFrom,omitempty"`
	Base              *jsonEstimate `json:"base,omitempty"`
	DeltaBytes        *int64        `json:"deltaBytes"`
	DeltaUSD          *float64      `json:"deltaUsd"`
	Warnings          []jsonWarning `json:"warnings"`
	Error             string        `json:"error,omitempty"`
	// WaitsOn are, on an action not estimated as it reads tables the
	// branch adds that no run has built yet, every such table: Error
	// names only the first BigQuery didn't find.
	WaitsOn []string `json:"waitsOn,omitempty"`
	// WaitsOnColumn is, on an action not estimated as it reads a column
	// a changed action makes on this branch, that action and the column.
	WaitsOnColumn *AddedColumn `json:"waitsOnColumn,omitempty"`
}

type jsonGate struct {
	ThresholdBytes      int64 `json:"thresholdBytes,omitempty"`
	Exceeded            bool  `json:"exceeded"`
	Failed              bool  `json:"failed"`
	DeltaThresholdBytes int64 `json:"deltaThresholdBytes,omitempty"`
	DeltaExceeded       bool  `json:"deltaExceeded,omitempty"`
	FailOnUnfiltered    bool  `json:"failOnUnfiltered,omitempty"`
	UnfilteredExceeded  bool  `json:"unfilteredExceeded,omitempty"`
	FailOnUnestimated   bool  `json:"failOnUnestimated,omitempty"`
	UnestimatedExceeded bool  `json:"unestimatedExceeded,omitempty"`
}

type jsonReport struct {
	Version    int                `json:"version"`
	Comparison *impact.Comparison `json:"comparison,omitempty"`
	// NoChanges says why there are no actions on the default branch.
	NoChanges string `json:"noChanges,omitempty"`
	Compiled  string `json:"compiledWith,omitempty"`
	// DryRunIn is the project the dry runs ran in, with their location.
	DryRunIn string `json:"dryRunIn,omitempty"`
	// BilledIn is the billing project dry-run jobs were submitted to when it
	// differs from DryRunIn (e.g. read-only prod fallback).
	BilledIn string `json:"billedIn,omitempty"`
	// Unset is the setting that would pick prod's tables, when it isn't
	// set: the dry runs read what the defaults resolve to.
	Unset      string       `json:"unsetSetting,omitempty"`
	Actions    []jsonAction `json:"actions"`
	TotalBytes int64        `json:"totalBytes"`
	// TotalBound is "lower" or "upper" when the total is a bound.
	TotalBound string  `json:"totalBound,omitempty"`
	TotalUSD   float64 `json:"totalUsd"`
	// LaterBytes, LaterBound and LaterUSD are the total of each run after
	// the first (see Report.Later), when an incremental table's first build
	// is in the total.
	LaterBytes *int64   `json:"laterBytes,omitempty"`
	LaterBound string   `json:"laterBound,omitempty"`
	LaterUSD   *float64 `json:"laterUsd,omitempty"`
	// BaseTotalBytes is what the same actions scanned at the merge-base,
	// and DeltaTotalBytes how many more the branch scans: null when not
	// known (see Report.BaseTotal).
	BaseTotalBytes   *int64           `json:"baseTotalBytes"`
	DeltaTotalBytes  *int64           `json:"deltaTotalBytes"`
	DeltaTotalUSD    *float64         `json:"deltaTotalUsd"`
	USDPerTiB        float64          `json:"usdPerTib"`
	EstimatedActions int              `json:"estimatedActions"`
	ChangedActions   int              `json:"changedActions"`
	Unestimated      int              `json:"unestimated"`
	StandIns         bool             `json:"standIns,omitempty"`
	Prerequisites    []Prerequisite   `json:"prerequisites,omitempty"`
	ProdRisks        []ProdReaderRisk `json:"prodRisks,omitempty"`
	BlockingRoots    []BlockingRoot   `json:"blockingRoots,omitempty"`
	ProdUnbuiltNote  string           `json:"prodUnbuiltNote,omitempty"`
	Gate             *jsonGate        `json:"gate,omitempty"`
	BaseError        string           `json:"baseError,omitempty"`
	CheckedAt        time.Time        `json:"checkedAt"`
	// PastRuns is a Databricks report's past runs (Report.PastRuns), with
	// no actions or totals.
	PastRuns *PastRuns `json:"pastRuns,omitempty"`
}

// boundName is "lower" or "upper" for Total's bound, else "".
func boundName(bound string) string {
	switch bound {
	case "≥ ":
		return "lower"
	case "≤ ":
		return "upper"
	}
	return ""
}

// JSON is the report for scripts: a document of JSONVersion, with byte
// counts as integers.
func JSON(r *Report, o Options) ([]byte, error) {
	est := func(e *Estimate) *jsonEstimate {
		if e == nil {
			return nil
		}
		return &jsonEstimate{Bytes: e.Bytes, Accuracy: e.Accuracy, USD: o.USD(e.Bytes)}
	}
	total, bound := r.Total()
	out := jsonReport{Version: JSONVersion, Comparison: r.Comparison, NoChanges: r.NoChanges, Compiled: r.Compiled, DryRunIn: r.DryRunIn, BilledIn: r.BilledIn, Unset: r.Unset, Actions: []jsonAction{},
		TotalBytes: total, TotalBound: boundName(bound), TotalUSD: o.USD(total), USDPerTiB: o.price(),
		EstimatedActions: r.Estimated(), ChangedActions: len(r.Actions), Unestimated: r.Unestimated(),
		StandIns: r.StandIns, Prerequisites: r.Prerequisites, ProdRisks: r.ProdRisks, BlockingRoots: r.BlockingRoots, ProdUnbuiltNote: r.ProdUnbuiltNote,
		BaseError: r.BaseError, CheckedAt: r.CheckedAt, PastRuns: r.PastRuns}
	if later, bound, ok := r.Later(); ok {
		usd := o.USD(later)
		out.LaterBytes, out.LaterBound, out.LaterUSD = &later, boundName(bound), &usd
	}
	if base, ok := r.BaseTotal(); ok {
		delta := total - base
		deltaUSD := o.USD(delta)
		out.BaseTotalBytes, out.DeltaTotalBytes, out.DeltaTotalUSD = &base, &delta, &deltaUSD
	}
	if r.HasGate(o) {
		out.Gate = &jsonGate{
			ThresholdBytes:      o.Threshold,
			Exceeded:            r.Exceeds(o.Threshold),
			Failed:              r.GateTripped(o),
			DeltaThresholdBytes: o.DeltaThreshold,
			DeltaExceeded:       r.ExceedsDelta(o.DeltaThreshold),
			FailOnUnfiltered:    o.FailOnUnfiltered,
			UnfilteredExceeded:  r.UnfilteredTripped(o),
			FailOnUnestimated:   o.FailOnUnestimated,
			UnestimatedExceeded: r.UnestimatedTripped(o),
		}
	}
	waits := waitsByAction(r)
	for _, a := range r.Actions {
		ja := jsonAction{WaitsOn: waits[a.Name], WaitsOnColumn: a.AddedColumn, Name: a.Name, DryRunAs: a.DryRunAs, File: a.FileName, Type: a.Type, New: a.New, RenamedFrom: a.RenamedFrom, FullRefresh: est(a.Full), Base: est(a.Base),
			FirstBuild: a.FirstBuild, Incremental: est(a.Incremental), FromDev: a.FromDev, LeftOutDML: a.LeftOutDML, LeftOutStatements: a.LeftOutStatements, Warnings: []jsonWarning{}, Error: a.Reason}
		if a.Estimate != nil {
			usd := o.USD(a.Estimate.Bytes)
			ja.Bytes, ja.Accuracy, ja.USD = &a.Estimate.Bytes, a.Estimate.Accuracy, &usd
		}
		if d, ok := a.Delta(); ok {
			dUSD := o.USD(d)
			ja.DeltaBytes, ja.DeltaUSD = &d, &dUSD
		}
		for _, u := range a.Unfiltered {
			ja.Warnings = append(ja.Warnings, jsonWarning{Kind: "missing_partition_filter", Table: u.Table, Column: u.Column, MergeTarget: u.MergeTarget})
		}
		for _, u := range a.PartitionsUnread {
			ja.Warnings = append(ja.Warnings, jsonWarning{Kind: "partition_filter_not_checked", Table: u.Table, Error: u.Error})
		}
		out.Actions = append(out.Actions, ja)
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
