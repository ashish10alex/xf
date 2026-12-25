package impact

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// What a dry run of an in-repo reader found, reading the changed table as the
// branch builds it (see Reader.Checked).
const (
	// CheckedClear: the dry run passed (and for retypes, output types were
	// unchanged on a non-incremental reader), so the reader is settled.
	CheckedClear = "clear"
	// CheckedReads: BigQuery couldn't find the dropped column, so the reader
	// still reads it.
	CheckedReads = "reads"
	// CheckedBreaks: the dry run failed with a type/signature error on a
	// retype, or an incremental reader's output column type changed (breaking
	// MERGE/INSERT into the existing typed table).
	CheckedBreaks = "breaks"
	// CheckedPropagates: the dry run passed on a retype for a non-incremental
	// reader, but one or more of the reader's output columns changed type.
	CheckedPropagates = "propagates"

	// maxVerifyReaders caps how many in-repo reader dry runs execute per
	// impact check to stay within BigQuery API rate limits on large repos.
	maxVerifyReaders = 50
	// maxVerifySQLLen skips swapping/dry-running huge generated queries that
	// risk hitting BigQuery query-length or nesting limits.
	maxVerifySQLLen = 256 * 1024
)

type verifyTask struct {
	ti          int
	ci          int
	ris         []int // row indices in col.Readers for readerTable; nil for a newly discovered candidate
	readerTable string
	column      string
	kind        string // Dropped or TypeChanged
	table       *project.Action
	prodTable   string // existing warehouse table compared against (RenamedFrom's prod target when FromOld)
	tableOnly   bool   // existing unchanged reader on a Dropped column, TableOnly or from compiled lineage
	stillNamed  bool   // existing changed StillNamed reader on a Dropped column
}

// readerChecks is what verifyReaders did, for coverage.projectReaders and
// coverage.notChecked.
type readerChecks struct {
	fromLineage int // see ProjectReadersCoverage
	candidates  int
	verified    int
	capped      []string // tables left out by maxVerifyReaders
}

// readersTaken counts the open reader tables in the project that are taken as
// lineage or the compile graph gave them: ones linked to the column, or, when
// whole, to a deleted table. Most are certain; one linked through a nested
// field's parent, or by name behind a SELECT * hop, is only likely. dryRun
// says whether a reader gets a dry run instead.
func readersTaken(readers []Reader, whole bool, dryRun func(reader string) bool) int {
	seen := map[string]bool{}
	for _, r := range readers {
		if r.Consumer == nil && r.FilePath != "" && !IsSettled(r) && (whole || r.DependencyType != lineage.TableOnly) && !dryRun(r.Table) {
			seen[r.Table] = true
		}
	}
	return len(seen)
}

type verifyOutcome struct {
	checked    string
	propagates []PropagatedType
}

// verifyReaders dry-runs in-repo readers of dropped and retyped columns with
// the changed table swapped for its branch query:
//   - Priority 1: changed in-repo readers that still name a dropped column
//     (existing StillNamed verification).
//   - Priority 2: open in-repo readers of non-widening retyped columns, plus
//     unchanged in-repo readers of dropped columns that are TableOnly, or that
//     compiled lineage found reading the changed table itself (it counts
//     TO_JSON_STRING(row) as a read). External readers are never downgraded by
//     dry runs.
//   - Priority 3: direct compile-graph dependents whose SQL mentions a dropped
//     or retyped column and are not yet in col.Readers (covering Dataplex
//     failures and the ~2h lineage lag on newly created models).
//
// At most maxVerifyReaders dry runs execute per check.
func verifyReaders(ctx context.Context, tables []Table, g *project.Graph, branchChanged map[project.ActionID]bool, rctx ReaderContext, wh string, deps Deps, progress func(done, total int)) readerChecks {
	if deps.OnDemand && !deps.VerifyOnDemand {
		return readerChecks{} // only the changed models wake a warehouse that bills
	}
	var p1, p2, p3 []*verifyTask
	type taskKey struct {
		ti     int
		ci     int
		reader string
	}
	queued := map[taskKey]*verifyTask{}

	for ti := range tables {
		t := &tables[ti]
		changed := g.Actions[project.ActionID(t.Table)]
		if t.Deleted || changed == nil {
			continue
		}
		targetName := t.Table
		if t.FromOld && t.RenamedFrom != "" {
			targetName = t.RenamedFrom
		}
		prodTable := targetName
		if deps.ProdTarget != nil {
			prodTable = cmp.Or(deps.ProdTarget(targetName), targetName)
		}
		for ci := range t.Columns {
			col := &t.Columns[ci]
			if col.Change.OnBase {
				continue
			}
			isDrop := col.Change.Kind == Dropped
			isRetype := col.Change.Kind == TypeChanged && !col.Change.Widening
			if !isDrop && !isRetype {
				continue
			}
			existingReaders := map[string]bool{}
			hasNonTableOnly := map[string]bool{}
			for ri := range col.Readers {
				r := &col.Readers[ri]
				existingReaders[r.Table] = true
				if r.RenamedFrom != "" {
					existingReaders[r.RenamedFrom] = true
				}
				if r.Consumer == nil && r.DependencyType != lineage.TableOnly {
					hasNonTableOnly[r.Table] = true
				}
			}
			for ri := range col.Readers {
				r := &col.Readers[ri]
				if r.Consumer != nil || r.FilePath == "" || r.DeletedOnBranch || r.ProbablyUpdated || r.Gone {
					continue
				}
				k := taskKey{ti, ci, r.Table}
				if existing := queued[k]; existing != nil {
					// A reader table can appear on multiple column-link rows;
					// dry-run it once and apply the verdict to every row.
					existing.ris = append(existing.ris, ri)
					if isDrop && r.StillNamed {
						existing.stillNamed = true
						existing.tableOnly = false
					}
					continue
				}
				if isDrop && r.StillNamed {
					task := &verifyTask{
						ti: ti, ci: ci, ris: []int{ri},
						readerTable: r.Table, column: col.Column, kind: Dropped,
						table: changed, prodTable: prodTable, stillNamed: true,
					}
					queued[k] = task
					p1 = append(p1, task)
				} else if isRetype {
					task := &verifyTask{
						ti: ti, ci: ci, ris: []int{ri},
						readerTable: r.Table, column: col.Column, kind: TypeChanged,
						table: changed,
					}
					queued[k] = task
					p2 = append(p2, task)
				} else if isDrop && !r.ChangedOnBranch && (r.Compiled && len(r.Via) == 0 || r.DependencyType == lineage.TableOnly && !hasNonTableOnly[r.Table]) {
					task := &verifyTask{
						ti: ti, ci: ci, ris: []int{ri},
						readerTable: r.Table, column: col.Column, kind: Dropped,
						table: changed, prodTable: prodTable, tableOnly: true,
					}
					queued[k] = task
					p2 = append(p2, task)
				}
			}
			// Priority 3: direct compile-graph dependents mentioning the column
			// that aren't already in col.Readers (handles Dataplex errors / lag).
			for _, cand := range DirectMentionCandidates(g, t.Table, col.Column) {
				if cand == t.Table || rctx.Deleted[cand] || existingReaders[cand] {
					continue
				}
				k := taskKey{ti, ci, cand}
				if queued[k] != nil {
					continue
				}
				task := &verifyTask{
					ti: ti, ci: ci,
					readerTable: cand, column: col.Column, kind: col.Change.Kind,
					table: changed, prodTable: prodTable,
				}
				queued[k] = task
				p3 = append(p3, task)
			}
		}
	}

	checks := slices.Concat(p1, p2, p3)
	found := readerChecks{candidates: len(checks)}
	for ti := range tables {
		t := &tables[ti]
		if t.Deleted {
			found.fromLineage += readersTaken(t.Readers, true, func(string) bool { return false })
			continue
		}
		for ci := range t.Columns {
			if col := &t.Columns[ci]; !col.Change.OnBase && !col.Change.Widening {
				found.fromLineage += readersTaken(col.Readers, false, func(reader string) bool { return queued[taskKey{ti, ci, reader}] != nil })
			}
		}
	}
	if len(checks) == 0 {
		return found
	}
	toRun := checks
	if len(toRun) > maxVerifyReaders {
		cappedSeen := map[string]bool{}
		for _, c := range toRun[maxVerifyReaders:] {
			name := c.readerTable
			if deps.ProdTarget != nil {
				name = cmp.Or(deps.ProdTarget(name), name)
			}
			short := ShortTable(name)
			if !cappedSeen[short] {
				cappedSeen[short] = true
				found.capped = append(found.capped, short)
			}
		}
		toRun = toRun[:maxVerifyReaders]
	}

	// Deduplicate identical retype dry runs when one table retypes multiple
	// columns read by the same reader.
	type retypeMemoKey struct {
		changed project.ActionID
		reader  string
	}
	type retypeMemoCall struct {
		done chan struct{}
		out  verifyOutcome
	}
	var retypeMemoMu sync.Mutex
	retypeMemo := map[retypeMemoKey]*retypeMemoCall{}
	runRetype := func(c *verifyTask) verifyOutcome {
		mk := retypeMemoKey{changed: c.table.ID, reader: c.readerTable}
		retypeMemoMu.Lock()
		call := retypeMemo[mk]
		if call == nil {
			call = &retypeMemoCall{done: make(chan struct{})}
			retypeMemo[mk] = call
			retypeMemoMu.Unlock()
			checked, props := checkRetypeReader(ctx, c.readerTable, c.table, g, branchChanged, wh, deps)
			call.out = verifyOutcome{checked: checked, propagates: props}
			close(call.done)
			return call.out
		}
		retypeMemoMu.Unlock()
		<-call.done
		return call.out
	}

	outcomes := make([]verifyOutcome, len(toRun))
	indices := make([]int, len(toRun))
	for i := range indices {
		indices[i] = i
	}
	var mu sync.Mutex
	done := 0
	progress(0, len(toRun))
	inBatches(ctx, indices, deps.batch(), func(idx int) {
		c := toRun[idx]
		var out verifyOutcome
		if c.kind == Dropped {
			out.checked = checkDroppedReader(ctx, *c, g, branchChanged, wh, deps)
		} else {
			out = runRetype(c)
		}
		outcomes[idx] = out
		mu.Lock()
		done++
		progress(done, len(toRun))
		mu.Unlock()
	})

	// First apply updates to existing readers (index-stable before any appends).
	for i, c := range toRun {
		out := outcomes[i]
		if out.checked == "" {
			continue
		}
		found.verified++
		for _, ri := range c.ris {
			r := &tables[c.ti].Columns[c.ci].Readers[ri]
			r.Checked = out.checked
			r.Propagates = out.propagates
			if c.tableOnly && out.checked == CheckedReads && r.DependencyType == lineage.TableOnly {
				r.DependencyType = lineage.Other // no longer "may read"
			}
			if out.checked == CheckedClear && r.StillNamed {
				r.StillNamed, r.ProbablyUpdated = false, true
			}
		}
	}
	// Then append newly discovered candidates proven to break or propagate.
	for i, c := range toRun {
		if len(c.ris) > 0 {
			continue
		}
		out := outcomes[i]
		if out.checked != CheckedReads && out.checked != CheckedBreaks && out.checked != CheckedPropagates {
			continue
		}
		var also []string
		if dot := strings.LastIndexByte(c.column, '.'); dot >= 0 {
			also = append(also, c.column[dot+1:])
		}
		r := AnnotateReader(lineage.ColumnLink{Table: c.readerTable, DependencyType: lineage.Other}, c.column, rctx, also...)
		r.Checked = out.checked
		r.Propagates = out.propagates
		tables[c.ti].Columns[c.ci].Readers = append(tables[c.ti].Columns[c.ci].Readers, r)
	}
	for ti := range tables {
		for ci := range tables[ti].Columns {
			tables[ti].Columns[ci].Readers = RankReaders(tables[ti].Columns[ci].Readers)
		}
	}
	return found
}

// readerBaseSQL returns the dry-run SQL of reader before swapping changed.
// A property graph has none to swap in: its tables must be names, not queries.
func readerBaseSQL(reader string, changed *project.Action, g *project.Graph, opts project.DryRunOptions) (a *project.Action, proj, location, reads string, ok bool) {
	a = g.Actions[project.ActionID(reader)]
	if a == nil || a.Kind == project.KindOperation || a.Kind == project.KindPropertyGraph || changed.Query == "" {
		return nil, "", "", "", false
	}
	queries := a.DryRunQueriesWith(opts) // the full rebuild: an incremental run reads the same columns and more of itself
	proj, location = g.DryRunTarget(a)
	if len(queries) == 0 || proj == "" {
		return nil, "", "", "", false
	}
	reads = queries[0].SQL
	if !a.RawOps && !opts.DisablePreOps && callsProcedure(a.PreOps) {
		// A pass would prove nothing of the query that reads changed: it is
		// dry run alone
		reads = a.Query
	}
	if callsProcedure([]string{reads}) || usesExecuteImmediate(reads) {
		return nil, "", "", "", false
	}
	return a, proj, location, reads, true
}

// prepareReaderSQL builds the dry-run SQL for reader with changed's references
// (and other changed branch tables) swapped for their branch queries. Returns
// false when the reader can't be safely dry-run verified.
func prepareReaderSQL(reader string, changed *project.Action, g *project.Graph, branchChanged map[project.ActionID]bool, opts project.DryRunOptions) (a *project.Action, proj, location, sql string, ok bool) {
	a, proj, location, reads, ok := readerBaseSQL(reader, changed, g, opts)
	if !ok {
		return nil, "", "", "", false
	}
	sql, swapped := swapTableFor(g.Warehouse, reads, changed.Target, changed.Query)
	if !swapped {
		return nil, "", "", "", false
	}
	if len(branchChanged) > 1 {
		if expanded, ok := swapBranchTables(sql, a.ID, g, branchChanged, 2); ok {
			sql = expanded
		}
	}
	if len(sql) > maxVerifySQLLen {
		return nil, "", "", "", false
	}
	return a, proj, location, sql, true
}

// prepareControlSQL builds the control baseline SQL for reader: the same
// branch SQL with every other changed branch table swapped, but reading changed
// from its existing prod/target table (not changed.Query). Comparing swapped vs
// control isolates the exact impact of changed's retype without drift, stale
// dev upstreams, or the reader's own branch edits.
func prepareControlSQL(reader string, changed *project.Action, g *project.Graph, branchChanged map[project.ActionID]bool, deps Deps) (sql string, ok bool) {
	a, _, _, reads, ok := readerBaseSQL(reader, changed, g, project.DryRunOptions{DisablePreOps: deps.DisablePreOps})
	if !ok {
		return "", false
	}
	sql = reads
	if deps.ProdTarget != nil {
		if prodChanged := deps.ProdTarget(string(changed.ID)); prodChanged != "" && prodChanged != string(changed.ID) {
			var swapped bool
			sql, swapped = replaceTableRefFor(g.Warehouse, sql, changed.Target, prodChanged)
			if !swapped {
				return "", false
			}
		}
	}
	if len(branchChanged) > 1 {
		others := make(map[project.ActionID]bool, len(branchChanged))
		for id := range branchChanged {
			if id != changed.ID {
				others[id] = true
			}
		}
		if len(others) > 0 {
			if expanded, ok := swapBranchTables(sql, a.ID, g, others, 2); ok {
				sql = expanded
			}
		}
	}
	if len(sql) > maxVerifySQLLen {
		return "", false
	}
	return sql, true
}

// checkReader dry runs reader with changed's references (and any other changed
// in-branch upstream tables) swapped for their branch queries: CheckedClear
// when it passes, CheckedReads when BigQuery can't find column, "" when there
// is no telling.
func checkReader(ctx context.Context, reader, column string, changed *project.Action, g *project.Graph, branchChanged map[project.ActionID]bool, deps Deps) string {
	prodTable := string(changed.ID)
	if deps.ProdTarget != nil {
		prodTable = cmp.Or(deps.ProdTarget(prodTable), prodTable)
	}
	return checkDroppedReader(ctx, verifyTask{
		readerTable: reader, column: column, kind: Dropped, table: changed, prodTable: prodTable, stillNamed: true,
	}, g, branchChanged, project.BigQuery, deps)
}

func checkDroppedReader(ctx context.Context, c verifyTask, g *project.Graph, branchChanged map[project.ActionID]bool, wh string, deps Deps) string {
	opts := project.DryRunOptions{DisablePreOps: deps.DisablePreOps}
	a, proj, location, sql, ok := prepareReaderSQL(c.readerTable, c.table, g, branchChanged, opts)
	if !ok {
		return ""
	}
	_, err := deps.DryRun(ctx, proj, location, sql)
	if err != nil && isAccessDenied(err) && (wh == "" || wh == project.BigQuery) && !strings.Contains(c.column, ".") {
		if stubSQL, stubOK := prepareDroppedStubSQL(c.readerTable, c.table, c.column, c.prodTable, g, branchChanged, opts); stubOK {
			_, err = deps.DryRun(ctx, proj, location, stubSQL)
		}
	}
	switch {
	case err == nil:
		if c.tableOnly {
			// Guard 1: SELECT * passes dry run while silently dropping the
			// column from its own output schema.
			leaf := c.column
			if dot := strings.LastIndexByte(c.column, '.'); dot >= 0 {
				leaf = c.column[dot+1:]
			}
			if readStar(actionSQL(a), leaf, otherTables(g, a, c.table.ID)).Forwards {
				return ""
			}
			// Guard 2: incremental models may reference the column only in
			// their incremental query/hooks, which the full rebuild didn't run.
			if incrementalOnlyMentions(a, c.column) {
				return ""
			}
		}
		return CheckedClear
	case missingColumn(errorText(err), c.column):
		return CheckedReads
	}
	return ""
}

// prepareDroppedStubSQL builds a fallback dry-run SQL for reader when swapping
// changed's full query failed with BigQuery Access Denied on an upstream table:
// it substitutes changed with `(SELECT * EXCEPT(<column>) FROM `prodTable`)`,
// isolating the single dropped column being checked without needing access to
// changed's upstream sources.
func prepareDroppedStubSQL(reader string, changed *project.Action, column, prodTable string, g *project.Graph, branchChanged map[project.ActionID]bool, opts project.DryRunOptions) (string, bool) {
	if column == "" || prodTable == "" {
		return "", false
	}
	a, _, _, reads, ok := readerBaseSQL(reader, changed, g, opts)
	if !ok {
		return "", false
	}
	stub := "SELECT * EXCEPT(`" + strings.ReplaceAll(column, "`", "") + "`) FROM `" + prodTable + "`"
	sql, swapped := swapTableFor(g.Warehouse, reads, changed.Target, stub)
	if !swapped {
		return "", false
	}
	if len(branchChanged) > 1 {
		others := make(map[project.ActionID]bool, len(branchChanged))
		for id := range branchChanged {
			if id != changed.ID {
				others[id] = true
			}
		}
		if len(others) > 0 {
			if expanded, ok := swapBranchTables(sql, a.ID, g, others, 2); ok {
				sql = expanded
			}
		}
	}
	if len(sql) > maxVerifySQLLen {
		return "", false
	}
	return sql, true
}

func checkRetypeReader(ctx context.Context, reader string, changed *project.Action, g *project.Graph, branchChanged map[project.ActionID]bool, wh string, deps Deps) (string, []PropagatedType) {
	a, proj, location, swappedSQL, ok := prepareReaderSQL(reader, changed, g, branchChanged, project.DryRunOptions{DisablePreOps: deps.DisablePreOps})
	if !ok {
		return "", nil
	}
	controlSQL, ok := prepareControlSQL(reader, changed, g, branchChanged, deps)
	if !ok {
		return "", nil
	}
	controlChk, controlErr := deps.DryRun(ctx, proj, location, controlSQL)
	if controlErr != nil {
		// The reader already fails without changed's retype (e.g. broken by
		// another changed branch table or pre-existing SQL error): don't blame
		// this column.
		return "", nil
	}
	swappedChk, swappedErr := deps.DryRun(ctx, proj, location, swappedSQL)
	if swappedErr != nil {
		if isTypeBreakError(swappedErr) {
			return CheckedBreaks, nil
		}
		return "", nil
	}
	if controlChk == nil || swappedChk == nil || len(controlChk.Schema) == 0 || len(swappedChk.Schema) == 0 {
		return "", nil
	}
	var props []PropagatedType
	for _, d := range DiffSchemasFor(wh, swappedChk.Schema, controlChk.Schema) {
		if d.Change.Kind == TypeChanged {
			props = append(props, PropagatedType{
				Column: d.Column,
				From:   d.Change.From,
				To:     d.Change.To,
			})
		}
	}
	if len(props) > 0 {
		if a.Kind != project.KindIncremental {
			return CheckedPropagates, props
		}
		// For an incremental reader, only upgrade to CheckedBreaks when a
		// propagated column's new type cannot be implicitly coerced into the
		// existing table's column type on INSERT/MERGE.
		if deps.Schema != nil {
			readerTarget := reader
			if deps.ProdTarget != nil {
				readerTarget = cmp.Or(deps.ProdTarget(reader), reader)
			}
			curSchema, sErr := deps.Schema(ctx, readerTarget)
			if sErr == nil && len(curSchema) > 0 {
				for _, p := range props {
					existingKey, found := findColumnTypeKey(wh, curSchema, p.Column)
					if !found {
						continue
					}
					newKey, okNew := findColumnTypeKey(wh, swappedChk.Schema, p.Column)
					if !okNew {
						newKey = p.To
					}
					if !canCoerceIntoExisting(wh, newKey, existingKey) {
						return CheckedBreaks, props
					}
				}
			}
		}
		return CheckedPropagates, props
	}
	if a.Kind == project.KindIncremental {
		// Full rebuild passed with unchanged output types, but incremental
		// MERGE/INSERT or incremental-only filters could still fail.
		return "", nil
	}
	return CheckedClear, nil
}

// findColumnTypeKey returns the normalized type key for dotted column path
// (e.g. "rev" or "user.zip") inside cols, case-insensitively.
func findColumnTypeKey(wh string, cols []warehouse.Column, path string) (string, bool) {
	head, tail, nested := strings.Cut(path, ".")
	for _, c := range cols {
		if !strings.EqualFold(c.Name, head) {
			continue
		}
		if nested {
			return findColumnTypeKey(wh, c.Fields, tail)
		}
		key, _ := columnType(wh, c)
		return key, true
	}
	return "", false
}

// canCoerceIntoExisting reports whether a query producing newKey can be
// inserted/merged into an existing incremental table column of type existingKey
// without failing at runtime.
func canCoerceIntoExisting(wh, newKey, existingKey string) bool {
	if newKey == existingKey {
		return true
	}
	if isSafeWidening(wh, newKey, existingKey) {
		return true
	}
	if wh == "" || wh == project.BigQuery {
		// BigQuery implicit numeric coercions into wider target column types:
		// INT64 -> NUMERIC / BIGNUMERIC / FLOAT64, NUMERIC -> BIGNUMERIC / FLOAT64,
		// BIGNUMERIC -> FLOAT64.
		switch newKey {
		case "INT64":
			return existingKey == "NUMERIC" || existingKey == "BIGNUMERIC" || existingKey == "FLOAT64"
		case "NUMERIC":
			return existingKey == "BIGNUMERIC" || existingKey == "FLOAT64"
		case "BIGNUMERIC":
			return existingKey == "FLOAT64"
		}
	}
	return false
}

// tableRefMatches locates every reference to target in code (from codeOnlyFor):
// backticked (`db.sch.tbl`, `db`.`sch`.`tbl`), and on Databricks/Snowflake
// also unquoted (db.sch.tbl) and on Snowflake double-quoted ("db"."sch"."tbl")
// with identifier boundaries so db.sch.tbl_extra never matches.
func tableRefMatches(wh, code string, target project.Target) [][2]int {
	parts := []string{target.Database, target.Schema, target.Name}
	if target.Database == "" {
		parts = parts[1:]
	}
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = regexp.QuoteMeta(p)
	}
	whole := "`" + strings.Join(quoted, `\.`) + "`"
	each := "`" + strings.Join(quoted, "`\\.`") + "`"
	pat := whole + `|` + each
	if wh == project.Databricks || wh == project.Snowflake {
		pat += `|` + strings.Join(quoted, `\.`)
	}
	if wh == project.Snowflake {
		dqEach := `"` + strings.Join(quoted, `"\."`) + `"`
		pat += `|` + dqEach
	}
	re := regexp.MustCompile(`(?i)` + pat)
	raw := re.FindAllStringIndex(code, -1)
	isIdent := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '`' || b == '"' || b == '.'
	}
	var out [][2]int
	for _, m := range raw {
		if code[m[0]] != '`' && code[m[0]] != '"' {
			if m[0] > 0 && isIdent(code[m[0]-1]) {
				continue
			}
			if m[1] < len(code) && isIdent(code[m[1]]) {
				continue
			}
		}
		out = append(out, [2]int{m[0], m[1]})
	}
	return out
}

func quoteIdentFor(wh, name string) string {
	if wh == project.Snowflake {
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(name, "`", "") + "`"
}

// replaceTableRef replaces every backticked reference to target in sql with
// `replacement`, keeping implicit and explicit aliases intact.
func replaceTableRef(sql string, target project.Target, replacement string) (string, bool) {
	return replaceTableRefFor(project.BigQuery, sql, target, replacement)
}

func replaceTableRefFor(wh, sql string, target project.Target, replacement string) (string, bool) {
	code := codeOnlyFor(wh, sql)
	matches := tableRefMatches(wh, code, target)
	if len(matches) == 0 {
		return "", false
	}
	rep := "`" + replacement + "`"
	if wh == project.Snowflake {
		rep = replacement
	}
	var swapped, left strings.Builder
	from := 0
	for _, m := range matches {
		swapped.WriteString(sql[from:m[0]])
		swapped.WriteString(rep)
		left.WriteString(code[from:m[0]])
		left.WriteString(strings.Repeat(" ", m[1]-m[0]))
		from = m[1]
	}
	swapped.WriteString(sql[from:])
	left.WriteString(code[from:])
	if Mentions(left.String(), target.Schema+"."+target.Name) {
		return "", false
	}
	return swapped.String(), true
}

func incrementalOnlyMentions(a *project.Action, column string) bool {
	if a == nil || a.Kind != project.KindIncremental {
		return false
	}
	var parts []string
	if a.IncrementalQuery != "" && a.IncrementalQuery != a.Query {
		parts = append(parts, a.IncrementalQuery)
	}
	parts = append(parts, a.IncrementalPreOps...)
	parts = append(parts, a.IncrementalPostOps...)
	if len(parts) == 0 {
		return false
	}
	incSQL := strings.Join(parts, "\n")
	leaf := column
	if dot := strings.LastIndexByte(column, '.'); dot >= 0 {
		leaf = column[dot+1:]
	}
	return Mentions(incSQL, column) || (leaf != column && Mentions(incSQL, leaf))
}

// swapBranchTables deterministically substitutes references to changed/new
// upstream branch actions in sql with their branch queries as subqueries, up to
// maxDepth passes (so transitive dependencies like R -> A -> B all resolve
// cleanly without depending on map iteration order). Returns the rewritten SQL
// and true when at least one upstream table was substituted.
func swapBranchTables(sql string, self project.ActionID, g *project.Graph, branchChanged map[project.ActionID]bool, maxDepth int) (string, bool) {
	if g == nil || len(branchChanged) == 0 || maxDepth <= 0 {
		return sql, false
	}
	ids := make([]project.ActionID, 0, len(branchChanged))
	for id := range branchChanged {
		if id != self {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	cur := sql
	anySwapped := false
	for range maxDepth {
		passSwapped := false
		for _, id := range ids {
			up := g.Actions[id]
			if up == nil || up.Kind == project.KindOperation || strings.TrimSpace(up.Query) == "" {
				continue
			}
			next, ok := swapTableFor(g.Warehouse, cur, up.Target, up.Query)
			if !ok {
				continue
			}
			cur = next
			passSwapped = true
			anySwapped = true
		}
		if !passSwapped {
			break
		}
	}
	return cur, anySwapped
}

// codeOnly is sql with its comments and string literals blanked out, so
// that what is left is code at the same byte positions: --, # and block
// comments, and quoted strings, triple-quoted ones included. Backticked
// names are kept.
func codeOnly(sql string) string {
	return codeOnlyFor(project.BigQuery, sql)
}

// codeOnlyFor is codeOnly that preserves double-quoted identifiers on Snowflake
// (where "..." is an identifier, not a string literal).
func codeOnlyFor(wh, sql string) string {
	out := []byte(sql)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	for i := 0; i < len(sql); {
		switch {
		case strings.HasPrefix(sql[i:], "--") || sql[i] == '#':
			to := len(sql)
			if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
				to = i + j
			}
			blank(i, to)
			i = to
		case strings.HasPrefix(sql[i:], "/*"):
			to := len(sql)
			if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
				to = i + 2 + j + 2
			}
			blank(i, to)
			i = to
		case sql[i] == '"' && wh == project.Snowflake:
			j := i + 1
			for j < len(sql) {
				if sql[j] == '"' {
					if j+1 < len(sql) && sql[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			i = j
		case sql[i] == '\'' || sql[i] == '"':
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
			to := min(len(sql), j+len(quote))
			blank(i, to)
			i = to
		case sql[i] == '`':
			if j := strings.IndexByte(sql[i+1:], '`'); j >= 0 {
				i += j + 2
			} else {
				i = len(sql)
			}
		default:
			i++
		}
	}
	return string(out)
}

// notAliases are words that may follow a table in FROM without being its
// alias.
var notAliases = map[string]bool{
	"where": true, "join": true, "inner": true, "left": true, "right": true, "full": true, "cross": true, "outer": true,
	"on": true, "using": true, "group": true, "order": true, "limit": true, "union": true, "except": true, "intersect": true,
	"window": true, "qualify": true, "having": true, "for": true, "tablesample": true, "pivot": true, "unpivot": true,
	"with": true, "when": true, "then": true, "select": true, "natural": true, "lateral": true,
}

var aliasAfter = regexp.MustCompile("(?i)^\\s+(as\\s+)?([A-Za-z_][A-Za-z0-9_]*|`[^`]+`|\"[^\"]+\")")

// swapTable replaces every reference to target in sql (`project.dataset.table`,
// or each part backticked), with query as a subquery; false when there is no
// telling. swapTableFor also swaps unquoted `catalog.schema.table` references
// on Databricks and Snowflake.
func swapTable(sql string, target project.Target, query string) (string, bool) {
	return swapTableFor(project.BigQuery, sql, target, query)
}

func swapTableFor(wh, sql string, target project.Target, query string) (string, bool) {
	code := codeOnlyFor(wh, sql)
	matches := tableRefMatches(wh, code, target)
	if len(matches) == 0 {
		return "", false
	}
	sub := "(\n" + strings.TrimRight(strings.TrimSpace(query), ";") + "\n)"
	var swapped, left strings.Builder
	from := 0
	for _, m := range matches {
		swapped.WriteString(sql[from:m[0]])
		swapped.WriteString(sub)
		if a := aliasAfter.FindStringSubmatch(code[m[1]:]); a == nil || a[1] == "" && notAliases[strings.ToLower(a[2])] {
			swapped.WriteString(" AS " + quoteIdentFor(wh, target.Name))
		}
		left.WriteString(code[from:m[0]])
		left.WriteString(strings.Repeat(" ", m[1]-m[0]))
		from = m[1]
	}
	swapped.WriteString(sql[from:])
	left.WriteString(code[from:])
	if Mentions(left.String(), target.Schema+"."+target.Name) {
		return "", false
	}
	return swapped.String(), true
}

var (
	callStatement     = regexp.MustCompile(`(?i)\bCALL\b`)
	execImmediateStmt = regexp.MustCompile(`(?i)\bEXECUTE\s+IMMEDIATE\b`)
)

// callsProcedure says whether any of stmts CALLs a procedure: BigQuery
// doesn't check what follows a CALL in a script it dry runs.
func callsProcedure(stmts []string) bool {
	for _, s := range stmts {
		if callStatement.MatchString(codeOnly(s)) {
			return true
		}
	}
	return false
}

// usesExecuteImmediate reports whether sql uses dynamic EXECUTE IMMEDIATE,
// which BigQuery cannot dry-run validate.
func usesExecuteImmediate(sql string) bool {
	return execImmediateStmt.MatchString(codeOnly(sql))
}

// isTypeBreakError reports whether err is a BigQuery SQL type/signature/cast
// compilation failure caused by a column retype (never an auth, quota, missing
// table, timeout, or query-complexity/nesting limit error).
func isTypeBreakError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var api *warehouse.APIError
	if errors.As(err, &api) && api.Status != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(errorText(err))
	for _, ignore := range []string{
		"query is too complex",
		"too deeply nested",
		"exceeds the maximum",
		"maximum query length",
		"resources exceeded",
		"not found: table",
		"not found: dataset",
		"access denied",
		"table_or_view_not_found",
		"insufficient_permissions",
	} {
		if strings.Contains(msg, ignore) {
			return false
		}
	}
	if strings.Contains(msg, "of type") && strings.Contains(msg, "is not allowed") {
		return true
	}
	for _, pat := range []string{
		"no matching signature for",
		"is not defined for arguments of type",
		"does not support expressions of type",
		"cannot be used with arguments of type",
		"uncomparable types",
		"unnest contains expression of type",
		"cannot coerce",
		"invalid cast",
		"incompatible types",
		"has incompatible type",
		"does not have matching type",
		"cannot be assigned to",
		"cannot be inserted into",
		"argument type mismatch",
		"type mismatch",
		"could not cast",
		"must be of type",
		"expected type",
		"cannot be compared",
		"cannot compare",
		"no common supertype",
		"cannot access field",
		"datatype_mismatch",
		"data type mismatch",
		"incompatible data type",
		"cannot up cast",
		"cast_invalid_input",
	} {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

// missingColumn says whether a BigQuery or Databricks/Spark SQL error is about
// column not being there: BigQuery ("Unrecognized name: X", "Name X not found
// inside Y", "Field name X does not exist in STRUCT<...>", "Column X in USING
// clause not found") or Databricks/Spark ("A column ... with name `X` cannot be
// resolved", "No such struct field `X`", "cannot resolve '`X`'"). For a dotted
// nested field ("user.address.zip"), the leaf name ("zip") is matched as well.
func missingColumn(message, column string) bool {
	leaf := column
	if dot := strings.LastIndexByte(column, '.'); dot >= 0 {
		leaf = column[dot+1:]
	}
	c := regexp.QuoteMeta(leaf)
	re := regexp.MustCompile("(?i)(unrecognized name: `?" + c + "`?|name `?" + c + "`? not found inside|field name `?" + c + "`? does not exist in|column `?" + c + "`? in using clause not found|with name `?(?:[a-z0-9_]+\\.)*" + c + "`? cannot be resolved|no such struct field `?" + c + "`?|cannot resolve '`?(?:[a-z0-9_]+\\.)*" + c + "`?')([^A-Za-z0-9_$]|$)")
	return re.MatchString(message)
}
