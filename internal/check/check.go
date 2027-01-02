// Package check is xf check (ADR 0040): column impact and query cost of a
// branch in one report, for a pull request. It says whether the report is
// worth a comment, writes the comment's body and the notes on the changed
// lines, and keeps the rules for editing a comment an earlier push left.
package check

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ashish10alex/xf/internal/ansi"
	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// JSONVersion is the version of the JSON document, as impact's and cost's.
const JSONVersion = 1

// DefaultQuietUnder is the growth in a run's bytes below which cost alone
// isn't worth a comment: 1 GiB. When no merge-base estimate exists (or on
// warehouses that report PastRuns instead of estimates), total bytes read
// are compared against this threshold.
const DefaultQuietUnder int64 = 1 << 30

// Report is what xf check found: each check's report, or why it couldn't
// be made.
type Report struct {
	// Project is the project's folder in the repository, "." at its root.
	Project string
	Impact  *impact.Report
	// ImpactError is why the column impact couldn't be checked.
	ImpactError string
	Cost        *cost.Report
	CostError   string
	// Preflight is what was probed before the compile (ADR 0041); when it
	// Stops, neither check was made.
	Preflight *Preflight
}

// Options are the gates and what decides a comment.
type Options struct {
	// FailOn is the --fail-on severity; Gate says it is set.
	FailOn impact.Severity
	Gate   bool
	// FailOnUnchecked fails when any changed model couldn't be compared
	// with its table in the warehouse.
	FailOnUnchecked bool
	// Cost holds --fail-over, --fail-over-delta, --fail-on-unfiltered,
	// --fail-on-unestimated and the price.
	Cost cost.Options
	// QuietUnder is the growth in bytes a run may have before cost alone
	// is worth a comment, and before it needs a look with Attention.
	QuietUnder int64
	// Attention lists, in Markdown, only the models and actions that need
	// a look (see impact.Ledger.Attention and cost.Action.NeedsAttention).
	Attention bool
}

// Exit codes.
const (
	OK      = 0 // the report was made, and no gate tripped
	Tripped = 1 // a gate tripped
	Failed  = 2 // neither check could be made
)

// Neither says neither check could be made.
func (r *Report) Neither() bool { return r.Impact == nil && r.Cost == nil }

// ImpactTripped says --fail-on found a change that severe, or
// --fail-on-unchecked found a model whose check failed (excluding permanent
// structural reasons like operations/scripts or tables not yet built).
func (r *Report) ImpactTripped(o Options) bool {
	if r.Impact == nil {
		return false
	}
	if o.Gate {
		if worst, found := impact.Worst(r.Impact); found && worst >= o.FailOn {
			return true
		}
	}
	return o.FailOnUnchecked && (len(impact.UncheckedFailures(r.Impact)) > 0 || len(impact.PartiallyChecked(r.Impact)) > 0)
}

// CostTripped says a cost gate tripped (--fail-over, --fail-over-delta,
// --fail-on-unfiltered or --fail-on-unestimated).
func (r *Report) CostTripped(o Options) bool {
	return r.Cost != nil && r.Cost.GateTripped(o.Cost)
}

// Code is the exit code.
func (r *Report) Code(o Options) int {
	switch {
	case r.Neither():
		return Failed
	case r.ImpactTripped(o) || r.CostTripped(o):
		return Tripped
	}
	return OK
}

// Worth says the report is worth a comment: a check that couldn't be made,
// a gate that tripped, a column change that something still reads (or
// whose readers couldn't be looked up), a model that couldn't be compared
// with its table, a partition filter missing or not checked, an action not
// estimated, a run that grows by QuietUnder or more (its total, when the merge-base
// wasn't estimated), or on Databricks/Snowflake a PastRuns report with a
// warning/truncation or last-run bytes read at or above QuietUnder.
func (r *Report) Worth(o Options) bool {
	if r.ImpactError != "" || r.CostError != "" || r.ImpactTripped(o) || r.CostTripped(o) {
		return true
	}
	if r.Impact != nil {
		if worst, found := impact.Worst(r.Impact); (found && worst > impact.SeverityLow) || len(r.Impact.Unchecked) > 0 || len(impact.PartiallyChecked(r.Impact)) > 0 {
			return true
		}
	}
	if c := r.Cost; c != nil {
		if p := c.PastRuns; p != nil {
			if p.Why != "" || p.Truncated || p.UnfilteredCount() > 0 || p.PartitionsUnreadCount() > 0 {
				return true
			}
			bytes, ran := p.ReadTotal()
			return ran > 0 && bytes >= max(o.QuietUnder, 1)
		}
		if c.Unestimated() > 0 {
			return true
		}
		for _, a := range c.Actions {
			if len(a.Unfiltered) > 0 || len(a.PartitionsUnread) > 0 {
				return true
			}
		}
		if c.Growth() >= max(o.QuietUnder, 1) {
			return true
		}
	}
	return false
}

// Verdict is the comment's first line: the worst column change, then what
// the branch adds to the cost of a run, and a warning when they compared
// with the default targets. On the default branch itself it says that there
// was nothing to check.
func Verdict(r *Report, o Options) string {
	if r.Preflight.Stops() {
		return "❌ Neither check was made: the preflight found what stops them"
	}
	if why := noChanges(r); why != "" {
		return "ℹ️ " + why
	}
	v := impactVerdict(r) + " · " + costVerdict(r, o)
	if key := unset(r); key != "" && !strings.Contains(v, noBranchChanges) {
		v += " · ⚠️ compared with the default targets, which may be dev tables (`" + key + "` isn't set)"
	}
	return v
}

// noBranchChanges is one check's half of the verdict on the default branch,
// when the other couldn't be made.
const noBranchChanges = "ℹ️ no branch changes to check"

// noChanges is why there was nothing for either check to look at, which
// isn't a pass: the default branch itself is checked out.
func noChanges(r *Report) string {
	if r.Impact == nil || r.Cost == nil || r.Cost.NoChanges == "" {
		return ""
	}
	return r.Impact.NoChanges
}

// unset is the setting that would pick prod's tables when a check
// compared with the default targets instead.
func unset(r *Report) string {
	if r.Impact != nil && r.Impact.Unset != "" {
		return r.Impact.Unset
	}
	if r.Cost != nil {
		return r.Cost.Unset
	}
	return ""
}

// dryRunsLine says where each check dry ran: "Column impact dry ran the
// branch in `acme-dev` · query cost in `acme-prod (EU)`".
func dryRunsLine(r *Report) string {
	impactIn, costIn := "", ""
	if r.Impact != nil {
		impactIn = r.Impact.DryRunIn
	}
	if r.Cost != nil {
		costIn = r.Cost.DryRunIn
	}
	if r.Preflight != nil {
		impactIn = cmp.Or(impactIn, r.Preflight.ImpactIn)
		costIn = cmp.Or(costIn, r.Preflight.CostIn)
	}
	var parts []string
	switch {
	case r.Impact != nil && r.Impact.Warehouse != nil: // Databricks, ADR 0042
		parts = append(parts, "Column impact "+r.Impact.Warehouse.Line())
	case impactIn != "" && r.Impact != nil:
		parts = append(parts, "Column impact dry ran the branch in `"+impactIn+"`")
	}
	if costIn != "" && r.Cost != nil {
		what := "query cost in `" + costIn + "`"
		if len(parts) == 0 {
			what = "Query cost dry ran in `" + costIn + "`"
		}
		parts = append(parts, what)
	}
	return strings.Join(parts, " · ")
}

func impactVerdict(r *Report) string {
	if r.Impact == nil {
		return "❔ Column impact couldn't be checked"
	}
	var dropped, breaksRun, deleted, retyped, unknown int
	var outsideDropped, outsideDeleted int // read only by external consumers, so a warning
	for _, t := range r.Impact.AtRisk {
		if t.Deleted {
			switch impact.TableSeverity(t) {
			case impact.SeverityCritical:
				deleted++
			case impact.SeverityWarning:
				outsideDeleted++
			case impact.SeverityUnknown:
				unknown++
			}
		}
		for _, c := range t.Columns {
			switch impact.ImpactSeverity(c.Change, c.Readers, c.ReadersError) {
			case impact.SeverityCritical:
				if c.Change.BreaksRun != "" && impact.OpenReaders(c.Readers) == 0 {
					breaksRun++
				} else {
					dropped++
				}
			case impact.SeverityWarning:
				if c.Change.Kind == impact.Dropped {
					outsideDropped++
				} else {
					retyped++
				}
			case impact.SeverityUnknown:
				unknown++
			}
		}
	}
	breakVerb := "break"
	if breaksRun == 1 {
		breakVerb = "breaks"
	}
	switch {
	case dropped > 0 && deleted > 0 && breaksRun > 0:
		return fmt.Sprintf("🚨 %s and %s still read, and %s %s the incremental run", count(dropped, "dropped column"), count(deleted, "deleted table"), count(breaksRun, "dropped column"), breakVerb)
	case dropped > 0 && breaksRun > 0:
		return fmt.Sprintf("🚨 %s (%d still read, %d %s the incremental run)", count(dropped+breaksRun, "dropped column"), dropped, breaksRun, breakVerb)
	case deleted > 0 && breaksRun > 0:
		return fmt.Sprintf("🚨 %s %s the incremental run, and %s still read", count(breaksRun, "dropped column"), breakVerb, count(deleted, "deleted table"))
	case breaksRun > 0:
		return fmt.Sprintf("🚨 %s %s the incremental run", count(breaksRun, "dropped column"), breakVerb)
	case dropped > 0 && deleted > 0:
		return fmt.Sprintf("🚨 %s and %s still read", count(dropped, "dropped column"), count(deleted, "deleted table"))
	case dropped > 0:
		return "🚨 " + count(dropped, "dropped column") + " still read"
	case deleted > 0:
		return "🚨 " + count(deleted, "deleted table") + " still read"
	case retyped > 0 || outsideDropped > 0 || outsideDeleted > 0:
		var parts []string
		if outsideDropped > 0 {
			parts = append(parts, count(outsideDropped, "dropped column"))
		}
		if outsideDeleted > 0 {
			parts = append(parts, count(outsideDeleted, "deleted table"))
		}
		if len(parts) > 0 {
			parts = []string{strings.Join(parts, " and ") + " still queried by external consumers"}
		}
		if retyped > 0 {
			parts = append(parts, count(retyped, "retyped column")+" still read")
		}
		return "⚠️ " + strings.Join(parts, ", ")
	case unknown > 0 && len(r.Impact.Unchecked) > 0:
		return fmt.Sprintf("❔ the readers of %s couldn't be looked up, and %s not checked", count(unknown, "change"), count(len(r.Impact.Unchecked), "model"))
	case unknown > 0:
		return "❔ the readers of " + count(unknown, "change") + " couldn't be looked up"
	case len(r.Impact.Unchecked) > 0:
		return "❔ " + count(len(r.Impact.Unchecked), "model") + " not checked"
	case r.Impact.NoChanges != "":
		return noBranchChanges
	case len(impact.PartiallyChecked(r.Impact)) > 0:
		return "❔ types of " + count(len(impact.PartiallyChecked(r.Impact)), "model") + " couldn't be checked"
	}
	return "✅ no columns at risk"
}

func costVerdict(r *Report, o Options) string {
	c := r.Cost
	if c == nil {
		return "❔ query cost couldn't be checked"
	}
	if c.NoChanges != "" && len(c.Actions) == 0 {
		return noBranchChanges
	}
	if p := c.PastRuns; p != nil { // Databricks/Snowflake: no estimate, the last runs (ADR 0042, ADR 0044)
		bytes, ran := p.ReadTotal()
		var text string
		if ran == 0 {
			text = "ℹ️ no past run of the changed models to show"
		} else {
			text = fmt.Sprintf("ℹ️ their last runs read %s (%d of %d models)", warehouse.FormatBytes(bytes), ran, len(p.Runs))
		}
		if n := p.UnfilteredCount(); n > 0 {
			mark := "⚠️ "
			if o.Cost.FailOnUnfiltered {
				mark = "❌ "
			}
			text += " · " + mark + count(n, "query") + " without a partition/cluster filter"
		}
		return text + unreadVerdict(c, o)
	}
	if len(c.Actions) == 0 {
		return "nothing to dry run"
	}
	total, bound := c.Total()
	totalText := bound + warehouse.FormatBytes(total)
	text := ""
	if base, ok := c.BaseTotal(); ok {
		d := total - base
		switch {
		case d == 0:
			text = "no change per run · " + totalText + " total"
		case d < 0:
			text = fmt.Sprintf("-%s per run (≈ %s) · %s total", warehouse.FormatBytes(-d), cost.SignedUSD(o.Cost.USD(d)), totalText)
		default:
			text = fmt.Sprintf("+%s per run (≈ %s) · %s total", warehouse.FormatBytes(d), cost.SignedUSD(o.Cost.USD(d)), totalText)
		}
	} else {
		text = fmt.Sprintf("%s per run (≈ %s%s)", totalText, bound, cost.FormatUSD(o.Cost.USD(total)))
	}
	unfiltered := c.UnfilteredCount()
	if unfiltered > 0 {
		mark := "⚠️ "
		if o.Cost.FailOnUnfiltered {
			mark = "❌ "
		}
		text += " · " + mark + count(unfiltered, "query") + " without a partition filter"
	}
	text += unreadVerdict(c, o)
	if c.Exceeds(o.Cost.Threshold) {
		text += " · ❌ over the " + warehouse.FormatBytes(o.Cost.Threshold) + " limit"
	}
	if c.ExceedsDelta(o.Cost.DeltaThreshold) {
		if c.BaseError != "" || c.BasePending {
			text += " · ❌ no merge-base: total over the " + warehouse.FormatBytes(o.Cost.DeltaThreshold) + " delta limit"
		} else {
			text += " · ❌ growth over the " + warehouse.FormatBytes(o.Cost.DeltaThreshold) + " limit"
		}
	}
	if o.Cost.FailOnUnestimated && c.Unestimated() > 0 {
		text += " · ❌ " + count(c.Unestimated(), "action") + " not estimated"
	}
	if n := c.PartlyEstimatedCount(); o.Cost.FailOnUnestimated && n > 0 {
		text += " · ❌ " + count(n, "action") + " only partly estimated"
	}
	return text
}

// unreadVerdict is " · ⚠️ 1 query not checked for a partition filter", ""
// when every query was.
func unreadVerdict(c *cost.Report, o Options) string {
	n := c.PartitionsUnreadCount()
	if n == 0 {
		return ""
	}
	mark := "⚠️ "
	if o.Cost.FailOnUnfiltered {
		mark = "❌ "
	}
	return " · " + mark + count(n, "query") + " not checked for a partition filter"
}

// count is "1 change" or "2 changes" ("1 query", "2 queries").
func count(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	if strings.HasSuffix(word, "y") {
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(word, "y"))
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Title is the report's heading: "xf check", with the project's folder
// when it isn't the repository's root.
func Title(project string) string {
	if project == "" || project == "." {
		return "xf check"
	}
	return "xf check · `" + project + "`"
}

// Markdown is the report: its title and verdict, then each check's report
// folded.
func Markdown(r *Report, o Options) string {
	lines := []string{"### " + Title(r.Project), "", "**" + Verdict(r, o) + "**", ""}
	if r.Preflight.Stops() {
		return strings.Join(append(lines, r.Preflight.Markdown(), ""), "\n")
	}
	if line := dryRunsLine(r); line != "" {
		lines = append(lines, line, "")
	}
	im, co := impact.Markdown, o.Cost
	if o.Attention {
		im, co.Attention, co.GrowthOver = impact.AttentionMarkdown, true, o.QuietUnder
	}
	if r.Impact != nil {
		lines = append(lines, "<details><summary>Column impact</summary>", "", demote(im(r.Impact)), "", "</details>", "")
	} else {
		lines = append(lines, "❔ Column impact couldn't be checked: "+oneLine(r.ImpactError), "")
	}
	if r.Cost != nil {
		lines = append(lines, "<details><summary>Query cost</summary>", "", demote(strings.TrimRight(cost.Markdown(r.Cost, co), "\n")), "", "</details>", "")
	} else {
		lines = append(lines, "❔ Query cost couldn't be checked: "+oneLine(r.CostError), "")
	}
	return strings.Join(lines, "\n")
}

// Text is the report for a terminal: xf impact's text and xf cost's, laid
// out as text says, or why one couldn't be made.
func Text(r *Report, o Options, text impact.TextOptions) string {
	text.Attention = o.Attention
	co := o.Cost
	co.Color, co.Width, co.Attention, co.GrowthOver = text.Color, text.Width, o.Attention, o.QuietUnder
	failed := func(title, err string) string {
		if text.Color {
			title = "\x1b[1m" + title + "\x1b[0m"
		}
		err = "Couldn't be checked: " + strings.TrimSpace(err)
		if text.Color {
			err = "\x1b[1;33m" + err + "\x1b[0m"
		}
		return title + "\n" + ansi.Wrap(err, min(text.Width, ansi.ProseWidth), 0, "") + "\n"
	}
	im, c := failed("Column impact", r.ImpactError), failed("Query cost", r.CostError)
	if r.Impact != nil {
		im = impact.FormatText(r.Impact, text)
	}
	if r.Cost != nil {
		c = cost.Text(r.Cost, co)
	}
	return im + "\n\n" + c
}

// demote turns a report's ### title into ####, under the check's own.
func demote(md string) string {
	if strings.HasPrefix(md, "### ") {
		return "#" + md
	}
	return md
}

// oneLine is err's first line, for a sentence.
func oneLine(err string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(err), "\n")
	return first
}

// JSON is the report for scripts: impact's and cost's own documents under
// impact and cost, null with an error beside it when one couldn't be made.
func JSON(r *Report, o Options) ([]byte, error) {
	out := struct {
		Version     int             `json:"version"`
		Project     string          `json:"project"`
		Verdict     string          `json:"verdict"`
		Worth       bool            `json:"worthAComment"`
		Impact      json.RawMessage `json:"impact"`
		ImpactError string          `json:"impactError,omitempty"`
		Cost        json.RawMessage `json:"cost"`
		CostError   string          `json:"costError,omitempty"`
		Preflight   *Preflight      `json:"preflight,omitempty"`
	}{Preflight: r.Preflight, Version: JSONVersion, Project: r.Project, Verdict: Verdict(r, o), Worth: r.Worth(o),
		Impact: json.RawMessage("null"), ImpactError: r.ImpactError, Cost: json.RawMessage("null"), CostError: r.CostError}
	if r.Impact != nil {
		data, err := impact.JSON(r.Impact)
		if err != nil {
			return nil, err
		}
		out.Impact = data
	}
	if r.Cost != nil {
		data, err := cost.JSON(r.Cost, o.Cost)
		if err != nil {
			return nil, err
		}
		out.Cost = data
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
