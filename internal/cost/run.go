package cost

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// ErrRefused is Run's error when BigQuery refused every dry run whatever the
// SQL, for the credentials or a missing permission.
var ErrRefused = errors.New("BigQuery refused every dry run")

// dryRunBatch is how many dry runs start at once, as impact's does.
const dryRunBatch = 24

// Deps are what Run needs from the outside world.
type Deps struct {
	// DryRun plans sql without running it.
	DryRun func(ctx context.Context, project, location, sql string) (*warehouse.Check, error)
	// Partition is how a table is partitioned: nil (and no error) when it
	// isn't, or there is no such table. An error leaves reads of it
	// unchecked (Action.PartitionsUnread). A nil Partition looks for no
	// unfiltered reads.
	Partition func(ctx context.Context, t warehouse.TableRef) (*warehouse.Partition, error)
	// Base compiles the merge-base as the head was compiled, so its
	// actions have the head's IDs; nil estimates no merge-base. It is
	// called once, while the head is dry run.
	Base func(ctx context.Context) (*project.Graph, error)
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// InDev says whether a table the branch adds is built in dev: dev is
	// its table there, built at builtAt (zero when not known). id is its
	// ID in the compile the Changed Actions were worked out from. A dry run
	// that doesn't find the table where it looks then reads dev's copy;
	// nil reads nothing from dev.
	InDev func(ctx context.Context, id project.ActionID) (dev project.Target, builtAt time.Time, ok bool)
	// DisablePreOps leaves Dataform pre_operations out of dry-run scripts.
	DisablePreOps bool
}

// Head is the compile whose SQL is dry run.
type Head struct {
	Graph *project.Graph
	// ID is the ID in Graph of an action of the compile the Changed
	// Actions were worked out from, which differs when Graph was compiled
	// with other options; nil when they are the same compile.
	ID func(project.ActionID) project.ActionID
	// Compiled is Report.Compiled.
	Compiled string
}

// inBatches runs run for every item with up to size workers running at once,
// starting each next item as soon as a worker finishes instead of waiting for
// a lockstep batch. Stops starting new items once ctx is done.
func inBatches[T any](ctx context.Context, items []T, size int, run func(T)) {
	if len(items) == 0 {
		return
	}
	workers := min(max(size, 1), len(items))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(items) {
					return
				}
				run(items[i])
			}
		})
	}
	wg.Wait()
}

func errorText(err error) string {
	var api *warehouse.APIError
	if errors.As(err, &api) {
		return api.Message
	}
	return err.Error()
}

// estimateOf is a dry run's estimate, or why it has none: BigQuery reports
// 0 bytes when it cannot tell, and gives no figure for most scripts.
func estimateOf(d *warehouse.Check) (*Estimate, string) {
	switch {
	case d.StatementType == "SCRIPT" && d.Accuracy != warehouse.AccuracyPrecise && d.Accuracy != warehouse.AccuracyUpperBound:
		return nil, "BigQuery gives no estimate for a script"
	case d.Accuracy == warehouse.AccuracyUnknown && d.Bytes == 0:
		return nil, "BigQuery gave no estimate"
	}
	return &Estimate{Bytes: d.Bytes, Accuracy: d.Accuracy}, ""
}

// counted is the query of a whose bytes count, an incremental table's
// incremental run, and the query of its full rebuild when that is another.
// A property graph has none: creating one scans and bills nothing.
func counted(a *project.Action, opts project.DryRunOptions) (run, full *project.DryRunQuery) {
	if a.Kind == project.KindPropertyGraph {
		return nil, nil
	}
	queries := a.DryRunQueriesWith(opts)
	switch len(queries) {
	case 0:
		return nil, nil
	case 1:
		return &queries[0], nil
	}
	return &queries[len(queries)-1], &queries[0]
}

// partitions looks tables' partitioning up once each.
type partitions struct {
	lookup func(ctx context.Context, t warehouse.TableRef) (*warehouse.Partition, error)

	mu   sync.Mutex
	seen map[warehouse.TableRef]*partitionLookup
}

type partitionLookup struct {
	once sync.Once
	p    *warehouse.Partition
	err  error
}

func (ps *partitions) of(ctx context.Context, t warehouse.TableRef) (*warehouse.Partition, error) {
	ps.mu.Lock()
	l := ps.seen[t]
	if l == nil {
		l = &partitionLookup{}
		ps.seen[t] = l
	}
	ps.mu.Unlock()
	l.once.Do(func() { l.p, l.err = ps.lookup(ctx, t) })
	return l.p, l.err
}

// unfiltered are the partitioned tables sql reads without filtering on their
// partition column, plus any partitioned MERGE target whose ON / WHEN ... AND
// clauses omit its partition column. A table read through a view isn't named in
// sql, and isn't judged: the view may filter it. unread are the tables it
// couldn't tell for, as their partitioning couldn't be read.
func (ps *partitions) unfiltered(ctx context.Context, sql string, tables []warehouse.TableRef) (out []Unfiltered, unread []PartitionUnread) {
	if ps == nil {
		return nil, nil
	}
	partitionOf := func(t warehouse.TableRef) *warehouse.Partition {
		p, err := ps.of(ctx, t)
		name := t.Project + "." + t.Dataset + "." + t.Table
		if err != nil && !slices.ContainsFunc(unread, func(u PartitionUnread) bool { return strings.EqualFold(u.Table, name) }) {
			unread = append(unread, PartitionUnread{Table: name, Error: errorText(err)})
		}
		return p
	}
	code := strings.ToLower(project.StripSQL(sql, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true}))
	merges := findMergeTargets(code)
	seen := map[string]bool{}
	seenRef := map[warehouse.TableRef]bool{}
	for _, t := range tables {
		seenRef[t] = true
		fullName := t.Project + "." + t.Dataset + "." + t.Table
		if matched := matchMergeTargets(merges, t); len(matched) > 0 {
			p := partitionOf(t)
			if p != nil {
				col := p.Column
				if col == "" {
					col = "_PARTITIONTIME"
				}
				for _, m := range matched {
					var filtered bool
					if p.Column == "" {
						filtered = names(m.filterClauses, "_PARTITIONTIME") || names(m.filterClauses, "_PARTITIONDATE")
					} else {
						filtered = names(m.filterClauses, p.Column)
					}
					if !filtered {
						out = append(out, Unfiltered{Table: fullName, Column: col, MergeTarget: true})
						seen[strings.ToLower(fullName)] = true
						break
					}
				}
			}
			// If the table is also read in a USING/FROM subquery (e.g. self-MERGE),
			// fall through when it wasn't already flagged as a MERGE target.
			if seen[strings.ToLower(fullName)] || !readOutsideMergeTarget(code, matched, t) {
				continue
			}
		}
		if !names(code, t.Table) {
			continue
		}
		p := partitionOf(t)
		if p == nil {
			continue
		}
		column, filtered := p.Column, mentionsInFilterClause(code, p.Column)
		if column == "" {
			column = "_PARTITIONTIME"
			filtered = mentionsInFilterClause(code, "_PARTITIONTIME") || mentionsInFilterClause(code, "_PARTITIONDATE")
		}
		if !filtered && !seen[strings.ToLower(fullName)] {
			seen[strings.ToLower(fullName)] = true
			out = append(out, Unfiltered{Table: fullName, Column: column})
		}
	}
	// If BigQuery omitted a 3-part MERGE target from referencedTables, check it
	// directly so MERGE target warnings still fire.
	for _, m := range merges {
		parts := strings.Split(m.target, ".")
		if len(parts) != 3 {
			continue
		}
		ref := warehouse.TableRef{Project: parts[0], Dataset: parts[1], Table: parts[2]}
		if seenRef[ref] || seen[m.target] {
			continue
		}
		// Match case-insensitively against seenRef too.
		already := false
		for sr := range seenRef {
			if strings.EqualFold(sr.Project+"."+sr.Dataset+"."+sr.Table, m.target) {
				already = true
				break
			}
		}
		if already {
			continue
		}
		p := partitionOf(ref)
		if p == nil {
			continue
		}
		col := p.Column
		var filtered bool
		if col == "" {
			col = "_PARTITIONTIME"
			filtered = names(m.filterClauses, "_PARTITIONTIME") || names(m.filterClauses, "_PARTITIONDATE")
		} else {
			filtered = names(m.filterClauses, col)
		}
		if !filtered {
			seen[m.target] = true
			out = append(out, Unfiltered{Table: m.target, Column: col, MergeTarget: true})
		}
	}
	return out, unread
}

type mergeTarget struct {
	target        string // lowercased, backticks stripped (e.g. proj.ds.tbl or ds.tbl)
	targetStart   int    // byte offset in code where target begins
	targetEnd     int    // byte offset in code where target ends
	filterClauses string // lowercased SQL from top-level ON and WHEN ... AND clauses
}

// findMergeTargets extracts every MERGE [INTO] <target> ... USING ... ON <cond>
// (plus any top-level WHEN ... AND <cond> predicates before THEN, which BigQuery
// also uses for target partition pruning, including dbt's insert_overwrite).
func findMergeTargets(code string) []mergeTarget {
	toks := scanSQLTokens(code)
	var out []mergeTarget
	for i := 0; i < len(toks); i++ {
		if toks[i].text != "merge" || toks[i].depth != 0 {
			continue
		}
		j := i + 1
		if j < len(toks) && toks[j].text == "into" {
			j++
		}
		if j >= len(toks) {
			break
		}
		targetStart := toks[j].start
		target, next := readTableRef(toks, j)
		if target == "" {
			continue
		}
		targetEnd := toks[next-1].end
		seenUsing := false
		inOn := false
		onStart := -1
		inWhen := false
		whenAndStart := -1
		var filters strings.Builder
		for k := next; k < len(toks); k++ {
			if toks[k].depth != 0 {
				continue
			}
			if toks[k].text == ";" {
				if inOn && onStart >= 0 {
					filters.WriteString(" ")
					filters.WriteString(code[onStart:toks[k].start])
				}
				if whenAndStart >= 0 {
					filters.WriteString(" ")
					filters.WriteString(code[whenAndStart:toks[k].start])
				}
				i = k
				break
			}
			if !seenUsing {
				if toks[k].text == "using" {
					seenUsing = true
				}
				continue
			}
			if !inOn && onStart < 0 {
				if toks[k].text == "on" {
					inOn = true
					onStart = toks[k].end
				}
				continue
			}
			if toks[k].text == "when" {
				if inOn && onStart >= 0 {
					filters.WriteString(" ")
					filters.WriteString(code[onStart:toks[k].start])
					inOn = false
				}
				if whenAndStart >= 0 {
					filters.WriteString(" ")
					filters.WriteString(code[whenAndStart:toks[k].start])
					whenAndStart = -1
				}
				inWhen = true
				continue
			}
			if inWhen && toks[k].text == "and" && whenAndStart < 0 {
				whenAndStart = toks[k].end
				continue
			}
			if inWhen && toks[k].text == "then" {
				if whenAndStart >= 0 {
					filters.WriteString(" ")
					filters.WriteString(code[whenAndStart:toks[k].start])
					whenAndStart = -1
				}
				inWhen = false
			}
		}
		if inOn && onStart >= 0 {
			filters.WriteString(" ")
			filters.WriteString(code[onStart:])
		}
		if whenAndStart >= 0 {
			filters.WriteString(" ")
			filters.WriteString(code[whenAndStart:])
		}
		if onStart >= 0 {
			out = append(out, mergeTarget{
				target:        target,
				targetStart:   targetStart,
				targetEnd:     targetEnd,
				filterClauses: filters.String(),
			})
		}
	}
	return out
}

func matchMergeTargets(merges []mergeTarget, t warehouse.TableRef) []mergeTarget {
	full := strings.ToLower(t.Project + "." + t.Dataset + "." + t.Table)
	short := strings.ToLower(t.Dataset + "." + t.Table)
	bare := strings.ToLower(t.Table)
	var out []mergeTarget
	for _, m := range merges {
		dots := strings.Count(m.target, ".")
		switch {
		case dots == 2 && m.target == full:
			out = append(out, m)
		case dots == 1 && m.target == short:
			out = append(out, m)
		case dots == 0 && m.target == bare:
			out = append(out, m)
		}
	}
	return out
}

// readOutsideMergeTarget reports whether t's table name appears in code outside
// the MERGE target position(s) of matched (e.g. a self-MERGE reading t in USING).
func readOutsideMergeTarget(code string, matched []mergeTarget, t warehouse.TableRef) bool {
	buf := []byte(code)
	for _, m := range matched {
		for i := m.targetStart; i < m.targetEnd && i < len(buf); i++ {
			buf[i] = ' '
		}
	}
	return names(string(buf), t.Table)
}

type sqlToken struct {
	text       string
	start, end int
	depth      int
	quoted     bool
}

func scanSQLTokens(code string) []sqlToken {
	var toks []sqlToken
	depth := 0
	for i := 0; i < len(code); {
		c := code[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			toks = append(toks, sqlToken{text: "(", start: i, end: i + 1, depth: depth})
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			toks = append(toks, sqlToken{text: ")", start: i, end: i + 1, depth: depth})
			i++
		case c == ';' || c == '.' || c == ',':
			toks = append(toks, sqlToken{text: code[i : i+1], start: i, end: i + 1, depth: depth})
			i++
		case c == '`':
			j := i + 1
			for j < len(code) && code[j] != '`' {
				j++
			}
			end := min(len(code), j+1)
			toks = append(toks, sqlToken{text: code[i+1 : min(j, len(code))], start: i, end: end, depth: depth, quoted: true})
			i = end
		case identChar(c):
			j := i + 1
			for j < len(code) && identChar(code[j]) {
				j++
			}
			toks = append(toks, sqlToken{text: code[i:j], start: i, end: j, depth: depth})
			i = j
		default:
			i++
		}
	}
	return toks
}

func readTableRef(toks []sqlToken, i int) (string, int) {
	if i >= len(toks) || toks[i].text == "(" || toks[i].text == ")" || toks[i].text == ";" || toks[i].text == "." {
		return "", i
	}
	var parts []string
	parts = append(parts, strings.ReplaceAll(toks[i].text, "`", ""))
	j := i + 1
	for j+1 < len(toks) && toks[j].text == "." {
		parts = append(parts, strings.ReplaceAll(toks[j+1].text, "`", ""))
		j += 2
	}
	return strings.ToLower(strings.Join(parts, ".")), j
}

// filterEnterKeywords begin a clause where referencing a partition column can
// prune partitions (WHERE, JOIN ON, USING). HAVING and QUALIFY run after
// aggregation/windowing and do not prune partitions.
var filterEnterKeywords = map[string]bool{
	"where": true, "on": true, "using": true,
}

// filterExitKeywords leave a filter clause so columns appearing only in
// SELECT, GROUP BY, ORDER BY, etc. do not count as partition filters.
var filterExitKeywords = map[string]bool{
	"select": true, "from": true, "group": true, "order": true, "limit": true,
	"having": true, "qualify": true, "union": true, "intersect": true, "except": true,
	"window": true, "into": true, "set": true, "values": true, "update": true,
	"insert": true, "delete": true, "merge": true, "returning": true, "join": true,
	";": true,
}

var joinModifiers = map[string]bool{
	"left": true, "right": true, "inner": true, "full": true, "cross": true, "outer": true,
}

// nonFuncKeywords are SQL keywords that may precede '(' without making it a
// function call (so keywords like FROM inside a subquery still apply).
var nonFuncKeywords = map[string]bool{
	"where": true, "and": true, "or": true, "not": true, "in": true, "exists": true,
	"on": true, "using": true, "as": true, "select": true, "from": true, "join": true,
	"when": true, "then": true, "else": true, "case": true, "having": true, "qualify": true,
	"over": true, "values": true, "union": true, "intersect": true, "except": true,
	"(": true, ",": true, ";": true,
}

// mentionsInFilterClause reports whether code (stripped, lowercased SQL) names
// ident inside a partition-pruning filter clause (WHERE, ON, USING) rather than
// only in SELECT/GROUP BY/ORDER BY. Function calls like LEFT(dt, 4) and
// EXTRACT(DATE FROM ts) inside WHERE stay in filter context.
func mentionsInFilterClause(code, ident string) bool {
	ident = strings.ToLower(ident)
	if ident == "" {
		return false
	}
	toks := scanSQLTokens(code)
	type frame struct {
		inFilter bool
		funcCall bool
	}
	stack := []frame{{}}
	for i, tok := range toks {
		switch tok.text {
		case "(":
			cur := stack[len(stack)-1]
			isFunc := i > 0 && !toks[i-1].quoted && identChar(toks[i-1].text[0]) && !nonFuncKeywords[toks[i-1].text]
			stack = append(stack, frame{inFilter: cur.inFilter, funcCall: isFunc})
			continue
		case ")":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		cur := &stack[len(stack)-1]
		if !tok.quoted {
			if tok.text == "select" {
				cur.inFilter = false
				cur.funcCall = false
				continue
			}
			if !cur.funcCall {
				if filterEnterKeywords[tok.text] {
					cur.inFilter = true
					continue
				}
				if joinModifiers[tok.text] {
					if i+1 < len(toks) && (toks[i+1].text == "join" || toks[i+1].text == "outer") {
						cur.inFilter = false
						continue
					}
				} else if filterExitKeywords[tok.text] {
					cur.inFilter = false
					continue
				}
			}
		}
		if cur.inFilter && tok.text == ident {
			return true
		}
	}
	return false
}

func identChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// names reports whether code, lower-cased SQL, has ident as a whole word.
func names(code, ident string) bool {
	ident = strings.ToLower(ident)
	if ident == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(code[from:], ident)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(ident)
		if (start == 0 || !identChar(code[start-1])) && (end == len(code) || !identChar(code[end])) {
			return true
		}
		from = start + 1
	}
}

type builtLookup struct {
	once sync.Once
	ok   bool
}

type runner struct {
	deps Deps
	ps   *partitions
	// standIns are the tables this branch adds, changes, or declares, keyed by
	// their lower-cased project.dataset.name in the compile dry run.
	standIns map[string]standInTable
	// built says whether an upstream table is where the dry runs look, by
	// lower-cased target ID; guarded by mu.
	mu     sync.Mutex
	built  map[string]*builtLookup
	exists map[string]*builtLookup
}

// standInTable is a table this branch adds, changes, or declares: target in
// the compile dry run, id in the one the Changed Actions were worked out from,
// and re matching its table reference in Dataform or dbt-bigquery SQL.
type standInTable struct {
	target   project.Target
	id       project.ActionID
	kind     MissingKind
	fileName string
	from     string
	re       *regexp.Regexp
}

type missingHit struct {
	table    string
	location string
	kind     MissingKind
	fileName string
	from     string
}

type estimateMeta struct {
	missing      []missingHit
	sawProdTable bool
}

// missingRE is BigQuery's message for a query that reads a table, view or
// dataset it doesn't have, as dryRun words it.
var missingRE = regexp.MustCompile(`^dry run failed: Not found: (Table|View|Dataset) (\S+) was not found`)

// missing is what a dry run didn't find, lower-cased: a table's
// project.dataset.name, or a dataset's project.dataset.
type missing struct {
	name     string // lower-cased
	rawName  string // original casing with '.' instead of ':'
	location string
	dataset  bool
}

// missingIn is what reason says a dry run didn't find; ok is false when
// it failed for another reason.
func missingIn(reason string) (m missing, ok bool) {
	if sub := notFoundRE.FindStringSubmatch(firstLine(reason)); sub != nil {
		raw := strings.Replace(sub[2], ":", ".", 1)
		return missing{name: strings.ToLower(raw), rawName: raw, location: sub[3], dataset: sub[1] == "Dataset"}, true
	}
	sub := missingRE.FindStringSubmatch(reason)
	if sub == nil {
		return missing{}, false
	}
	raw := strings.Replace(sub[2], ":", ".", 1)
	return missing{name: strings.ToLower(raw), rawName: raw, dataset: sub[1] == "Dataset"}, true
}

// covers says t is m, or is in it.
func (m missing) covers(t project.Target) bool {
	id := strings.ToLower(string(t.ID()))
	if m.dataset {
		return strings.HasPrefix(id, m.name+".")
	}
	return id == m.name
}

// quoted is how a Dataform compile names a table in its SQL.
func quoted(id string) string { return "`" + id + "`" }

// targetRefRE matches a table reference in either Dataform's single-backtick
// form (`project.dataset.table`) or dbt-bigquery's per-part-backtick form
// (`project`.`dataset`.`table`), preserving BigQuery's case sensitivity.
func targetRefRE(id string) *regexp.Regexp {
	parts := strings.Split(id, ".")
	quotedParts := make([]string, len(parts))
	for i, p := range parts {
		quotedParts[i] = regexp.QuoteMeta(p)
	}
	whole := "`" + strings.Join(quotedParts, `\.`) + "`"
	if len(parts) == 1 {
		return regexp.MustCompile(whole)
	}
	each := "`" + strings.Join(quotedParts, "`\\.`") + "`"
	return regexp.MustCompile(whole + `|` + each)
}

func replaceTargetRef(sql, fromID, toID string) string {
	return targetRefRE(fromID).ReplaceAllLiteralString(sql, quoted(toID))
}

// recordMissing appends the missing table(s) m represents to hits (deduped).
func (r *runner) recordMissing(m missing, sql string, hits *[]missingHit) {
	add := func(h missingHit) {
		if !slices.ContainsFunc(*hits, func(x missingHit) bool { return strings.EqualFold(x.table, h.table) }) {
			*hits = append(*hits, h)
		}
	}
	matched := false
	var keys []string
	for k, t := range r.standIns {
		if m.covers(t.target) && (!m.dataset || t.re.MatchString(sql)) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		t := r.standIns[k]
		add(missingHit{table: string(t.target.ID()), location: m.location, kind: t.kind, fileName: t.fileName, from: t.from})
		matched = true
	}
	if !matched && !m.dataset {
		add(missingHit{table: m.rawName, location: m.location, kind: MissingUntouched})
	}
}

// readFromDev adds to reads dev's copy of the tables this branch adds, changes
// (when unbuilt in prod), or declares that m is, or that sql reads in m, a
// dataset, when they are built there. It is false when none is, or each is in
// reads already.
func (r *runner) readFromDev(ctx context.Context, m missing, sql string, reads *[]DevRead) bool {
	if r.deps.InDev == nil {
		return false
	}
	var keys []string
	for k, t := range r.standIns {
		if m.covers(t.target) && (!m.dataset || t.re.MatchString(sql)) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	read := false
	for _, k := range keys {
		t := r.standIns[k]
		if slices.ContainsFunc(*reads, func(d DevRead) bool { return d.Table == string(t.target.ID()) }) {
			continue
		}
		dev, builtAt, ok := r.deps.InDev(ctx, t.id)
		if !ok || dev == t.target {
			continue
		}
		*reads = append(*reads, DevRead{
			Table:    string(t.target.ID()),
			Dev:      string(dev.ID()),
			BuiltAt:  builtAt,
			Kind:     t.kind,
			FileName: t.fileName,
			From:     t.from,
		})
		read = true
	}
	return read
}

// waits are the new tables the branch adds that sql, a dry run of a that
// didn't find m, reads and BigQuery doesn't have where a's dry runs look:
// those m is, and each other one a dry run of its own doesn't find. It is
// nil when m is none of them.
func (r *runner) waits(ctx context.Context, g *project.Graph, a *project.Action, m missing, sql string) []string {
	var keys []string
	found := false
	for k, t := range r.standIns {
		if t.kind != MissingNew || t.target == a.Target || !t.re.MatchString(sql) {
			continue
		}
		keys = append(keys, k)
		found = found || m.covers(t.target)
	}
	if !found {
		return nil
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		t := r.standIns[k]
		if m.covers(t.target) || !r.isBuilt(ctx, g, a, k) {
			out = append(out, string(t.target.ID()))
		}
	}
	return out
}

// isBuilt says whether the table of key k is where a's dry runs look, by a dry
// run that reads it alone; it is true when that dry run fails for another
// reason, which says nothing of the table.
func (r *runner) isBuilt(ctx context.Context, g *project.Graph, a *project.Action, k string) bool {
	r.mu.Lock()
	l := r.built[k]
	if l == nil {
		l = &builtLookup{}
		r.built[k] = l
	}
	r.mu.Unlock()
	l.once.Do(func() {
		proj, location := g.DryRunTarget(a)
		_, err := r.deps.DryRun(ctx, proj, location, "SELECT 1 FROM "+quoted(string(r.standIns[k].target.ID()))+" WHERE FALSE")
		l.ok = true
		if err != nil {
			_, notFound := missingIn("dry run failed: " + errorText(err))
			l.ok = !notFound
		}
	})
	return l.ok
}

// tableExists confirms whether target already exists where a's dry runs look.
// Unlike isBuilt, it returns true only when the dry-run probe succeeds (err == nil)
// so permission or unknown errors never raise false prod-reader warnings.
func (r *runner) tableExists(ctx context.Context, g *project.Graph, a *project.Action, target project.Target) bool {
	k := strings.ToLower(string(target.ID()))
	r.mu.Lock()
	l := r.exists[k]
	if l == nil {
		l = &builtLookup{}
		r.exists[k] = l
	}
	r.mu.Unlock()
	l.once.Do(func() {
		proj, location := g.DryRunTarget(a)
		if proj == "" {
			return
		}
		_, err := r.deps.DryRun(ctx, proj, location, "SELECT 1 FROM "+quoted(string(target.ID()))+" WHERE FALSE")
		l.ok = err == nil
	})
	return l.ok
}

// fromDev is q reading the tables of reads from dev.
func fromDev(q *project.DryRunQuery, reads []DevRead) *project.DryRunQuery {
	if len(reads) == 0 {
		return q
	}
	out := *q
	out.PreOps = slices.Clone(q.PreOps)
	for _, d := range reads {
		out.SQL = replaceTargetRef(out.SQL, d.Table, d.Dev)
		out.Query = replaceTargetRef(out.Query, d.Table, d.Dev)
		for i := range out.PreOps {
			out.PreOps[i] = replaceTargetRef(out.PreOps[i], d.Table, d.Dev)
		}
	}
	return &out
}

// writeDenied is the write reason says BigQuery refused to plan.
func writeDenied(reason string) (w Write, ok bool) {
	table, perm, ok := project.WriteDenied(reason)
	if !ok {
		return Write{}, false
	}
	return Write{Table: table, Permission: perm}, true
}

// deniedReason is why an action whose dry run was refused w has no
// estimate.
func deniedReason(a *project.Action, w Write) string {
	table := impact.ShortTable(w.Table)
	if strings.EqualFold(w.Table, string(a.Target.ID())) {
		table = "its own table"
	}
	return "dry run failed: it writes to " + table + ", and BigQuery checks " + w.Permission + " on it even in a dry run"
}

// leftOut is what an estimate doesn't count: a write BigQuery refused to
// plan, or statements of a script it gave no size for.
type leftOut struct {
	write      *Write
	statements int
}

// dryRun dry runs q as an action of g, returning its estimate, the dry run,
// the SQL that actually ran, why it has no estimate, and what the
// estimate leaves out. err is the dry run's own failure. BigQuery checks that
// the caller may write to the table a DML statement writes to even when it
// only plans it: refused that for DML in q's pre_operations, it dry runs q
// without them: left has the write left out, and est is a lower bound.
func (r *runner) dryRun(ctx context.Context, g *project.Graph, a *project.Action, q *project.DryRunQuery) (est *Estimate, d *warehouse.Check, ranSQL, reason string, left leftOut, err error) {
	proj, location := g.DryRunTarget(a)
	if proj == "" {
		return nil, nil, q.SQL, "no project to dry run in: set defaultProject", left, nil
	}
	d, err = r.deps.DryRun(ctx, proj, location, q.SQL)
	if err != nil {
		reason = "dry run failed: " + errorText(err)
		w, ok := writeDenied(reason)
		if !ok {
			return nil, nil, q.SQL, reason, left, err
		}
		if lean, ok := q.WithoutDML(); ok {
			if d, leanErr := r.deps.DryRun(ctx, proj, location, lean.SQL); leanErr == nil {
				est, reason = estimateOf(d)
				if est != nil {
					est.Accuracy = warehouse.AccuracyLowerBound
				}
				return est, d, lean.SQL, reason, leftOut{write: &w}, nil
			}
		}
		return nil, nil, q.SQL, deniedReason(a, w), left, err
	}
	est, reason = estimateOf(d)
	if est == nil && d.StatementType == "SCRIPT" {
		if recEst, recD, recSQL, n := r.recoverScript(ctx, proj, location, q); recEst != nil {
			return recEst, recD, recSQL, "", leftOut{statements: n}, nil
		}
	}
	return est, d, q.SQL, reason, left, nil
}

// recoverScript adds up the estimates of a script BigQuery gives none for,
// statement by statement: one it can't plan or size (a temporary table, an
// IF) hides the size of all the others. left is how many statements that may
// scan have no estimate of their own, which makes the sum a lower bound.
func (r *runner) recoverScript(ctx context.Context, proj, location string, q *project.DryRunQuery) (est *Estimate, d *warehouse.Check, ranSQL string, left int) {
	stmts := splitSQLStatements(q.SQL)
	if strings.TrimSpace(q.Query) != "" {
		pre, _ := project.Script(q.PreOps)
		stmts = append(splitSQLStatements(pre), q.Query)
	}
	if len(stmts) <= 1 {
		return nil, nil, "", 0
	}
	var all []Estimate
	var ranParts []string
	d = &warehouse.Check{}
	for i, stmt := range stmts {
		if scansNothing(stmt) {
			continue
		}
		var subEst *Estimate
		var subD *warehouse.Check
		if isEstimableStatement(stmt) {
			var err error
			if subD, err = r.deps.DryRun(ctx, proj, location, stmt); err == nil {
				subEst, _ = estimateOf(subD)
			}
		}
		if subEst == nil {
			left++
			continue
		}
		all = append(all, *subEst)
		ranParts = append(ranParts, stmt)
		if i == len(stmts)-1 { // the query, after its pre_operations
			d.Schema = subD.Schema
		}
		for _, t := range subD.Tables {
			if !slices.Contains(d.Tables, t) {
				d.Tables = append(d.Tables, t)
			}
		}
	}
	if len(all) == 0 {
		return nil, nil, "", 0
	}
	est = &Estimate{Accuracy: warehouse.AccuracyPrecise}
	for _, e := range all {
		est.Bytes += e.Bytes
		if warehouse.Unsized(e.Accuracy) || e.Accuracy == warehouse.AccuracyUpperBound && est.Accuracy == warehouse.AccuracyPrecise {
			est.Accuracy = e.Accuracy
		}
	}
	if left > 0 {
		est.Accuracy = warehouse.AccuracyLowerBound
	}
	d.Bytes, d.Accuracy = est.Bytes, est.Accuracy
	return est, d, strings.Join(ranParts, ";\n"), left
}

// scansNothing says stmt, one of a script's, reads no table: it declares or
// sets a variable without a query, begins or ends a transaction, or is DDL
// that bills nothing.
func scansNothing(stmt string) bool {
	toks := scanSQLTokens(strings.ToLower(project.StripSQL(stmt, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true})))
	if slices.ContainsFunc(toks, func(t sqlToken) bool { return t.text == "select" && !t.quoted }) {
		return false
	}
	if len(toks) == 0 {
		return true
	}
	switch toks[0].text {
	case "declare", "set", "commit", "rollback", "drop", "alter", "truncate":
		return true
	case "begin": // else a BEGIN ... END block
		return len(toks) == 1 || toks[1].text == "transaction"
	}
	return false
}

// splitSQLStatements splits sql on top-level semicolons directly over sql's
// byte offsets, skipping comments, string literals, backticked identifiers,
// parenthesized expressions, and procedural blocks (BEGIN ... END, IF ... END IF,
// LOOP ... END LOOP, WHILE ... END WHILE, FOR ... END FOR, REPEAT ... END REPEAT)
// so conditional branches are never split and double-counted.
func splitSQLStatements(sql string) []string {
	var out []string
	parenDepth := 0
	blockDepth := 0
	start := 0
	var prevWord string
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case strings.HasPrefix(sql[i:], "--") || c == '#':
			if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(sql)
			}
		case strings.HasPrefix(sql[i:], "/*"):
			if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(sql)
			}
		case c == '`':
			if j := strings.IndexByte(sql[i+1:], '`'); j >= 0 {
				i += j + 2
			} else {
				i = len(sql)
			}
		case c == '\'' || c == '"':
			quote := sql[i : i+1]
			if strings.HasPrefix(sql[i:], strings.Repeat(quote, 3)) {
				quote = strings.Repeat(quote, 3)
			}
			j := i + len(quote)
			for j < len(sql) && !strings.HasPrefix(sql[j:], quote) {
				if sql[j] == '\\' {
					j++
				}
				j++
			}
			i = min(len(sql), j+len(quote))
		case c == '(':
			parenDepth++
			i++
		case c == ')':
			if parenDepth > 0 {
				parenDepth--
			}
			i++
		case c == ';':
			if parenDepth == 0 && blockDepth == 0 {
				if s := strings.TrimSpace(sql[start:i]); s != "" {
					out = append(out, s)
				}
				start = i + 1
				prevWord = ""
			}
			i++
		case identChar(c):
			j := i + 1
			for j < len(sql) && identChar(sql[j]) {
				j++
			}
			word := strings.ToLower(sql[i:j])
			if parenDepth == 0 {
				// Look ahead past spaces for '(' (function calls like IF(...), REPEAT(...))
				// or next identifier (e.g. BEGIN TRANSACTION).
				k := j
				for k < len(sql) && (sql[k] == ' ' || sql[k] == '\t' || sql[k] == '\n' || sql[k] == '\r') {
					k++
				}
				followedByParen := k < len(sql) && sql[k] == '('
				nextWord := ""
				if k < len(sql) && identChar(sql[k]) {
					m := k + 1
					for m < len(sql) && identChar(sql[m]) {
						m++
					}
					nextWord = strings.ToLower(sql[k:m])
				}
				switch word {
				case "begin":
					if !followedByParen && nextWord != "transaction" {
						blockDepth++
					}
				case "case":
					if prevWord != "end" && !followedByParen {
						blockDepth++
					}
				case "if", "loop", "while", "repeat", "for":
					if !followedByParen && prevWord != "end" &&
						(prevWord == "" || prevWord == "then" || prevWord == "else" || prevWord == "do" || prevWord == "begin") {
						blockDepth++
					}
				case "end":
					if blockDepth > 0 {
						blockDepth--
					}
				}
			}
			prevWord = word
			i = j
		default:
			i++
		}
	}
	if s := strings.TrimSpace(sql[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func isEstimableStatement(stmt string) bool {
	code := strings.ToLower(project.StripSQL(stmt, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true}))
	toks := scanSQLTokens(code)
	if len(toks) == 0 {
		return false
	}
	switch toks[0].text {
	case "select", "with", "create", "insert", "merge", "update", "delete":
		return true
	}
	return false
}

// denied reports a dry run BigQuery refused whatever the SQL: no usable
// credentials, or no permission.
func denied(err error) bool {
	var api *warehouse.APIError
	return errors.Is(err, warehouse.ErrAuth) || errors.As(err, &api) && api.Status == http.StatusForbidden
}

// estimate is the estimate of c, whose action in head is a, and the
// failure of its dry run, if it failed.
func (r *runner) estimate(ctx context.Context, c changes.Changed, a *project.Action, head *project.Graph) (Action, estimateMeta, error) {
	out := Action{Name: string(c.ID), FileName: c.FileName, Type: c.Type, New: isNew(c) && c.RenamedFrom == "", RenamedFrom: string(c.RenamedFrom)}
	if a.ID != c.ID {
		out.DryRunAs = string(a.ID)
	}
	var meta estimateMeta
	run, full := counted(a, project.DryRunOptions{DisablePreOps: r.deps.DisablePreOps})
	q := run
	var d *warehouse.Check
	var ranSQL string
	var err error
	for {
		sql := fromDev(q, out.FromDev)
		var left leftOut
		out.Estimate, d, ranSQL, out.Reason, left, err = r.dryRun(ctx, head, a, sql)
		out.LeftOutDML, out.LeftOutStatements = left.write, left.statements
		m, ok := missingIn(out.Reason)
		if err == nil || !ok {
			break
		}
		// An incremental table that isn't built yet is built whole.
		if q == run && full != nil && m.covers(a.Target) {
			q, full, out.FirstBuild = full, nil, true
			continue
		}
		r.recordMissing(m, sql.SQL, &meta.missing)
		if !r.readFromDev(ctx, m, sql.SQL, &out.FromDev) {
			out.Waits = r.waits(ctx, head, a, m, sql.SQL)
			break
		}
	}
	if d != nil {
		out.schema = d.Schema
		for _, t := range d.Tables {
			fullRef := t.Project + "." + t.Dataset + "." + t.Table
			if !slices.ContainsFunc(out.FromDev, func(dr DevRead) bool { return strings.EqualFold(dr.Dev, fullRef) }) {
				meta.sawProdTable = true
				break
			}
		}
	}
	if out.Estimate != nil {
		out.Unfiltered, out.PartitionsUnread = r.ps.unfiltered(ctx, ranSQL, d.Tables)
	}
	if full != nil && err == nil {
		out.Full, _, _, _, _, _ = r.dryRun(ctx, head, a, fromDev(full, out.FromDev))
	}
	if out.FirstBuild && out.Estimate != nil {
		out.Incremental = r.later(ctx, head, a, run, out.FromDev)
	}
	return out, meta, err
}

// later is what each run of a, a new incremental table, scans once its
// first has built it: its incremental run q, reading dev's copy of its own
// table, and of the other tables the branch adds, as reads does. It is nil
// when dev hasn't built them.
func (r *runner) later(ctx context.Context, head *project.Graph, a *project.Action, q *project.DryRunQuery, reads []DevRead) *Estimate {
	reads = slices.Clone(reads)
	for {
		sql := fromDev(q, reads)
		est, _, _, reason, _, err := r.dryRun(ctx, head, a, sql)
		if err == nil {
			return est
		}
		m, ok := missingIn(reason)
		if !ok || !r.readFromDev(ctx, m, sql.SQL, &reads) {
			return nil
		}
	}
}

func isNew(c changes.Changed) bool {
	for _, r := range c.Reasons {
		if r == changes.ReasonNew {
			return true
		}
	}
	return false
}

// Run estimates what the Changed Actions of res scan, dry running their
// SQL in head. progress is told how far it got, and is handed the report
// once the branch is estimated and only the merge-base is left. Once ctx is
// done nothing more starts and ctx's error is returned.
func Run(ctx context.Context, res *changes.Result, head Head, deps Deps, progress func(Progress)) (*Report, error) {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if progress == nil {
		progress = func(Progress) {}
	}
	r := &runner{
		deps:     deps,
		standIns: map[string]standInTable{},
		built:    map[string]*builtLookup{},
		exists:   map[string]*builtLookup{},
	}
	if deps.Partition != nil {
		r.ps = &partitions{lookup: deps.Partition, seen: map[warehouse.TableRef]*partitionLookup{}}
	}
	headID := func(id project.ActionID) project.ActionID {
		if head.ID == nil {
			return id
		}
		return head.ID(id)
	}

	type item struct {
		c changes.Changed
		a *project.Action
	}
	var items []item
	report := &Report{Comparison: impact.ComparisonOf(res), NoChanges: res.OnDefaultMessage(), Compiled: head.Compiled, StandIns: deps.InDev != nil, Actions: []Action{}}
	for _, c := range res.Changed {
		a := head.Graph.Actions[headID(c.ID)]
		switch {
		case a == nil && head.ID != nil:
			report.Actions = append(report.Actions, Action{Name: string(c.ID), FileName: c.FileName, Type: c.Type, New: isNew(c) && c.RenamedFrom == "", RenamedFrom: string(c.RenamedFrom),
				Reason: "nothing in the compile with " + head.Compiled + " matches it"})
		case a == nil:
		default:
			kind := MissingNeverBuilt
			if isNew(c) || c.RenamedFrom != "" {
				kind = MissingNew
			}
			r.standIns[strings.ToLower(string(a.Target.ID()))] = standInTable{
				target:   a.Target,
				id:       c.ID,
				kind:     kind,
				fileName: c.FileName,
				re:       targetRefRE(string(a.Target.ID())),
			}
			if run, _ := counted(a, project.DryRunOptions{DisablePreOps: deps.DisablePreOps}); run != nil {
				items = append(items, item{c, a})
			}
		}
	}
	for _, d := range res.Declared {
		if d.Kind != changes.DeclAdded && d.Kind != changes.DeclRetargeted {
			continue
		}
		pid := headID(d.ID)
		if pid == "" {
			pid = d.ID
		}
		target := targetFromActionOrID(head.Graph, pid, d.Target)
		from := ""
		if d.From != "" {
			if f := headID(d.From); f != "" {
				from = string(f)
			} else {
				from = string(d.From)
			}
		}
		key := strings.ToLower(string(target.ID()))
		if _, exists := r.standIns[key]; !exists {
			r.standIns[key] = standInTable{
				target:   target,
				id:       d.ID,
				kind:     MissingPrereq,
				fileName: d.FileName,
				from:     from,
				re:       targetRefRE(string(target.ID())),
			}
		}
		report.Declared = append(report.Declared, DeclaredTable{
			Table:    string(target.ID()),
			FileName: d.FileName,
			From:     from,
		})
	}

	acts := make([]*project.Action, len(items))
	for i, it := range items {
		acts[i] = it.a
	}
	report.DryRunIn = dryRunIn(head.Graph, acts)

	// Stops the merge-base's dry runs when Run returns without them.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// The merge-base compiles while the branch is dry run. baseGraph and
	// baseErr are set once baseDone is closed.
	var baseGraph *project.Graph
	var baseErr error
	baseDone := make(chan struct{})
	hasBase := deps.Base != nil && len(items) > 0
	if hasBase {
		go func() {
			defer close(baseDone)
			baseGraph, baseErr = deps.Base(ctx)
		}()
	}
	// estimateBase is what item i scanned at the merge-base.
	estimateBase := func(i int) *Estimate {
		select {
		case <-baseDone:
		case <-ctx.Done():
			return nil
		}
		if baseErr != nil {
			return nil
		}
		baseID := items[i].a.ID
		if from := items[i].c.RenamedFrom; from != "" {
			baseID = cmp.Or(headID(from), from)
		}
		a := baseGraph.Actions[baseID]
		if a == nil {
			return nil
		}
		run, _ := counted(a, project.DryRunOptions{DisablePreOps: deps.DisablePreOps})
		if run == nil {
			return nil
		}
		est, _, _, _, _, _ := r.dryRun(ctx, baseGraph, a, run)
		return est
	}

	estimated := make([]Action, len(items))
	metas := make([]estimateMeta, len(items))
	failures := make([]error, len(items))
	// One queue: every action as it is on the branch, then as it was at the
	// merge-base, so the first of those start as the last of the branch's
	// run. onBase[i] is set once atBase[i] is closed.
	type task struct {
		i    int
		base bool
	}
	var tasks []task
	for i := range items {
		tasks = append(tasks, task{i: i})
	}
	onBase := make([]*Estimate, len(items))
	atBase := make([]chan struct{}, len(items))
	if hasBase {
		for i, it := range items {
			if !isNew(it.c) || it.c.RenamedFrom != "" {
				atBase[i] = make(chan struct{})
				tasks = append(tasks, task{i, true})
			}
		}
	}
	var mu sync.Mutex
	done := 0
	headDone := make(chan struct{})
	if len(items) == 0 {
		close(headDone)
	}
	if len(items) > 0 {
		progress(Progress{Phase: "Dry running", Total: len(items)})
	}
	go inBatches(ctx, tasks, dryRunBatch, func(t task) {
		i := t.i
		if t.base {
			onBase[i] = estimateBase(i)
			close(atBase[i])
			return
		}
		estimated[i], metas[i], failures[i] = r.estimate(ctx, items[i].c, items[i].a, head.Graph)
		mu.Lock()
		defer mu.Unlock()
		done++
		progress(Progress{Phase: "Dry running", Done: done, Total: len(items)})
		if done == len(items) {
			close(headDone)
		}
	})
	select {
	case <-headDone:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	heads := make([]*project.Action, len(items))
	for i, it := range items {
		heads[i] = it.a
	}
	addedColumns(head.Graph, heads, estimated, project.DryRunOptions{DisablePreOps: deps.DisablePreOps})

	// Refused every time, the check wasn't made: a report of nothing but
	// failures would pass any limit.
	if len(items) > 0 && !slices.ContainsFunc(failures, func(err error) bool { return !denied(err) }) {
		if errors.Is(failures[0], warehouse.ErrAuth) {
			return nil, fmt.Errorf("%w: %w (%s)", ErrRefused, failures[0], gcpauth.AuthHint())
		}
		return nil, fmt.Errorf("%w: %w", ErrRefused, failures[0])
	}

	r.analyzeSafetyAndRoots(ctx, head.Graph, heads, estimated, metas, report)

	// compare are the actions with a merge-base to estimate.
	var compare []int
	for i, a := range estimated {
		if a.Estimate != nil && !a.New {
			compare = append(compare, i)
		}
	}
	finish := func(pending bool) *Report {
		out := *report
		out.Actions = append(append([]Action{}, report.Actions...), estimated...)
		sortActions(out.Actions)
		out.BasePending = pending
		out.CheckedAt = deps.Now()
		return &out
	}
	if !hasBase || len(compare) == 0 {
		return finish(false), nil
	}

	progress(Progress{Phase: "Compiling the merge-base", Partial: finish(true)})
	select {
	case <-baseDone:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if baseErr != nil {
		report.BaseError = baseErr.Error()
		return finish(false), nil
	}
	progress(Progress{Phase: "Dry running the merge-base", Total: len(compare)})
	for n, i := range compare {
		select {
		case <-atBase[i]:
			estimated[i].Base = onBase[i]
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		progress(Progress{Phase: "Dry running the merge-base", Done: n + 1, Total: len(compare)})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return finish(false), nil
}

// dryRunIn is the one project, and location when there is one, where
// actions are dry run: "acme-prod" or "acme-prod (EU)", or "" when there
// are more.
func dryRunIn(g *project.Graph, actions []*project.Action) string {
	in := ""
	for _, a := range actions {
		proj, location := g.DryRunTarget(a)
		where := proj
		if location != "" {
			where += " (" + location + ")"
		}
		if in != "" && in != where {
			return ""
		}
		in = where
	}
	return in
}

// unrecognizedRE is BigQuery's message for a query that names a column
// none of the tables it reads has: "Unrecognized name: X", or "Name X not
// found inside Y" for a qualified one.
var unrecognizedRE = regexp.MustCompile("^dry run failed: (?:Unrecognized name: `?([A-Za-z_][A-Za-z0-9_]*)`?|Name `?([A-Za-z_][A-Za-z0-9_]*)`? not found inside)")

// addedColumns sets AddedColumn on the actions whose dry run failed on a
// column a changed action they read makes on this branch: its table in
// BigQuery has the column only once a run of the branch builds it.
// heads[i] is the action of estimated[i] in g, the compile dry run. A
// changed action makes the column when its dry run returns it, or, when it
// has no schema (its own dry run failed, or is a script), when its SQL
// names it. The search goes on up through the actions whose output isn't
// known, as a SELECT * passes a column on unnamed: unchanged ones, and
// changed ones without a schema that don't name it.
func addedColumns(g *project.Graph, heads []*project.Action, estimated []Action, opts project.DryRunOptions) {
	at := map[project.ActionID]int{}
	for i, a := range heads {
		at[a.ID] = i
	}
	// maker is the changed action above a that makes column, or -1.
	maker := func(a *project.Action, column string) int {
		seen := map[project.ActionID]bool{a.ID: true}
		queue := slices.Clone(a.DependencyTargets)
		for len(queue) > 0 {
			id := queue[0].ID()
			queue = queue[1:]
			if seen[id] {
				continue
			}
			seen[id] = true
			dep := g.Actions[id]
			if dep == nil {
				continue
			}
			if j, changed := at[id]; changed {
				if schema := estimated[j].schema; len(schema) > 0 {
					if slices.ContainsFunc(schema, func(f warehouse.Column) bool { return strings.EqualFold(f.Name, column) }) {
						return j
					}
					continue // its output is known, and hasn't got it
				}
				if run, _ := counted(dep, opts); run != nil && impact.Mentions(run.SQL, column) {
					return j
				}
			}
			queue = append(queue, dep.DependencyTargets...)
		}
		return -1
	}
	for i := range estimated {
		m := unrecognizedRE.FindStringSubmatch(firstLine(estimated[i].Reason))
		if m == nil {
			continue
		}
		column := m[1] + m[2]
		if j := maker(heads[i], column); j >= 0 {
			estimated[i].AddedColumn = &AddedColumn{Table: estimated[j].Name, Column: column}
		}
	}
	for i := range estimated {
		estimated[i].schema = nil
	}
}

func targetFromActionOrID(g *project.Graph, id project.ActionID, fallback project.Target) project.Target {
	if a := g.Actions[id]; a != nil {
		return a.Target
	}
	parts := strings.Split(string(id), ".")
	switch len(parts) {
	case 3:
		return project.Target{Database: parts[0], Schema: parts[1], Name: parts[2]}
	case 2:
		return project.Target{Schema: parts[0], Name: parts[1]}
	}
	return fallback
}

func sharesTag(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

func missingKindOrder(k MissingKind) int {
	switch k {
	case MissingUntouched:
		return 0
	case MissingPrereq:
		return 1
	case MissingNeverBuilt:
		return 2
	case MissingNew:
		return 3
	}
	return 4
}

// analyzeSafetyAndRoots computes prod-reader risks, missing external
// prerequisites, graph-based blocking roots, and the prod-unbuilt guard note.
func (r *runner) analyzeSafetyAndRoots(ctx context.Context, g *project.Graph, heads []*project.Action, estimated []Action, metas []estimateMeta, report *Report) {
	if len(heads) == 0 {
		return
	}

	// 1. Prod-reader risks: existing prod tables that now read a table missing in prod.
	var probeIdx []int
	for i, a := range estimated {
		if a.New || a.RenamedFrom != "" || !heads[i].Kind.HasTable() || len(metas[i].missing) == 0 {
			continue
		}
		probeIdx = append(probeIdx, i)
	}
	prodExists := make([]bool, len(heads))
	inBatches(ctx, probeIdx, dryRunBatch, func(i int) {
		prodExists[i] = r.tableExists(ctx, g, heads[i], heads[i].Target)
	})

	for _, i := range probeIdx {
		if !prodExists[i] {
			continue
		}
		seenM := map[string]bool{}
		for _, h := range metas[i].missing {
			low := strings.ToLower(h.table)
			if strings.EqualFold(h.table, string(heads[i].Target.ID())) || seenM[low] {
				continue
			}
			seenM[low] = true
			risk := ProdReaderRisk{
				Action:  estimated[i].Name,
				Missing: h.table,
				Kind:    h.kind,
			}
			if mAct := g.Actions[project.ActionID(h.table)]; mAct != nil && len(heads[i].Tags) > 0 && len(mAct.Tags) > 0 && !sharesTag(heads[i].Tags, mAct.Tags) {
				risk.NoSharedTag = true
				risk.ActionTags = slices.Clone(heads[i].Tags)
				risk.MissingTags = slices.Clone(mAct.Tags)
			}
			report.ProdRisks = append(report.ProdRisks, risk)
		}
	}
	slices.SortFunc(report.ProdRisks, func(a, b ProdReaderRisk) int {
		return cmp.Or(cmp.Compare(a.Action, b.Action), cmp.Compare(a.Missing, b.Missing))
	})

	// Build reverse dependency index among changed actions in g.
	byProdID := map[string]int{}
	for i, a := range heads {
		byProdID[strings.ToLower(string(a.Target.ID()))] = i
	}
	dependents := map[int][]int{}
	for i, a := range heads {
		for _, dep := range a.DependencyTargets {
			if j, ok := byProdID[strings.ToLower(string(dep.ID()))]; ok && j != i {
				dependents[j] = append(dependents[j], i)
			}
		}
	}

	// 2. Missing external prerequisites declared/retargeted on this branch.
	prereqMap := map[string]*Prerequisite{}
	for i, meta := range metas {
		for _, h := range meta.missing {
			if h.kind != MissingPrereq {
				continue
			}
			low := strings.ToLower(h.table)
			p := prereqMap[low]
			if p == nil {
				p = &Prerequisite{Table: h.table, FileName: h.fileName, From: h.from}
				prereqMap[low] = p
			}
			if !slices.Contains(p.Direct, estimated[i].Name) {
				p.Direct = append(p.Direct, estimated[i].Name)
			}
			if slices.ContainsFunc(estimated[i].FromDev, func(dr DevRead) bool { return strings.EqualFold(dr.Table, h.table) }) {
				p.SizedFromDev = true
			}
		}
	}
	for _, p := range prereqMap {
		slices.Sort(p.Direct)
		directSet := map[string]bool{}
		var queue []int
		for i, a := range estimated {
			if slices.Contains(p.Direct, a.Name) {
				directSet[a.Name] = true
				queue = append(queue, i)
			}
		}
		seen := map[int]bool{}
		for _, idx := range queue {
			seen[idx] = true
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, next := range dependents[cur] {
				if seen[next] {
					continue
				}
				seen[next] = true
				queue = append(queue, next)
				if !directSet[estimated[next].Name] {
					p.Downstream = append(p.Downstream, estimated[next].Name)
				}
			}
		}
		slices.Sort(p.Downstream)
		report.Prerequisites = append(report.Prerequisites, *p)
	}
	slices.SortFunc(report.Prerequisites, func(a, b Prerequisite) int {
		return cmp.Compare(a.Table, b.Table)
	})

	// 3. Graph-based blocking roots for unestimated missing-table actions.
	type unestMissing struct {
		table    string
		location string
	}
	blockedByTarget := map[string]int{}
	immMissing := map[int]unestMissing{}
	for i, a := range estimated {
		if a.Estimate != nil {
			continue
		}
		m, ok := missingIn(a.Reason)
		if !ok || m.dataset {
			continue
		}
		table := m.rawName
		if st, ok := r.standIns[m.name]; ok {
			table = string(st.target.ID())
		}
		immMissing[i] = unestMissing{table: table, location: m.location}
		blockedByTarget[strings.ToLower(string(heads[i].Target.ID()))] = i
	}
	if len(immMissing) > 0 {
		type rootAcc struct {
			root   BlockingRoot
			direct map[string]bool
			via    map[string]map[string]bool
		}
		roots := map[string]*rootAcc{}
		getRoot := func(table, loc string) *rootAcc {
			low := strings.ToLower(table)
			if acc := roots[low]; acc != nil {
				if acc.root.Location == "" {
					acc.root.Location = loc
				}
				return acc
			}
			br := BlockingRoot{Table: table, Location: loc, Kind: MissingUntouched}
			if st, ok := r.standIns[low]; ok {
				br.Table = string(st.target.ID())
				br.Kind = st.kind
				br.FileName = st.fileName
				br.From = st.from
			}
			acc := &rootAcc{root: br, direct: map[string]bool{}, via: map[string]map[string]bool{}}
			roots[low] = acc
			return acc
		}
		// trace finds the deepest root(s) behind missing table target.
		var trace func(table, loc string, seen map[string]bool) []unestMissing
		trace = func(table, loc string, seen map[string]bool) []unestMissing {
			low := strings.ToLower(table)
			if seen[low] {
				return nil
			}
			seen[low] = true
			if j, blocked := blockedByTarget[low]; blocked {
				up := immMissing[j]
				if res := trace(up.table, up.location, seen); len(res) > 0 {
					return res
				}
			}
			return []unestMissing{{table: table, location: loc}}
		}

		for i, um := range immMissing {
			// Direct missing targets: BigQuery's first missing table, every
			// additional unbuilt branch table in Waits, plus any other blocked
			// changed dependency in heads[i].DependencyTargets.
			directTargets := []unestMissing{um}
			seenDirect := map[string]bool{strings.ToLower(um.table): true}
			for _, w := range estimated[i].Waits {
				low := strings.ToLower(w)
				if seenDirect[low] {
					continue
				}
				seenDirect[low] = true
				directTargets = append(directTargets, unestMissing{table: w, location: um.location})
			}
			for _, dep := range heads[i].DependencyTargets {
				low := strings.ToLower(string(dep.ID()))
				if seenDirect[low] {
					continue
				}
				if j, ok := blockedByTarget[low]; ok {
					seenDirect[low] = true
					directTargets = append(directTargets, unestMissing{table: string(heads[j].Target.ID()), location: um.location})
				}
			}
			for _, dt := range directTargets {
				lowDT := strings.ToLower(dt.table)
				if _, isIntermediate := blockedByTarget[lowDT]; !isIntermediate {
					acc := getRoot(dt.table, dt.location)
					acc.direct[estimated[i].Name] = true
					continue
				}
				traced := trace(dt.table, dt.location, map[string]bool{})
				for _, rt := range traced {
					acc := getRoot(rt.table, rt.location)
					if strings.EqualFold(rt.table, dt.table) {
						acc.direct[estimated[i].Name] = true
					} else {
						if acc.via[dt.table] == nil {
							acc.via[dt.table] = map[string]bool{}
						}
						acc.via[dt.table][estimated[i].Name] = true
					}
				}
			}
		}
		for _, acc := range roots {
			for a := range acc.direct {
				acc.root.Direct = append(acc.root.Direct, a)
			}
			slices.Sort(acc.root.Direct)
			for mid, set := range acc.via {
				var acts []string
				for a := range set {
					if !acc.direct[a] {
						acts = append(acts, a)
					}
				}
				if len(acts) == 0 {
					continue
				}
				slices.Sort(acts)
				acc.root.Via = append(acc.root.Via, BlockingVia{Table: mid, Actions: acts})
			}
			slices.SortFunc(acc.root.Via, func(a, b BlockingVia) int { return cmp.Compare(a.Table, b.Table) })
			report.BlockingRoots = append(report.BlockingRoots, acc.root)
		}
		slices.SortFunc(report.BlockingRoots, func(a, b BlockingRoot) int {
			return cmp.Or(
				cmp.Compare(missingKindOrder(a.Kind), missingKindOrder(b.Kind)),
				cmp.Compare(b.BlockedCount(), a.BlockedCount()),
				cmp.Compare(a.Table, b.Table),
			)
		})
	}

	// 4. Guard against misconfigured prodCompilerOptions when dev stand-ins
	// replaced multiple changed tables and no prod table was confirmed.
	if r.deps.InDev != nil {
		neverBuilt := map[string]bool{}
		sawProd := false
		for i, a := range estimated {
			if prodExists[i] || metas[i].sawProdTable {
				sawProd = true
			}
			for _, dr := range a.FromDev {
				if dr.Kind == MissingNeverBuilt {
					neverBuilt[strings.ToLower(dr.Table)] = true
				}
			}
		}
		if len(neverBuilt) >= 2 && !sawProd {
			where := cmp.Or(report.DryRunIn, "the dry-run project")
			setting := cmp.Or(report.Compiled, "prodCompilerOptions")
			report.ProdUnbuiltNote = fmt.Sprintf("None of the branch's tables exist in %s yet; check %s if prod already has them.", where, setting)
		}
	}
}
