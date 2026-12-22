package cost

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/ansi"
	"github.com/ashish10alex/xf/internal/impact"
)

// notEstimatedText is Text's list of the actions in others, which have no
// estimate, in sections by why: the tables no run has built that block
// them, each drawn as a tree of what it blocks; the columns the branch
// adds that they wait on; the access they lack; and any other reason. A
// section names the dataset most of its tables are in once, over them.
func notEstimatedText(r *Report, others []Action, o Options) string {
	var b strings.Builder
	b.WriteString("\n" + o.paint("Not estimated, so not in the total: "+plural(len(others), "action", "actions"), ansiBold) + "\n")
	in := map[string]bool{}
	for _, a := range others {
		in[a.Name] = true
	}
	var newWaits, columns, denied, rest []Skipped
	for _, s := range SkippedActions(r) {
		switch {
		case !in[s.Action.Name]:
		case s.Column != nil:
			columns = append(columns, s)
		case s.Missing != "" && len(r.BlockingRoots) > 0:
			// A root below says what blocks it.
		case len(s.Waits) > 0:
			newWaits = append(newWaits, s)
		case accessOf(s.Action.Reason) != nil:
			denied = append(denied, s)
		default:
			rest = append(rest, s)
		}
	}
	sections := 0
	section := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		sections++
		if title != "" {
			b.WriteString("\n" + o.paint(o.prose(title, "  "), ansiBold) + "\n")
		}
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	for _, kind := range []MissingKind{MissingNew, MissingNeverBuilt, MissingPrereq, MissingUntouched} {
		var roots []BlockingRoot
		for _, br := range r.BlockingRoots {
			if br.Kind == kind {
				roots = append(roots, br)
			}
		}
		if len(roots) > 0 {
			section(blockedTitle(kind, roots), blockedTree(roots, o))
		}
	}
	if len(newWaits) > 0 {
		names := []string{}
		for _, s := range newWaits {
			names = append(names, s.Action.Name)
			names = append(names, s.Waits...)
		}
		ds := mainDataset(names)
		var rows [][]string
		for _, s := range newWaits {
			var w []string
			for _, t := range s.Waits {
				w = append(w, shortIn(t, ds))
			}
			rows = append(rows, []string{shortIn(s.Action.Name, ds), strings.Join(w, ", ")})
		}
		section("Waits on a table this branch adds, which no run has built yet ("+fmt.Sprint(len(newWaits))+"):",
			grid(o, []string{ds, "waits on"}, rows))
	}
	if len(columns) > 0 {
		var names []string
		for _, s := range columns {
			names = append(names, s.Action.Name, s.Column.Table)
		}
		ds := mainDataset(names)
		var rows [][]string
		for _, s := range columns {
			rows = append(rows, []string{shortIn(s.Action.Name, ds), s.Column.Column, shortIn(s.Column.Table, ds)})
		}
		section("Waits on a column this branch adds, which no run has built yet ("+fmt.Sprint(len(columns))+"):",
			grid(o, []string{ds, "column", "of"}, rows))
	}
	if len(denied) > 0 {
		var names []string
		for _, s := range denied {
			names = append(names, s.Action.Name)
		}
		ds := mainDataset(names)
		var rows [][]string
		for _, s := range denied {
			a := accessOf(s.Action.Reason)
			rows = append(rows, []string{shortIn(s.Action.Name, ds), a.role, a.on})
		}
		section("No access to what the dry run reads ("+fmt.Sprint(len(denied))+"):",
			grid(o, []string{ds, "needs", "on"}, rows))
	}
	if len(rest) > 0 {
		title := "Other reasons (" + fmt.Sprint(len(rest)) + "):"
		if sections == 0 {
			title = ""
		}
		var names []string
		for _, s := range rest {
			names = append(names, s.Action.Name)
		}
		ds := mainDataset(names)
		var rows [][]string
		for _, s := range rest {
			rows = append(rows, []string{shortIn(s.Action.Name, ds), s.Action.WhyNot()})
		}
		section(title, grid(o, []string{ds, ""}, rows))
	}
	return b.String()
}

// blockedTitle heads the roots of one kind: what they are, and how many
// actions they block between them.
func blockedTitle(kind MissingKind, roots []BlockingRoot) string {
	n := len(roots)
	what := map[MissingKind]string{
		MissingNew:        plural(n, "table", "tables") + " this branch adds, which no run has built yet",
		MissingNeverBuilt: plural(n, "table", "tables") + " never built in prod",
		MissingPrereq:     plural(n, "prerequisite", "prerequisites") + " built outside Dataform; load " + map[bool]string{true: "it", false: "them"}[n == 1] + " before running",
	}[kind]
	if what == "" {
		what = plural(n, "table", "tables") + " missing from BigQuery that this branch doesn't touch; check " + map[bool]string{true: "it", false: "them"}[n == 1]
	}
	return fmt.Sprintf("Blocked by %s (%s):", what, plural(totalBlocked(roots), "action", "actions"))
}

// blockedTree draws each root and the actions it blocks: those that read
// it, under it, and under each of those the actions that read that one.
// An action shows once, under the first table that blocks it.
func blockedTree(roots []BlockingRoot, o Options) []string {
	var names []string
	for _, br := range roots {
		names = append(names, br.Table)
		names = append(names, br.Direct...)
		for _, v := range br.Via {
			names = append(names, v.Table)
			names = append(names, v.Actions...)
		}
	}
	ds := mainDataset(names)
	var lines []string
	if ds != "" {
		lines = append(lines, "  "+o.paint(ds, ansiDim))
	}
	for _, br := range roots {
		head := o.paint("?", ansiYellow) + " " + shortIn(br.Table, ds) + "  " + o.paint("blocks "+plural(br.BlockedCount(), "action", "actions"), ansiDim)
		if d := rootDetail(br); d != "" {
			head += o.paint(" · "+d, ansiDim)
		}
		lines = append(lines, head)
		via := map[string][]string{}
		for _, v := range br.Via {
			via[strings.ToLower(v.Table)] = v.Actions
		}
		seen := map[string]bool{strings.ToLower(br.Table): true}
		var walk func(children []string, indent string)
		walk = func(children []string, indent string) {
			var fresh []string
			for _, c := range children {
				if !seen[strings.ToLower(c)] {
					seen[strings.ToLower(c)] = true
					fresh = append(fresh, c)
				}
			}
			for i, c := range fresh {
				branch, next := "├─ ", "│  "
				if i == len(fresh)-1 {
					branch, next = "└─ ", "   "
				}
				lines = append(lines, indent+o.paint(branch, ansiDim)+shortIn(c, ds))
				walk(via[strings.ToLower(c)], indent+o.paint(next, ansiDim))
			}
		}
		walk(br.Direct, "  ")
		// A table the dry runs waited on that no listed action reads.
		for _, v := range br.Via {
			if !seen[strings.ToLower(v.Table)] {
				seen[strings.ToLower(v.Table)] = true
				lines = append(lines, "  "+o.paint("via ", ansiDim)+shortIn(v.Table, ds))
				walk(v.Actions, "    ")
			}
		}
	}
	return lines
}

// rootDetail is where a prerequisite root is declared, "" for another.
func rootDetail(br BlockingRoot) string {
	if br.Kind != MissingPrereq {
		return ""
	}
	switch {
	case br.From != "" && br.FileName != "":
		return fmt.Sprintf("retargeted from %s in %s", impact.ShortTable(br.From), br.FileName)
	case br.FileName != "":
		return "declared in " + br.FileName
	}
	return ""
}

// grid lays rows out in columns two spaces apart, each row after a "?"
// and the header, dim, over them; it leaves out the header when every
// cell of it is "".
func grid(o Options, header []string, rows [][]string) []string {
	widths := make([]int, len(header))
	for _, row := range append([][]string{header}, rows...) {
		for i, c := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(c))
		}
	}
	// The last column, a reason, is wrapped under itself.
	hang := 2
	for _, w := range widths[:len(widths)-1] {
		hang += w + 2
	}
	if o.Width-hang < 30 {
		hang = 4
	}
	line := func(row []string, styles ...[]string) string {
		var cells []string
		for i, c := range row {
			if i < len(row)-1 {
				c = pad(c, widths[i])
			}
			if i < len(styles) {
				c = o.paint(c, styles[i]...)
			}
			cells = append(cells, c)
		}
		return strings.TrimRight(strings.Join(cells, "  "), " ")
	}
	var out []string
	if strings.Join(header, "") != "" {
		out = append(out, "  "+o.paint(line(header), ansiDim))
	}
	for _, row := range rows {
		styles := [][]string{nil}
		for range row[1:] {
			styles = append(styles, []string{ansiDim})
		}
		out = append(out, o.paint("?", ansiYellow)+" "+ansi.Wrap(line(row, styles...), o.Width, 2, strings.Repeat(" ", hang)))
	}
	return out
}

// mainDataset is "dataset." for the dataset most of tables are in, when
// at least two are and it holds half of them or more; "" otherwise.
func mainDataset(tables []string) string {
	count := map[string]int{}
	seen := map[string]bool{}
	n := 0
	for _, t := range tables {
		if seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		n++
		if ds, _, ok := strings.Cut(impact.ShortTable(t), "."); ok {
			count[ds]++
		}
	}
	best := ""
	for ds, c := range count {
		if c > count[best] || c == count[best] && ds < best {
			best = ds
		}
	}
	if best == "" || count[best] < 2 || 2*count[best] < n {
		return ""
	}
	return best + "."
}

// shortIn is table's short name without dataset, when it's in dataset.
func shortIn(table, dataset string) string {
	s := impact.ShortTable(table)
	if dataset != "" && strings.HasPrefix(s, dataset) && strings.Count(s, ".") == 1 {
		return strings.TrimPrefix(s, dataset)
	}
	return s
}

// access is the role a dry run lacks, and on what.
type access struct{ role, on string }

// needsRE is the role hint the BigQuery client adds to an access-denied
// message: "(needs roles/bigquery.dataViewer on the dataset acme.raw)".
var needsRE = regexp.MustCompile(`\(needs (\S+) on (?:the dataset )?([^)]+)\)\s*$`)

// accessOf is the access reason lacks, nil when it says none.
func accessOf(reason string) *access {
	m := needsRE.FindStringSubmatch(firstLine(reason))
	if m == nil {
		return nil
	}
	return &access{role: m[1], on: m[2]}
}
